package importlists

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebenderooock/loom/internal/connect"
	"github.com/ebenderooock/loom/internal/importlists/providers"
	"github.com/ebenderooock/loom/internal/libraries"
	"github.com/ebenderooock/loom/internal/metadata/tmdb"
	"github.com/ebenderooock/loom/internal/movies"
	"github.com/ebenderooock/loom/internal/music"
	"github.com/ebenderooock/loom/internal/series"
)

// SyncManager periodically syncs all enabled import lists.
type SyncManager struct {
	store      *Store
	connectSvc ConnectService
	moviesSvc  movies.Service
	seriesSvc  series.Service
	musicSvc   MusicService
	librarySvc LibraryService
	tmdbAPIKey string
	tmdbClient *tmdb.Client
	logger     *slog.Logger
	mu         sync.Mutex
	cancel     context.CancelFunc
	stopped    chan struct{}
}

// ConnectService provides access to configured connections (e.g. Trakt OAuth).
type ConnectService interface {
	ListConnections(ctx context.Context) ([]*connect.Connection, error)
}

// MusicService is the subset of the music service used to add artists from
// import lists.
type MusicService interface {
	AddArtist(ctx context.Context, req music.AddArtistRequest) (*music.Artist, error)
}

// LibraryService is the subset of the libraries store used to resolve a
// library path to its row ID.
type LibraryService interface {
	List(ctx context.Context) ([]libraries.Library, error)
}

// NewSyncManager creates a SyncManager.
func NewSyncManager(store *Store, logger *slog.Logger) *SyncManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &SyncManager{store: store, logger: logger}
}

// SetConnectService sets the connect service for credential lookups.
// This allows lazy injection when the connect service is created after
// the SyncManager.
func (m *SyncManager) SetConnectService(svc ConnectService) {
	m.connectSvc = svc
}

// SetMoviesService sets the movies service for adding movies from import lists.
func (m *SyncManager) SetMoviesService(svc movies.Service) {
	m.moviesSvc = svc
}

// SetSeriesService sets the series service for adding shows from import lists.
func (m *SyncManager) SetSeriesService(svc series.Service) {
	m.seriesSvc = svc
}

// SetMusicService sets the music service for adding artists from import lists.
func (m *SyncManager) SetMusicService(svc MusicService) {
	m.musicSvc = svc
}

// SetLibraryService injects the library store so the sync manager can resolve
// a library path to its database ID when adding movies/series.
func (m *SyncManager) SetLibraryService(svc LibraryService) {
	m.librarySvc = svc
}

// SetTMDBAPIKey sets the TMDB API key for TMDb list providers.
func (m *SyncManager) SetTMDBAPIKey(key string) {
	m.tmdbAPIKey = key
}

// SetTMDBClient sets the TMDB client used to enrich Discover items with
// poster/overview metadata during sync.
func (m *SyncManager) SetTMDBClient(c *tmdb.Client) {
	m.tmdbClient = c
}

// Start begins the background sync loop. It checks every minute for lists
// whose sync interval has elapsed.
func (m *SyncManager) Start(ctx context.Context) {
	ctx, m.cancel = context.WithCancel(ctx)
	m.stopped = make(chan struct{})

	go func() {
		defer close(m.stopped)
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()

		// Run an initial check immediately.
		m.tick(ctx)

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.tick(ctx)
			}
		}
	}()
}

// Stop cancels the background loop and waits for it to exit.
func (m *SyncManager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	if m.stopped != nil {
		<-m.stopped
	}
}

func (m *SyncManager) tick(ctx context.Context) {
	lists, err := m.store.ListAll(ctx)
	if err != nil {
		m.logger.Error("import-lists: failed to list", "error", err)
		return
	}
	now := time.Now().UTC()
	for _, l := range lists {
		if !l.Enabled {
			continue
		}
		if l.LastSync != nil {
			nextSync := l.LastSync.Add(time.Duration(l.SyncIntervalMinutes) * time.Minute)
			if now.Before(nextSync) {
				continue
			}
		}
		if err := m.SyncList(ctx, l); err != nil {
			m.logger.Error("import-lists: sync failed",
				"list", l.Name, "id", l.ID, "error", err)
		}
	}
}

