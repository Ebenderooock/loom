package series

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeEpisodeProvider is a test EpisodeProvider returning canned data.
type fakeEpisodeProvider struct {
	resolveID   int
	resolveErr  error
	episodes    []ProviderEpisode
	episodesErr error

	resolvedTitle string
	resolvedYear  int
}

func (f *fakeEpisodeProvider) ResolveSeriesID(_ context.Context, title string, year int, _ map[string]string) (int, error) {
	f.resolvedTitle = title
	f.resolvedYear = year
	return f.resolveID, f.resolveErr
}

func (f *fakeEpisodeProvider) SeriesEpisodes(_ context.Context, _ int) ([]ProviderEpisode, error) {
	return f.episodes, f.episodesErr
}

// soloLevelingEpisodes mirrors the issue: TVDB splits into S1 (12) + S2 (13).
func soloLevelingEpisodes() []ProviderEpisode {
	var eps []ProviderEpisode
	for i := 1; i <= 12; i++ {
		eps = append(eps, ProviderEpisode{SeasonNumber: 1, EpisodeNumber: i, AbsoluteNumber: i})
	}
	for i := 1; i <= 13; i++ {
		eps = append(eps, ProviderEpisode{SeasonNumber: 2, EpisodeNumber: i, AbsoluteNumber: 12 + i})
	}
	return eps
}

func TestBuildSeasonsAndEpisodes_MultiCour(t *testing.T) {
	ts := time.Now()
	seasons, episodes := buildSeasonsAndEpisodes("solo-leveling-2024", soloLevelingEpisodes(), ts)

	if len(seasons) != 2 {
		t.Fatalf("expected 2 seasons, got %d", len(seasons))
	}
	if seasons[0].SeasonNumber != 1 || seasons[0].EpisodeCount != 12 {
		t.Fatalf("season 1 wrong: %+v", seasons[0])
	}
	if seasons[1].SeasonNumber != 2 || seasons[1].EpisodeCount != 13 {
		t.Fatalf("season 2 wrong: %+v", seasons[1])
	}
	if len(episodes) != 25 {
		t.Fatalf("expected 25 episodes, got %d", len(episodes))
	}

	// S02E01 must exist and belong to season 2 (this is what release matching needs).
	want := "solo-leveling-2024-s02-e001"
	var found *Episode
	for _, e := range episodes {
		if e.ID == want {
			found = e
			break
		}
	}
	if found == nil {
		t.Fatalf("expected episode id %q (S02E01) to exist", want)
	}
	if found.SeasonID != "solo-leveling-2024-s02" || found.EpisodeNumber != 1 {
		t.Fatalf("S02E01 mapped incorrectly: %+v", found)
	}
}

func TestBuildSeasonsAndEpisodes_SkipsInvalidAndDuplicates(t *testing.T) {
	ts := time.Now()
	eps := []ProviderEpisode{
		{SeasonNumber: 1, EpisodeNumber: 1},
		{SeasonNumber: 1, EpisodeNumber: 1},  // duplicate
		{SeasonNumber: 1, EpisodeNumber: 0},  // invalid episode
		{SeasonNumber: -1, EpisodeNumber: 5}, // invalid season
		{SeasonNumber: 0, EpisodeNumber: 1},  // specials kept
	}
	seasons, episodes := buildSeasonsAndEpisodes("show", eps, ts)
	if len(episodes) != 2 {
		t.Fatalf("expected 2 episodes (dedup + skip invalid), got %d", len(episodes))
	}
	if len(seasons) != 2 {
		t.Fatalf("expected 2 seasons (1 and specials), got %d", len(seasons))
	}
	// Specials season title.
	for _, se := range seasons {
		if se.SeasonNumber == 0 && se.Title != "Specials" {
			t.Fatalf("expected specials title, got %q", se.Title)
		}
	}
}

