package series

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Service defines business logic for the series module.
type Service interface {
	ListSeries(ctx context.Context) ([]*Series, error)
	SearchSeries(ctx context.Context, query string) ([]*Series, error)
	GetSeries(ctx context.Context, id string) (*Series, error)
	AddSeries(ctx context.Context, req *AddSeriesRequest) (*Series, error)
	UpdateSeries(ctx context.Context, s *Series) error
	DeleteSeries(ctx context.Context, id string) error
	SetMonitoringStatus(ctx context.Context, seriesID string, status MonitoringStatus) error
	RefreshSeries(ctx context.Context, id string) error
	RefreshSeriesMetadata(ctx context.Context, id string) error
	SetPostRefreshHook(fn PostRefreshHook)

	ListSeasons(ctx context.Context, seriesID string) ([]*Season, error)
	SetSeasonMonitoring(ctx context.Context, seriesID string, seasonNum int, monitored bool) (*Season, error)
	ListEpisodes(ctx context.Context, seriesID string, seasonNum *int) ([]*Episode, error)
	GetEpisode(ctx context.Context, id string) (*Episode, error)
	UpdateEpisode(ctx context.Context, e *Episode) error
	CreateEpisodeFile(ctx context.Context, f *EpisodeFile) error

	GetCredits(ctx context.Context, seriesID string) ([]*SeriesCredit, error)
	GetEpisodeStats(ctx context.Context, seriesID string) (*EpisodeStats, error)
	GetAllEpisodeStats(ctx context.Context) (map[string]*EpisodeStats, error)
	GetSeasonEpisodeStats(ctx context.Context, seriesID string) (map[string]*EpisodeStats, error)

	SearchTMDB(ctx context.Context, query string) ([]map[string]interface{}, error)
	LookupTMDB(ctx context.Context, tmdbID string) (map[string]interface{}, error)
}

type service struct {
	repo            Repository
	tmdbAPIKey      string
	httpClient      *http.Client
	episodeProvider EpisodeProvider
	postRefreshHook PostRefreshHook
	airingProvider  AiringProvider
	addMu           sync.Mutex
}

// EpisodeFileQualities provides search with persisted file quality identities.
func (s *service) EpisodeFileQualities(ctx context.Context, episodeID string) ([]string, error) {
	reader, ok := s.repo.(interface {
		EpisodeFileQualities(context.Context, string) ([]string, error)
	})
	if !ok {
		return nil, fmt.Errorf("episode file quality lookup unavailable")
	}
	return reader.EpisodeFileQualities(ctx, episodeID)
}

// SetPostRefreshHook installs the post-refresh re-link hook. It exists in
// addition to WithPostRefreshHook because the hook (which drives the series
// scanner) is only available after the scanner has been constructed from the
// service, creating a late-binding dependency.
func (s *service) SetPostRefreshHook(fn PostRefreshHook) {
	s.postRefreshHook = fn
}