// SyncList fetches items from the list's provider and upserts them.
func (m *SyncManager) SyncList(ctx context.Context, l *ImportList) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.logger.Info("import-lists: syncing", "list", l.Name, "type", l.ListType)

	provider := m.providerFor(l.ListType, l.MediaType)
	if provider == nil {
		m.logger.Warn("import-lists: unsupported type", "type", l.ListType)
		return nil
	}

	cfg := providers.ProviderConfig{
		URL:         l.URL,
		APIKey:      l.APIKey,
		AccessToken: l.AccessToken,
		Settings:    l.Settings,
	}

	// For Trakt lists, fill in credentials from the user's Trakt connection.
	if isTraktListType(l.ListType) && m.connectSvc != nil {
		if cfg.APIKey == "" || cfg.AccessToken == "" {
			if traktConn := m.findTraktConnection(ctx); traktConn != nil {
				if cfg.APIKey == "" {
					cfg.APIKey = traktConn.Settings.ClientID
				}
				if cfg.AccessToken == "" {
					cfg.AccessToken = traktConn.Settings.AccessToken
				}
			}
		}
	}

	if l.ListType == ListTypePlexWatchlist && cfg.URL == "" && cfg.AccessToken == "" && m.connectSvc != nil {
		conns, err := m.connectSvc.ListConnections(ctx)
		if err != nil {
			return fmt.Errorf("plex: unable to load connections: %w", err)
		}
		for _, c := range conns {
			if c.Provider == connect.ProviderPlex && c.Enabled && c.Settings.APIKey != "" {
				cfg.AccessToken = c.Settings.APIKey
				break
			}
		}
	}

	// For TMDb lists, auto-fill the API key from the bundled key.
	if (l.ListType == ListTypeTMDbList || l.ListType == ListTypeTMDbPopular) && cfg.APIKey == "" {
		cfg.APIKey = m.tmdbAPIKey
	}

	fetched, err := provider.Fetch(ctx, cfg)
	if err != nil {
		return err
	}

	m.logger.Info("import-lists: fetched items", "list", l.Name, "count", len(fetched))

	for _, fi := range fetched {
		// Check exclusions
		excluded, err := m.store.IsExcluded(ctx, fi.IMDbID, fi.TMDbID, fi.TVDbID)
		if err != nil {
			m.logger.Error("import-lists: exclusion check failed", "error", err)
			continue
		}

		existing, err := m.store.FindItemByExternalID(ctx, l.ID, fi.ExternalID)
		if err != nil {
			m.logger.Error("import-lists: find item failed", "error", err)
			continue
		}

		status := ItemStatusPending
		if excluded {
			status = ItemStatusExcluded
		}

		if existing != nil {
			existing.Title = fi.Title
			if fi.IMDbID != "" {
				existing.IMDbID = fi.IMDbID
			}
			if fi.TMDbID != "" && fi.TMDbID != "0" {
				existing.TMDbID = fi.TMDbID
			}
			if fi.TVDbID != "" {
				existing.TVDbID = fi.TVDbID
			}
			existing.MediaType = fi.MediaType
			if existing.PosterPath == "" {
				existing.PosterPath = fi.PosterPath
			}
			if fi.Year != 0 {
				existing.Year = &fi.Year
			}
			if excluded {
				existing.Status = ItemStatusExcluded
			}
			m.enrichItem(ctx, existing, l)
			if err := m.store.UpsertItem(ctx, existing); err != nil {
				m.logger.Error("import-lists: upsert existing failed", "error", err)
			}
			continue
		}

		year := fi.Year
		var yearPtr *int
		if year != 0 {
			yearPtr = &year
		}
		item := &ImportListItem{
			ListID:     l.ID,
			ExternalID: fi.ExternalID,
			Title:      fi.Title,
			Year:       yearPtr,
			IMDbID:     fi.IMDbID,
			TMDbID:     fi.TMDbID,
			TVDbID:     fi.TVDbID,
			MediaType:  fi.MediaType,
			Status:     status,
			PosterPath: fi.PosterPath,
		}
		m.enrichItem(ctx, item, l)
		if err := m.store.UpsertItem(ctx, item); err != nil {
			m.logger.Error("import-lists: insert failed", "error", err)
		}
	}

	now := time.Now().UTC()
	if err := m.store.UpdateLastSync(ctx, l.ID, now); err != nil {
		m.logger.Error("import-lists: update last_sync failed", "error", err)
	}

	// Only auto-add to the library when the list is in auto mode. In discover
	// mode the items remain pending and surface in the Discover section for
	// manual adding.
	if l.Mode != ListModeDiscover {
		m.processPendingItems(ctx, l)
	}

	return nil
}