func TestPopulateProviderEpisodes_AnimeUsesTVDB(t *testing.T) {
	repo := newMockRepo()
	fp := &fakeEpisodeProvider{resolveID: 999, episodes: soloLevelingEpisodes()}
	svc := NewService(repo, "", WithEpisodeProvider(fp)).(*service)

	tvdbID := "" // none stored -> must resolve via provider
	sr := &Series{ID: "solo-leveling-2024", Title: "Solo Leveling", Year: 2024, SeriesType: TypeAnime}
	_ = tvdbID

	ok, err := svc.populateProviderEpisodes(context.Background(), sr, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatalf("expected episodes to be stored")
	}
	if got := len(repo.episodes["solo-leveling-2024"]); got != 25 {
		t.Fatalf("expected 25 episodes stored, got %d", got)
	}
	if got := len(repo.seasons["solo-leveling-2024"]); got != 2 {
		t.Fatalf("expected 2 seasons stored, got %d", got)
	}
	// Resolved TVDB ID must be written back for persistence.
	if sr.TVDBID == nil || *sr.TVDBID != "999" {
		t.Fatalf("expected resolved TVDB id 999 to be set, got %v", sr.TVDBID)
	}
	if fp.resolvedTitle != "Solo Leveling" || fp.resolvedYear != 2024 {
		t.Fatalf("resolver received wrong args: %q %d", fp.resolvedTitle, fp.resolvedYear)
	}
}

func TestPopulateProviderEpisodes_UnresolvedReturnsFalse(t *testing.T) {
	repo := newMockRepo()
	fp := &fakeEpisodeProvider{resolveID: 0} // cannot resolve
	svc := NewService(repo, "", WithEpisodeProvider(fp)).(*service)

	sr := &Series{ID: "x", Title: "Unknown", SeriesType: TypeAnime}
	ok, err := svc.populateProviderEpisodes(context.Background(), sr, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected ok=false when provider cannot resolve")
	}
	if len(repo.episodes["x"]) != 0 {
		t.Fatalf("expected no episodes stored")
	}
}

func TestPopulateProviderEpisodes_ProviderErrorPropagates(t *testing.T) {
	repo := newMockRepo()
	fp := &fakeEpisodeProvider{resolveID: 5, episodesErr: errors.New("boom")}
	svc := NewService(repo, "", WithEpisodeProvider(fp)).(*service)

	sr := &Series{ID: "x", Title: "Anime", SeriesType: TypeAnime, TVDBID: ptr("5")}
	ok, err := svc.populateProviderEpisodes(context.Background(), sr, time.Now())
	if err == nil {
		t.Fatalf("expected error to propagate")
	}
	if ok {
		t.Fatalf("expected ok=false on provider error")
	}
}

func TestUseTVDBEpisodes(t *testing.T) {
	svcNoProvider := NewService(newMockRepo(), "").(*service)
	if svcNoProvider.useTVDBEpisodes(&Series{SeriesType: TypeAnime}) {
		t.Fatalf("should be false without a provider")
	}

	svc := NewService(newMockRepo(), "", WithEpisodeProvider(&fakeEpisodeProvider{})).(*service)
	if svc.useTVDBEpisodes(&Series{SeriesType: TypeStandard}) {
		t.Fatalf("standard series must not use TVDB")
	}
	if !svc.useTVDBEpisodes(&Series{SeriesType: TypeAnime}) {
		t.Fatalf("anime series with provider must use TVDB")
	}
}

func TestResolveTVDBID_PrefersStored(t *testing.T) {
	fp := &fakeEpisodeProvider{resolveID: 111}
	svc := NewService(newMockRepo(), "", WithEpisodeProvider(fp)).(*service)
	sr := &Series{ID: "x", Title: "T", TVDBID: ptr("42"), SeriesType: TypeAnime}
	if got := svc.resolveTVDBID(context.Background(), sr); got != 42 {
		t.Fatalf("expected stored id 42, got %d", got)
	}
	if fp.resolvedTitle != "" {
		t.Fatalf("resolver should not be called when id is stored")
	}
}

func ptr(s string) *string { return &s }