// NewService creates a new series Service. Optional behaviour (such as an
// external episode provider for anime segmentation) is supplied via options.
func NewService(repo Repository, tmdbAPIKey string, opts ...Option) Service {
	s := &service{
		repo:       repo,
		tmdbAPIKey: tmdbAPIKey,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *service) ListSeries(ctx context.Context) ([]*Series, error) {
	return s.repo.ListSeries(ctx)
}

func (s *service) SearchSeries(ctx context.Context, query string) ([]*Series, error) {
	if query == "" {
		return s.repo.ListSeries(ctx)
	}
	return s.repo.SearchSeries(ctx, query)
}

func (s *service) GetSeries(ctx context.Context, id string) (*Series, error) {
	if id == "" {
		return nil, fmt.Errorf("series: ID required")
	}

	sr, err := s.repo.GetSeries(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("series: get: %w", err)
	}

	// Populate seasons and episodes
	seasons, err := s.repo.ListSeasons(ctx, id)
	if err == nil {
		sr.Seasons = seasons
	}
	episodes, err := s.repo.ListEpisodes(ctx, id, nil)
	if err == nil {
		sr.Episodes = episodes
	}

	return sr, nil
}

// Serialize only the identity check and insert, not provider lookups or episode
// hydration. Concurrent page entry points must not create renamed duplicates.
func (s *service) createUniqueSeries(ctx context.Context, title *Series) error {
	s.addMu.Lock()
	defer s.addMu.Unlock()
	existing, err := s.repo.ListSeries(ctx)
	if err != nil {
		return err
	}
	for _, current := range existing {
		if current.TMDBID != nil && title.TMDBID != nil && *current.TMDBID == *title.TMDBID {
			return fmt.Errorf("provider identity already exists")
		}
	}
	return s.repo.CreateSeries(ctx, title)
}

func (s *service) AddSeries(ctx context.Context, req *AddSeriesRequest) (*Series, error) {
	if req.TMDBID == "" {
		return nil, fmt.Errorf("series: tmdb_id required")
	}
	existing, err := s.repo.ListSeries(ctx)
	if err != nil {
		return nil, err
	}
	for _, title := range existing {
		if title.TMDBID != nil && *title.TMDBID == req.TMDBID {
			return nil, fmt.Errorf("series: provider identity already exists")
		}
	}

	// Fetch details from TMDB
	details, err := s.fetchTMDBDetails(ctx, req.TMDBID)
	if err != nil {
		return nil, fmt.Errorf("series: tmdb lookup: %w", err)
	}

	title := getString(details, "name")
	if title == "" {
		title = getString(details, "original_name")
	}

	year := 0
	if firstAir := getString(details, "first_air_date"); len(firstAir) >= 4 {
		year, _ = strconv.Atoi(firstAir[:4])
	}

	slug := slugify(title)
	if year > 0 {
		slug = slug + "-" + strconv.Itoa(year)
	}

	// Extract genres
	var genres StringSlice
	if genreList, ok := details["genres"].([]interface{}); ok {
		for _, g := range genreList {
			if gm, ok := g.(map[string]interface{}); ok {
				if name, ok := gm["name"].(string); ok {
					genres = append(genres, name)
				}
			}
		}
	}

	// Network
	network := ""
	if networks, ok := details["networks"].([]interface{}); ok && len(networks) > 0 {
		if nm, ok := networks[0].(map[string]interface{}); ok {
			network = getString(nm, "name")
		}
	}

	// Status mapping
	tmdbStatus := strings.ToLower(getString(details, "status"))
	seriesStatus := StatusContinuing
	switch {
	case strings.Contains(tmdbStatus, "ended"):
		seriesStatus = StatusEnded
	case strings.Contains(tmdbStatus, "cancel"):
		seriesStatus = StatusCancelled
	case strings.Contains(tmdbStatus, "plan"), strings.Contains(tmdbStatus, "pilot"):
		seriesStatus = StatusUpcoming
	}

	tmdbIDStr := req.TMDBID

	// Extract external IDs (IMDB, TVDB) from TMDB response
	var imdbID, tvdbID *string
	if extIDs, ok := details["external_ids"].(map[string]interface{}); ok {
		if v := getString(extIDs, "imdb_id"); v != "" {
			imdbID = &v
		}
		if v, ok := extIDs["tvdb_id"]; ok && v != nil {
			s := fmt.Sprintf("%.0f", v)
			if s != "0" {
				tvdbID = &s
			}
		}
	}

	monStatus := MonitoringStatus(req.MonitoringStatus)
	if monStatus == "" {
		monStatus = MonitoringAll
	}

	seriesType := SeriesType(req.SeriesType)
	if seriesType == "" || seriesType == "auto" {
		seriesType = detectSeriesType(details)
	}

	seasonFolder := true
	if req.SeasonFolder != nil {
		seasonFolder = *req.SeasonFolder
	}

	nowt := now()
	sr := &Series{
		ID:               slug,
		Title:            title,
		Year:             year,
		IMDBID:           imdbID,
		TMDBID:           &tmdbIDStr,
		TVDBID:           tvdbID,
		Overview:         getString(details, "overview"),
		Genres:           genres,
		Runtime:          getInt(details, "episode_run_time"),
		Rating:           getFloat(details, "vote_average"),
		BackdropPath:     getString(details, "backdrop_path"),
		PosterPath:       getString(details, "poster_path"),
		Network:          network,
		Status:           seriesStatus,
		SeriesType:       seriesType,
		MetadataProvider: "tmdb",
		QualityProfileID: req.QualityProfileID,
		LibraryID:        req.LibraryID,
		MonitoringStatus: monStatus,
		SeasonFolder:     seasonFolder,
		ReleaseDate:      getString(details, "first_air_date"),
		CreatedAt:        nowt,
		UpdatedAt:        nowt,
	}

	if err := s.createUniqueSeries(ctx, sr); err != nil {
		return nil, fmt.Errorf("series: create: %w", err)
	}

	// Create seasons and episodes. For anime, prefer the external episode
	// provider (TVDB aired order) so multi-cour seasons match release numbering.
	stored := false
	if s.useTVDBEpisodes(sr) {
		ok, err := s.populateProviderEpisodes(ctx, sr, nowt)
		if err != nil {
			slog.Default().Warn("series: anime episode fetch failed; falling back to TMDB", "series", sr.ID, "error", err)
		} else if ok {
			sr.MetadataProvider = "tvdb"
			stored = true
			if err := s.repo.UpdateSeries(ctx, sr); err != nil {
				slog.Default().Warn("series: failed to persist provider metadata", "series", sr.ID, "error", err)
			}
		}
	}
	if !stored && sr.SeriesType == TypeAnime {
		if eps := s.tmdbSeasonGroupEpisodes(ctx, req.TMDBID, details); len(eps) > 0 {
			seasons, episodes := buildSeasonsAndEpisodes(sr.ID, eps, nowt)
			for _, se := range seasons {
				_ = s.repo.CreateSeason(ctx, se)
			}
			for _, e := range episodes {
				_ = s.repo.CreateEpisode(ctx, e)
			}
			stored = len(episodes) > 0
		}
	}
	if !stored {
		s.createSeasonsFromTMDB(ctx, details, sr.ID, req.TMDBID, nowt)
	}

	s.enrichAiringTimes(ctx, sr, nil)
	// Save credits
	s.fetchAndStoreCredits(ctx, details, sr.ID)

	return sr, nil
}

func (s *service) UpdateSeries(ctx context.Context, sr *Series) error {
	if sr == nil {
		return fmt.Errorf("series: series required")
	}
	if sr.ID == "" {
		return fmt.Errorf("series: ID required")
	}
	sr.UpdatedAt = now()
	return s.repo.UpdateSeries(ctx, sr)
}

func (s *service) DeleteSeries(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("series: ID required")
	}
	return s.repo.DeleteSeries(ctx, id)
}