// enrichItem best-effort populates external IDs and PosterPath/Overview/Genres from TMDB when
// missing. Failures are logged and ignored so sync never breaks on metadata errors.
func (m *SyncManager) enrichItem(ctx context.Context, item *ImportListItem, l *ImportList) {
	if m.tmdbClient == nil {
		return
	}
	// Music items are not on TMDb; their metadata is fetched from MusicBrainz
	// when the artist is added.
	mt := item.MediaType
	if mt == "" {
		mt = string(l.MediaType)
	}
	if mt == string(MediaTypeMusic) {
		return
	}
	m.resolveMovieIdentity(ctx, item, mt)
	// Fetch when any cacheable field is still missing.
	if item.PosterPath != "" && len(item.Genres) > 0 && item.IMDbID != "" {
		return
	}
	if item.TMDbID == "" || item.TMDbID == "0" {
		return
	}
	tmdbID, err := strconv.Atoi(item.TMDbID)
	if err != nil {
		return
	}

	mediaType := item.MediaType
	if mediaType == "" {
		mediaType = string(l.MediaType)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if mediaType == string(MediaTypeSeries) {
		meta, err := m.tmdbClient.GetTV(ctx, tmdbID)
		if err != nil {
			m.logger.Debug("import-lists: tmdb tv enrich failed", "title", item.Title, "error", err)
			return
		}
		fillExternalIDs(item, meta.IMDBID, meta.TVDBID)
		if item.PosterPath == "" {
			item.PosterPath = meta.PosterPath
		}
		if item.Overview == "" {
			item.Overview = meta.Overview
		}
		if len(item.Genres) == 0 {
			item.Genres = meta.Genres
		}
		return
	}

	meta, err := m.tmdbClient.GetMovie(ctx, tmdbID)
	if err != nil {
		m.logger.Debug("import-lists: tmdb movie enrich failed", "title", item.Title, "error", err)
		return
	}
	fillExternalIDs(item, meta.IMDBID, meta.TVDBID)
	if item.PosterPath == "" {
		item.PosterPath = meta.PosterPath
	}
	if item.Overview == "" {
		item.Overview = meta.Overview
	}
	if len(item.Genres) == 0 {
		item.Genres = meta.Genres
	}
}

func fillExternalIDs(item *ImportListItem, imdbID, tvdbID *string) {
	if item.IMDbID == "" && imdbID != nil {
		item.IMDbID = *imdbID
	}
	if item.TVDbID == "" && tvdbID != nil {
		item.TVDbID = *tvdbID
	}
}

func (m *SyncManager) resolveMovieIdentity(ctx context.Context, item *ImportListItem, mediaType string) {
	if mediaType != string(MediaTypeMovie) || m.tmdbClient == nil ||
		(item.TMDbID != "" && item.TMDbID != "0") || item.IMDbID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	id, err := m.tmdbClient.FindMovieByIMDbID(ctx, item.IMDbID)
	if err != nil {
		m.logger.Warn("import-lists: IMDb movie identity lookup failed", "imdb_id", item.IMDbID, "error", err)
		return
	}
	item.TMDbID = id
}

func (m *SyncManager) providerFor(lt ListType, mediaType MediaType) providers.ListProvider {
	switch lt {
	case ListTypeTraktList:
		return providers.NewTraktList()
	case ListTypeTraktWatchlist:
		return providers.NewTraktWatchlist()
	case ListTypeTraktPopular:
		return providers.NewTraktPopular(string(mediaType))
	case ListTypeTraktTrending:
		return providers.NewTraktTrending(string(mediaType))
	case ListTypeTraktAnticipated:
		return providers.NewTraktAnticipated(string(mediaType))
	case ListTypeIMDbList:
		return providers.NewIMDbList()
	case ListTypeIMDbWatchlist:
		return providers.NewIMDbWatchlist()
	case ListTypeTMDbList:
		return providers.NewTMDbList()
	case ListTypeTMDbPopular:
		return providers.NewTMDbPopular()
	case ListTypePlexWatchlist:
		return providers.NewPlexWatchlist(string(mediaType))
	case ListTypeRSS:
		return providers.NewRSS()
	case ListTypeMusicBrainzColl:
		return providers.NewMusicBrainz()
	default:
		return nil
	}
}

// isTraktListType returns true for any Trakt-backed list type.
func isTraktListType(lt ListType) bool {
	switch lt {
	case ListTypeTraktList, ListTypeTraktWatchlist,
		ListTypeTraktPopular, ListTypeTraktTrending, ListTypeTraktAnticipated:
		return true
	default:
		return false
	}
}

// GetTraktUserLists fetches the authenticated user's custom Trakt lists
// using the stored Trakt connection credentials.
func (m *SyncManager) GetTraktUserLists(ctx context.Context) ([]providers.TraktUserList, error) {
	if m.connectSvc == nil {
		return nil, fmt.Errorf("connect service not configured")
	}
	conn := m.findTraktConnection(ctx)
	if conn == nil {
		return nil, fmt.Errorf("no Trakt connection found; connect Trakt in Settings → Connections")
	}
	return providers.FetchTraktUserLists(ctx, conn.Settings.ClientID, conn.Settings.AccessToken)
}

// findTraktConnection returns the first enabled Trakt connection, or nil.
func (m *SyncManager) findTraktConnection(ctx context.Context) *connect.Connection {
	conns, err := m.connectSvc.ListConnections(ctx)
	if err != nil {
		m.logger.Warn("import-lists: failed to list connections for Trakt credentials", "error", err)
		return nil
	}
	for _, c := range conns {
		if c.Provider == connect.ProviderTrakt && c.Enabled && c.Settings.AccessToken != "" {
			return c
		}
	}
	return nil
}

// processPendingItems adds pending import list items to the library.
func (m *SyncManager) processPendingItems(ctx context.Context, l *ImportList) {
	items, err := m.store.ListItems(ctx, l.ID)
	if err != nil {
		m.logger.Error("import-lists: list pending items failed", "error", err)
		return
	}

	for _, item := range items {
		if item.Status != ItemStatusPending {
			continue
		}

		// Determine effective media type: item-level overrides list-level.
		mediaType := item.MediaType
		if mediaType == "" {
			mediaType = string(l.MediaType)
		}

		var addErr error
		if mediaType == string(MediaTypeSeries) {
			addErr = m.addSeriesToLibrary(ctx, l, item)
		} else if mediaType == string(MediaTypeMusic) {
			addErr = m.addArtistToLibrary(ctx, l, item)
		} else {
			addErr = m.addMovieToLibrary(ctx, l, item)
		}

		if addErr != nil {
			m.logger.Error("import-lists: add item failed",
				"title", item.Title, "error", addErr)
			item.Status = ItemStatusFailed
		} else {
			item.Status = ItemStatusAdded
		}

		if err := m.store.UpsertItem(ctx, item); err != nil {
			m.logger.Error("import-lists: update item status failed", "error", err)
		}
	}
}

// resolveLibraryID converts a library path (stored on an ImportList) to the
// library row's UUID. When no library is selected, it uses the sole library
// configured for the media type.
func (m *SyncManager) resolveLibraryID(ctx context.Context, libraryPath, mediaType string) (string, error) {
	if m.librarySvc == nil {
		if libraryPath == "" {
			return "", fmt.Errorf("import-lists: library store not configured")
		}
		return libraryPath, nil
	}
	libs, err := m.librarySvc.List(ctx)
	if err != nil {
		return "", fmt.Errorf("import-lists: list libraries: %w", err)
	}
	if libraryPath != "" {
		// Check direct path match first, then fall back to ID match (in case the
		// import list was already configured with the library ID).
		for _, lib := range libs {
			if strings.EqualFold(strings.TrimRight(lib.Path, "/"), strings.TrimRight(libraryPath, "/")) {
				return lib.ID, nil
			}
		}
		for _, lib := range libs {
			if lib.ID == libraryPath {
				return lib.ID, nil
			}
		}
	}
	if libraryPath != "" {
		// No match — return what we have and let the downstream service report the error.
		return libraryPath, nil
	}

	var matching []libraries.Library
	for _, lib := range libs {
		if lib.MediaType == mediaType {
			matching = append(matching, lib)
		}
	}
	switch len(matching) {
	case 1:
		return matching[0].ID, nil
	case 0:
		return "", fmt.Errorf("import-lists: no %s library configured", mediaType)
	default:
		return "", fmt.Errorf("import-lists: multiple %s libraries configured; select one in Import Lists", mediaType)
	}
}

// addMovieToLibrary adds a movie to the library via the movies service.
func (m *SyncManager) addMovieToLibrary(ctx context.Context, l *ImportList, item *ImportListItem) error {
	if m.moviesSvc == nil {
		return fmt.Errorf("movies service not configured")
	}
	m.resolveMovieIdentity(ctx, item, string(MediaTypeMovie))

	// Check if the movie already exists in the library by TMDb ID or IMDb ID.
	if item.TMDbID != "" && item.TMDbID != "0" {
		existing, err := m.moviesSvc.GetMovieByTMDBID(ctx, item.TMDbID)
		if err == nil && existing != nil {
			return nil // already in library
		}
	}
	if item.IMDbID != "" {
		existing, err := m.moviesSvc.GetMovieByIMDBID(ctx, item.IMDbID)
		if err == nil && existing != nil {
			return nil // already in library
		}
	}

	libraryID, err := m.resolveLibraryID(ctx, l.LibraryPath, string(MediaTypeMovie))
	if err != nil {
		return err
	}

	year := 0
	if item.Year != nil {
		year = *item.Year
	}

	tmdbID := item.TMDbID
	imdbID := item.IMDbID

	movie := &movies.Movie{
		ID:               makeMovieSlug(item.Title, year),
		Title:            item.Title,
		Year:             year,
		MonitoringStatus: movies.MonitoringStatusMonitored,
		Status:           movies.MovieStatusMissing,
		QualityProfileID: l.QualityProfileID,
		LibraryID:        libraryID,
	}
	if tmdbID != "" && tmdbID != "0" {
		movie.TMDBID = &tmdbID
	}
	if imdbID != "" {
		movie.IMDBID = &imdbID
	}
	if item.TVDbID != "" {
		movie.TVDBID = &item.TVDbID
	}

	if err := m.moviesSvc.AddMovie(ctx, movie); err != nil {
		// If the movie already exists (duplicate slug), treat as success.
		if strings.Contains(err.Error(), "UNIQUE constraint") || strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("add movie %q: %w", item.Title, err)
	}

	// Enrich metadata (poster, overview, genres, etc.) from TMDb.
	if err := m.moviesSvc.RefreshMovie(ctx, movie.ID); err != nil {
		m.logger.Warn("import-lists: metadata enrichment failed (movie added without poster)",
			"title", item.Title, "error", err)
	}

	m.logger.Info("import-lists: added movie", "title", item.Title, "tmdb_id", tmdbID)
	return nil
}

// addSeriesToLibrary adds a series to the library via the series service.
func (m *SyncManager) addSeriesToLibrary(ctx context.Context, l *ImportList, item *ImportListItem) error {
	if m.seriesSvc == nil {
		return fmt.Errorf("series service not configured")
	}

	libraryID, err := m.resolveLibraryID(ctx, l.LibraryPath, string(MediaTypeSeries))
	if err != nil {
		return err
	}

	req := &series.AddSeriesRequest{
		TMDBID:           item.TMDbID,
		QualityProfileID: l.QualityProfileID,
		LibraryID:        libraryID,
		Search:           l.SearchOnAdd,
	}

	if _, err := m.seriesSvc.AddSeries(ctx, req); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint") || strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("add series %q: %w", item.Title, err)
	}

	m.logger.Info("import-lists: added series", "title", item.Title, "tmdb_id", item.TMDbID)
	return nil
}