func TestDetectSeriesType(t *testing.T) {
	cases := []struct {
		name    string
		details map[string]interface{}
		want    SeriesType
	}{
		{"japanese animation", map[string]interface{}{"original_language": "ja", "genres": []interface{}{map[string]interface{}{"id": float64(16), "name": "Animation"}}}, TypeAnime},
		{"jp origin", map[string]interface{}{"origin_country": []interface{}{"JP"}, "genres": []interface{}{map[string]interface{}{"name": "Animation"}}}, TypeAnime},
		{"western animation", map[string]interface{}{"original_language": "en", "genres": []interface{}{map[string]interface{}{"id": float64(16)}}}, TypeStandard},
		{"japanese live action", map[string]interface{}{"original_language": "ja", "genres": []interface{}{map[string]interface{}{"id": float64(18)}}}, TypeStandard},
	}
	for _, tc := range cases {
		if got := detectSeriesType(tc.details); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// soloLevelingTMDB serves TMDB's single 25-episode season plus the "Seasons"
// production episode group that splits it into S1 (12) + S2 (13).
func soloLevelingTMDB(r *http.Request) (*http.Response, error) {
	body := `{"name":"Solo Leveling","first_air_date":"2024-01-07","original_language":"ja",
		"genres":[{"id":16,"name":"Animation"}],"seasons":[{"season_number":1,"episode_count":25}]}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/episode_groups"):
		body = `{"results":[
			{"id":"airdate","type":1,"group_count":2},
			{"id":"prod","type":6,"group_count":2}]}`
	case strings.HasSuffix(r.URL.Path, "/episode_group/prod"):
		var s1, s2 []string
		for i := 0; i < 12; i++ {
			s1 = append(s1, fmt.Sprintf(`{"name":"S1 %d","order":%d}`, i+1, i))
		}
		for i := 0; i < 13; i++ {
			s2 = append(s2, fmt.Sprintf(`{"name":"S2 %d","order":%d}`, i+1, i))
		}
		body = `{"groups":[
			{"name":"Season 2 -Arise from the Shadow-","order":2,"episodes":[` + strings.Join(s2, ",") + `]},
			{"name":"Season 1","order":1,"episodes":[` + strings.Join(s1, ",") + `]}]}`
	case strings.Contains(r.URL.Path, "/episode_group/"):
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	case strings.Contains(r.URL.Path, "/season/"):
		var eps []string
		for i := 1; i <= 25; i++ {
			eps = append(eps, fmt.Sprintf(`{"episode_number":%d}`, i))
		}
		body = `{"episodes":[` + strings.Join(eps, ",") + `]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func TestAddSeries_AnimeWithoutTVDBUsesTMDBSeasonGroup(t *testing.T) {
	repo := newMockRepo()
	svc := NewService(repo, "").(*service)
	svc.httpClient = &http.Client{Transport: airingFixtureTransport(soloLevelingTMDB)}

	sr, err := svc.AddSeries(context.Background(), &AddSeriesRequest{TMDBID: "127532"})
	if err != nil {
		t.Fatal(err)
	}
	if sr.SeriesType != TypeAnime {
		t.Fatalf("expected auto-detected anime, got %q", sr.SeriesType)
	}
	seasons := repo.seasons[sr.ID]
	if len(seasons) != 2 {
		t.Fatalf("expected 2 seasons from TMDB episode group, got %d", len(seasons))
	}
	s2 := 0
	for _, e := range repo.episodes[sr.ID] {
		if strings.HasSuffix(e.SeasonID, "-s02") {
			s2++
		}
	}
	if s2 != 13 {
		t.Fatalf("expected 13 season 2 episodes, got %d", s2)
	}
}

func TestRefreshSeries_StandardKeepsTMDBDefaultSeasons(t *testing.T) {
	repo := newMockRepo()
	svc := NewService(repo, "").(*service)
	svc.httpClient = &http.Client{Transport: airingFixtureTransport(soloLevelingTMDB)}
	ctx := context.Background()

	sr, err := svc.AddSeries(ctx, &AddSeriesRequest{TMDBID: "127532", SeriesType: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(repo.seasons[sr.ID]); n != 1 {
		t.Fatalf("standard series should keep TMDB's single season, got %d", n)
	}

	sr.SeriesType = TypeAnime
	if err := svc.UpdateSeries(ctx, sr); err != nil {
		t.Fatal(err)
	}
	if err := svc.RefreshSeries(ctx, sr.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(repo.seasons[sr.ID]); n != 2 {
		t.Fatalf("anime refresh should split into 2 seasons, got %d", n)
	}
}