// validMonitoringStatuses maps all valid monitoring status values.
var validMonitoringStatuses = map[MonitoringStatus]bool{
	MonitoringAll:         true,
	MonitoringFuture:      true,
	MonitoringMissing:     true,
	MonitoringExisting:    true,
	MonitoringPilot:       true,
	MonitoringFirstSeason: true,
	MonitoringLastSeason:  true,
	MonitoringNone:        true,
	MonitoringMonitored:   true,
	MonitoringUnmonitored: true,
	MonitoringArchived:    true,
}

func (s *service) SetMonitoringStatus(ctx context.Context, seriesID string, status MonitoringStatus) error {
	if seriesID == "" {
		return fmt.Errorf("series: ID required")
	}
	if !validMonitoringStatuses[status] {
		return fmt.Errorf("series: invalid monitoring status: %q", status)
	}

	sr, err := s.repo.GetSeries(ctx, seriesID)
	if err != nil {
		return fmt.Errorf("series: get: %w", err)
	}

	sr.MonitoringStatus = status
	sr.UpdatedAt = now()
	return s.repo.UpdateSeries(ctx, sr)
}

func (s *service) RefreshSeries(ctx context.Context, id string) error {
	return s.refreshSeries(ctx, id, false)
}

// RefreshSeriesMetadata updates metadata without invoking file ingestion.
func (s *service) RefreshSeriesMetadata(ctx context.Context, id string) error {
	return s.refreshSeries(ctx, id, true)
}