// addArtistToLibrary adds a music artist to the library via the music service.
// The import-list item's ExternalID carries the MusicBrainz artist MBID.
func (m *SyncManager) addArtistToLibrary(ctx context.Context, l *ImportList, item *ImportListItem) error {
	if m.musicSvc == nil {
		return fmt.Errorf("music service not configured")
	}
	mbid := strings.TrimSpace(item.ExternalID)
	if mbid == "" {
		return fmt.Errorf("music item %q has no MusicBrainz id", item.Title)
	}

	monitoring := string(music.MonitoringMonitored)
	if l.MonitorType == MonitorNone {
		monitoring = string(music.MonitoringUnmonitored)
	}

	libraryID, err := m.resolveLibraryID(ctx, l.LibraryPath, string(MediaTypeMusic))
	if err != nil {
		return err
	}

	req := music.AddArtistRequest{
		MBID:             mbid,
		QualityProfileID: l.QualityProfileID,
		LibraryID:        libraryID,
		MonitoringStatus: monitoring,
		Search:           l.SearchOnAdd,
	}

	if _, err := m.musicSvc.AddArtist(ctx, req); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint") || strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("add artist %q: %w", item.Title, err)
	}

	m.logger.Info("import-lists: added artist", "title", item.Title, "mbid", mbid)
	return nil
}

// makeMovieSlug generates a URL-safe slug for a movie.
func makeMovieSlug(title string, year int) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' || r == '_' {
			return '-'
		}
		return -1
	}, s)
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if s == "" {
		s = "untitled"
	}
	if year > 0 {
		s = s + "-" + strconv.Itoa(year)
	}
	return s
}