func (s *service) refreshSeries(ctx context.Context, id string, metadataOnly bool) error {
	sr, err := s.repo.GetSeries(ctx, id)
	if err != nil {
		return fmt.Errorf("series: get: %w", err)
	}
	if sr.TMDBID == nil || *sr.TMDBID == "" {
		return fmt.Errorf("series: no TMDB ID for refresh")
	}

	details, err := s.fetchTMDBDetails(ctx, *sr.TMDBID)
	if err != nil {
		return fmt.Errorf("series: tmdb refresh: %w", err)
	}

	// Update series fields from TMDB
	sr.Title = getString(details, "name")
	sr.Overview = getString(details, "overview")
	sr.Rating = getFloat(details, "vote_average")
	sr.BackdropPath = getString(details, "backdrop_path")
	sr.PosterPath = getString(details, "poster_path")
	sr.Runtime = getInt(details, "episode_run_time")

	// Extract genres
	var genres StringSlice
	if genreList, ok := details["genres"].([]interface{}); ok {
		for _, g := range genreList {
			if gm, ok := g.(map[string]interface{}); ok {
				if name, ok := gm["name"].(string); ok {
					genres = append(genres, name)
				}
			}
		}
	}
	sr.Genres = genres

	// Network
	if networks, ok := details["networks"].([]interface{}); ok && len(networks) > 0 {
		if nm, ok := networks[0].(map[string]interface{}); ok {
			sr.Network = getString(nm, "name")
		}
	}

	nowt := now()
	sr.UpdatedAt = nowt

	tmdbStatus := strings.ToLower(getString(details, "status"))
	switch {
	case strings.Contains(tmdbStatus, "ended"):
		sr.Status = StatusEnded
	case strings.Contains(tmdbStatus, "cancel"):
		sr.Status = StatusCancelled
	case strings.Contains(tmdbStatus, "plan"), strings.Contains(tmdbStatus, "pilot"):
		sr.Status = StatusUpcoming
	default:
		sr.Status = StatusContinuing
	}

	// Extract external IDs (IMDB, TVDB) from TMDB response
	if extIDs, ok := details["external_ids"].(map[string]interface{}); ok {
		if v := getString(extIDs, "imdb_id"); v != "" {
			sr.IMDBID = &v
		}
		if v, ok := extIDs["tvdb_id"]; ok && v != nil {
			s := fmt.Sprintf("%.0f", v)
			if s != "0" {
				sr.TVDBID = &s
			}
		}
	}

	// For anime, fetch the provider (TVDB) aired-order episodes BEFORE deleting
	// existing data, so a provider failure never wipes the current structure.
	var animeSeasons []*Season
	var animeEpisodes []*Episode
	animeOK := false
	if s.useTVDBEpisodes(sr) {
		if tvdbID := s.resolveTVDBID(ctx, sr); tvdbID != 0 {
			eps, err := s.episodeProvider.SeriesEpisodes(ctx, tvdbID)
			if err != nil {
				slog.Default().Warn("series: anime refresh fetch failed; falling back to TMDB", "series", sr.ID, "error", err)
			} else {
				animeSeasons, animeEpisodes = buildSeasonsAndEpisodes(sr.ID, eps, nowt)
				animeOK = len(animeEpisodes) > 0
			}
		}
	}
	if animeOK {
		sr.MetadataProvider = "tvdb"
	} else if sr.SeriesType != TypeAnime {
		sr.MetadataProvider = "tmdb"
	} else if !metadataOnly {
		if eps := s.tmdbSeasonGroupEpisodes(ctx, *sr.TMDBID, details); len(eps) > 0 {
			animeSeasons, animeEpisodes = buildSeasonsAndEpisodes(sr.ID, eps, nowt)
			animeOK = len(animeEpisodes) > 0
			sr.MetadataProvider = "tmdb"
		}
	}

	if err := s.repo.UpdateSeries(ctx, sr); err != nil {
		return fmt.Errorf("series: update: %w", err)
	}

	if metadataOnly {
		// Keep episode IDs and their file links intact. The full refresh
		// rebuilds children and depends on an ingestion hook to re-link them.
		if err := s.repo.DeleteCreditsBySeriesID(ctx, sr.ID); err != nil {
			return fmt.Errorf("series: delete credits: %w", err)
		}
		s.fetchAndStoreCredits(ctx, details, sr.ID)
		return nil
	}

	savedAiringTimes := s.savedAiringTimes(ctx, sr.ID)
	savedSeasons, err := s.repo.ListSeasons(ctx, sr.ID)
	if err != nil {
		return fmt.Errorf("series: read season monitoring: %w", err)
	}
	savedEpisodes, err := s.repo.ListEpisodes(ctx, sr.ID, nil)
	if err != nil {
		return fmt.Errorf("series: read episode monitoring: %w", err)
	}

	// Delete existing children, then re-create from fresh data
	if err := s.repo.DeleteEpisodesBySeriesID(ctx, sr.ID); err != nil {
		return fmt.Errorf("series: delete episodes: %w", err)
	}
	if err := s.repo.DeleteSeasonsBySeriesID(ctx, sr.ID); err != nil {
		return fmt.Errorf("series: delete seasons: %w", err)
	}
	if err := s.repo.DeleteCreditsBySeriesID(ctx, sr.ID); err != nil {
		return fmt.Errorf("series: delete credits: %w", err)
	}

	if animeOK {
		for _, se := range animeSeasons {
			_ = s.repo.CreateSeason(ctx, se)
		}
		for _, e := range animeEpisodes {
			_ = s.repo.CreateEpisode(ctx, e)
		}
	} else {
		s.createSeasonsFromTMDB(ctx, details, sr.ID, *sr.TMDBID, nowt)
	}

	if err := s.restoreMonitoring(ctx, sr.ID, savedSeasons, savedEpisodes); err != nil {
		return fmt.Errorf("series: restore monitoring: %w", err)
	}
	s.enrichAiringTimes(ctx, sr, savedAiringTimes)
	// Re-create credits
	s.fetchAndStoreCredits(ctx, details, sr.ID)

	// The delete+recreate above orphans any existing episode_file links (new
	// episode IDs). Re-link on-disk files to the fresh episodes. Best-effort:
	// a failure here must not fail the refresh.
	if s.postRefreshHook != nil {
		s.postRefreshHook(ctx, sr.ID)
	}

	return nil
}

func (s *service) ListSeasons(ctx context.Context, seriesID string) ([]*Season, error) {
	return s.repo.ListSeasons(ctx, seriesID)
}

func (s *service) SetSeasonMonitoring(ctx context.Context, seriesID string, seasonNum int, monitored bool) (*Season, error) {
	if seriesID == "" || seasonNum < 0 {
		return nil, fmt.Errorf("series: series ID and non-negative season number required")
	}
	return s.repo.SetSeasonMonitoring(ctx, seriesID, seasonNum, monitored)
}

func (s *service) restoreMonitoring(ctx context.Context, seriesID string, savedSeasons []*Season, savedEpisodes []*Episode) error {
	seasonNumbers := make(map[string]int, len(savedSeasons))
	seasonMonitoring := make(map[int]bool, len(savedSeasons))
	for _, season := range savedSeasons {
		seasonNumbers[season.ID] = season.SeasonNumber
		seasonMonitoring[season.SeasonNumber] = season.Monitored
	}
	type episodeKey struct{ season, episode int }
	episodeMonitoring := make(map[episodeKey]bool, len(savedEpisodes))
	for _, episode := range savedEpisodes {
		if number, ok := seasonNumbers[episode.SeasonID]; ok {
			episodeMonitoring[episodeKey{number, episode.EpisodeNumber}] = episode.Monitored
		}
	}

	seasons, err := s.repo.ListSeasons(ctx, seriesID)
	if err != nil {
		return err
	}
	for _, season := range seasons {
		seasonNumbers[season.ID] = season.SeasonNumber
		if monitored, ok := seasonMonitoring[season.SeasonNumber]; ok {
			if _, err := s.repo.SetSeasonMonitoring(ctx, seriesID, season.SeasonNumber, monitored); err != nil {
				return err
			}
		}
	}
	episodes, err := s.repo.ListEpisodes(ctx, seriesID, nil)
	if err != nil {
		return err
	}
	for _, episode := range episodes {
		if monitored, ok := episodeMonitoring[episodeKey{seasonNumbers[episode.SeasonID], episode.EpisodeNumber}]; ok && episode.Monitored != monitored {
			episode.Monitored = monitored
			if err := s.UpdateEpisode(ctx, episode); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *service) ListEpisodes(ctx context.Context, seriesID string, seasonNum *int) ([]*Episode, error) {
	return s.repo.ListEpisodes(ctx, seriesID, seasonNum)
}

func (s *service) GetEpisode(ctx context.Context, id string) (*Episode, error) {
	return s.repo.GetEpisode(ctx, id)
}

func (s *service) UpdateEpisode(ctx context.Context, e *Episode) error {
	if e == nil {
		return fmt.Errorf("series: episode required")
	}
	e.UpdatedAt = now()
	return s.repo.UpdateEpisode(ctx, e)
}

func (s *service) CreateEpisodeFile(ctx context.Context, f *EpisodeFile) error {
	if f == nil {
		return fmt.Errorf("series: episode file required")
	}
	return s.repo.CreateEpisodeFile(ctx, f)
}

func (s *service) GetCredits(ctx context.Context, seriesID string) ([]*SeriesCredit, error) {
	return s.repo.GetCredits(ctx, seriesID)
}

func (s *service) GetEpisodeStats(ctx context.Context, seriesID string) (*EpisodeStats, error) {
	return s.repo.GetEpisodeStats(ctx, seriesID)
}

func (s *service) GetAllEpisodeStats(ctx context.Context) (map[string]*EpisodeStats, error) {
	return s.repo.GetAllEpisodeStats(ctx)
}

func (s *service) GetSeasonEpisodeStats(ctx context.Context, seriesID string) (map[string]*EpisodeStats, error) {
	return s.repo.GetSeasonEpisodeStats(ctx, seriesID)
}

// TMDB operations

func (s *service) SearchTMDB(ctx context.Context, query string) ([]map[string]interface{}, error) {
	if query == "" {
		return nil, fmt.Errorf("series: search query required")
	}
	if s.tmdbAPIKey == "" {
		return nil, fmt.Errorf("series: TMDB API key not configured")
	}

	u := fmt.Sprintf("https://api.themoviedb.org/3/search/tv?query=%s", url.QueryEscape(query))
	body, err := s.tmdbGet(ctx, u)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Results []map[string]interface{} `json:"results"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("series: parse tmdb response: %w", err)
	}
	return resp.Results, nil
}

func (s *service) LookupTMDB(ctx context.Context, tmdbID string) (map[string]interface{}, error) {
	if tmdbID == "" {
		return nil, fmt.Errorf("series: tmdb_id required")
	}
	return s.fetchTMDBDetails(ctx, tmdbID)
}

func (s *service) fetchTMDBDetails(ctx context.Context, tmdbID string) (map[string]interface{}, error) {
	u := fmt.Sprintf("https://api.themoviedb.org/3/tv/%s?append_to_response=credits,external_ids", tmdbID)
	body, err := s.tmdbGet(ctx, u)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("series: parse tmdb response: %w", err)
	}
	return result, nil
}

func (s *service) tmdbGet(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("series: create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+s.tmdbAPIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("series: tmdb request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("series: read tmdb response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("series: tmdb returned %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}

// useTVDBEpisodes reports whether the external episode provider should be used
// to segment this series (anime only, and only when a provider is configured).
func (s *service) useTVDBEpisodes(sr *Series) bool {
	return sr != nil && sr.SeriesType == TypeAnime && s.episodeProvider != nil
}

// resolveTVDBID returns the numeric TVDB ID for a series, resolving it via the
// episode provider when the series has none stored. A newly resolved ID is
// written back onto sr so the caller can persist it. Returns 0 if unresolved.
func (s *service) resolveTVDBID(ctx context.Context, sr *Series) int {
	if sr.TVDBID != nil && *sr.TVDBID != "" {
		if id, err := strconv.Atoi(*sr.TVDBID); err == nil && id > 0 {
			return id
		}
	}
	if s.episodeProvider == nil {
		return 0
	}
	ext := map[string]string{}
	if sr.IMDBID != nil && *sr.IMDBID != "" {
		ext["imdb"] = *sr.IMDBID
	}
	if sr.TMDBID != nil && *sr.TMDBID != "" {
		ext["tmdb"] = *sr.TMDBID
	}
	id, err := s.episodeProvider.ResolveSeriesID(ctx, sr.Title, sr.Year, ext)
	if err != nil || id <= 0 {
		if err != nil {
			slog.Default().Warn("series: tvdb id resolution failed", "series", sr.ID, "error", err)
		}
		return 0
	}
	idStr := strconv.Itoa(id)
	sr.TVDBID = &idStr
	return id
}

// populateProviderEpisodes fetches aired-order episodes from the configured
// provider and stores normalized seasons + episodes. It returns true when
// episodes were stored. Callers must clear existing children beforehand.
func (s *service) populateProviderEpisodes(ctx context.Context, sr *Series, ts time.Time) (bool, error) {
	tvdbID := s.resolveTVDBID(ctx, sr)
	if tvdbID == 0 {
		return false, nil
	}
	eps, err := s.episodeProvider.SeriesEpisodes(ctx, tvdbID)
	if err != nil {
		return false, err
	}
	seasons, episodes := buildSeasonsAndEpisodes(sr.ID, eps, ts)
	if len(episodes) == 0 {
		return false, nil
	}
	for _, se := range seasons {
		_ = s.repo.CreateSeason(ctx, se)
	}
	for _, e := range episodes {
		_ = s.repo.CreateEpisode(ctx, e)
	}
	return true, nil
}

// createSeasonsFromTMDB creates the season rows from TMDB details and fetches
// each season's episodes from TMDB.
func (s *service) createSeasonsFromTMDB(ctx context.Context, details map[string]interface{}, seriesID, tmdbID string, ts time.Time) {
	seasons, ok := details["seasons"].([]interface{})
	if !ok {
		return
	}
	for _, sRaw := range seasons {
		sm, ok := sRaw.(map[string]interface{})
		if !ok {
			continue
		}
		seasonNum := getInt(sm, "season_number")
		seasonID := fmt.Sprintf("%s-s%02d", seriesID, seasonNum)
		season := &Season{
			ID:           seasonID,
			SeriesID:     seriesID,
			SeasonNumber: seasonNum,
			Title:        getString(sm, "name"),
			Overview:     getString(sm, "overview"),
			PosterPath:   getString(sm, "poster_path"),
			Monitored:    !IsSpecialEpisode(seasonNum),
			EpisodeCount: getInt(sm, "episode_count"),
			CreatedAt:    ts,
			UpdatedAt:    ts,
		}
		if err := s.repo.CreateSeason(ctx, season); err != nil {
			continue
		}
		s.fetchAndStoreEpisodes(ctx, tmdbID, seasonNum, seriesID, seasonID, ts)
	}
}

// buildSeasonsAndEpisodes converts a provider's flat episode list into
// normalized Season and Episode rows. Invalid entries (negative season or
// non-positive episode numbers) are skipped and duplicate (season, episode)
// pairs are dropped. Seasons are emitted in first-seen order.
func buildSeasonsAndEpisodes(seriesID string, eps []ProviderEpisode, ts time.Time) ([]*Season, []*Episode) {
	type seKey struct{ s, e int }
	seen := make(map[seKey]bool)
	counts := make(map[int]int)
	var order []int
	var episodes []*Episode

	for _, ep := range eps {
		if ep.SeasonNumber < 0 || ep.EpisodeNumber <= 0 {
			continue
		}
		k := seKey{ep.SeasonNumber, ep.EpisodeNumber}
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := counts[ep.SeasonNumber]; !ok {
			order = append(order, ep.SeasonNumber)
		}
		counts[ep.SeasonNumber]++
		seasonID := fmt.Sprintf("%s-s%02d", seriesID, ep.SeasonNumber)
		episodes = append(episodes, &Episode{
			ID:            fmt.Sprintf("%s-e%03d", seasonID, ep.EpisodeNumber),
			SeriesID:      seriesID,
			SeasonID:      seasonID,
			EpisodeNumber: ep.EpisodeNumber,
			Title:         ep.Title,
			Overview:      ep.Overview,
			AirDate:       ep.AirDate,
			Runtime:       ep.Runtime,
			StillPath:     ep.StillPath,
			Monitored:     !IsSpecialEpisode(ep.SeasonNumber),
			CreatedAt:     ts,
			UpdatedAt:     ts,
		})
	}

	var seasons []*Season
	for _, sn := range order {
		seasonID := fmt.Sprintf("%s-s%02d", seriesID, sn)
		seasons = append(seasons, &Season{
			ID:           seasonID,
			SeriesID:     seriesID,
			SeasonNumber: sn,
			Title:        seasonTitle(sn),
			Monitored:    !IsSpecialEpisode(sn),
			EpisodeCount: counts[sn],
			CreatedAt:    ts,
			UpdatedAt:    ts,
		})
	}
	return seasons, episodes
}

func seasonTitle(n int) string {
	if n == 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %d", n)
}

func (s *service) fetchAndStoreEpisodes(ctx context.Context, tmdbID string, seasonNum int, seriesID, seasonID string, ts time.Time) {
	u := fmt.Sprintf("https://api.themoviedb.org/3/tv/%s/season/%d", tmdbID, seasonNum)
	body, err := s.tmdbGet(ctx, u)
	if err != nil {
		return
	}

	var seasonData struct {
		Episodes []struct {
			EpisodeNumber int    `json:"episode_number"`
			Name          string `json:"name"`
			Overview      string `json:"overview"`
			AirDate       string `json:"air_date"`
			Runtime       int    `json:"runtime"`
			StillPath     string `json:"still_path"`
		} `json:"episodes"`
	}
	if err := json.Unmarshal(body, &seasonData); err != nil {
		return
	}

	for _, ep := range seasonData.Episodes {
		epID := fmt.Sprintf("%s-e%03d", seasonID, ep.EpisodeNumber)
		episode := &Episode{
			ID:            epID,
			SeriesID:      seriesID,
			SeasonID:      seasonID,
			EpisodeNumber: ep.EpisodeNumber,
			Title:         ep.Name,
			Overview:      ep.Overview,
			AirDate:       ep.AirDate,
			Runtime:       ep.Runtime,
			StillPath:     ep.StillPath,
			Monitored:     !IsSpecialEpisode(seasonNum),
			HasFile:       false,
			CreatedAt:     ts,
			UpdatedAt:     ts,
		}
		_ = s.repo.CreateEpisode(ctx, episode)
	}
}

func (s *service) fetchAndStoreCredits(ctx context.Context, details map[string]interface{}, seriesID string) {
	creditsRaw, ok := details["credits"]
	if !ok {
		return
	}
	creditsMap, ok := creditsRaw.(map[string]interface{})
	if !ok {
		return
	}

	var credits []*SeriesCredit
	order := 0

	if cast, ok := creditsMap["cast"].([]interface{}); ok {
		for _, c := range cast {
			cm, ok := c.(map[string]interface{})
			if !ok {
				continue
			}
			credits = append(credits, &SeriesCredit{
				SeriesID:      seriesID,
				PersonName:    getString(cm, "name"),
				CharacterName: getString(cm, "character"),
				Role:          "actor",
				ProfilePath:   getString(cm, "profile_path"),
				TMDBPersonID:  getInt(cm, "id"),
				DisplayOrder:  order,
			})
			order++
			if order >= 25 {
				break
			}
		}
	}

	if crew, ok := creditsMap["crew"].([]interface{}); ok {
		for _, c := range crew {
			cm, ok := c.(map[string]interface{})
			if !ok {
				continue
			}
			job := strings.ToLower(getString(cm, "job"))
			if job != "director" && job != "creator" && job != "executive producer" {
				continue
			}
			credits = append(credits, &SeriesCredit{
				SeriesID:     seriesID,
				PersonName:   getString(cm, "name"),
				Role:         getString(cm, "job"),
				ProfilePath:  getString(cm, "profile_path"),
				TMDBPersonID: getInt(cm, "id"),
				DisplayOrder: order,
			})
			order++
		}
	}

	_ = s.repo.SaveCredits(ctx, seriesID, credits)
}

// Helpers

func slugify(name string) string {
	s := strings.ToLower(name)
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	result := b.String()
	return strings.TrimRight(result, "-")
}

func getString(m map[string]interface{}, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func getInt(m map[string]interface{}, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case []interface{}:
		// For fields like episode_run_time which is an array
		if len(n) > 0 {
			if f, ok := n[0].(float64); ok {
				return int(f)
			}
		}
		return 0
	default:
		return 0
	}
}

func getFloat(m map[string]interface{}, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return f
}
