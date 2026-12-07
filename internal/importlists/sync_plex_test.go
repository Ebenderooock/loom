package importlists

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ebenderooock/loom/internal/connect"
	"github.com/ebenderooock/loom/internal/metadata/tmdb"
	"github.com/ebenderooock/loom/internal/movies"
)

type plexConnectionsStub struct {
	connections []*connect.Connection
	err         error
}

type plexMovieService struct {
	movies.Service
	added *movies.Movie
}

func (s *plexMovieService) GetMovieByTMDBID(context.Context, string) (*movies.Movie, error) {
	return nil, nil
}

func (s *plexMovieService) GetMovieByIMDBID(context.Context, string) (*movies.Movie, error) {
	return nil, nil
}

func (s *plexMovieService) AddMovie(_ context.Context, movie *movies.Movie) error {
	s.added = movie
	return nil
}

func (s *plexMovieService) RefreshMovie(context.Context, string) error { return nil }

func TestPlexSyncAutoAddPreservesExternalIDs(t *testing.T) {
	for _, source := range []string{"account", "rss"} {
		t.Run(source, func(t *testing.T) {
			testPlexSyncAutoAddPreservesExternalIDs(t, source)
		})
	}
}

func testPlexSyncAutoAddPreservesExternalIDs(t *testing.T, source string) {
	t.Helper()
	ctx := context.Background()
	store := discoverStore(t)
	list := &ImportList{Name: "Plex movies", ListType: ListTypePlexWatchlist, MediaType: MediaTypeMovie,
		Mode: ListModeAuto, AccessToken: "token", LibraryPath: "/movies"}
	if source == "rss" {
		list.URL = "https://rss.plex.tv/synthetic-feed"
	}
	if err := store.Create(ctx, list); err != nil {
		t.Fatal(err)
	}
	manager := NewSyncManager(store, nil)
	movieService := &plexMovieService{}
	manager.SetMoviesService(movieService)
	original := http.DefaultTransport
	http.DefaultTransport = plexTransport(func(req *http.Request) (*http.Response, error) {
		body := `{"MediaContainer":{"totalSize":1,"Metadata":[{"key":"/library/metadata/film","title":"Film","type":"movie"}]}}`
		if req.URL.Path == "/library/metadata/film" {
			body = `{"MediaContainer":{"Metadata":[{"Guid":[{"id":"imdb://tt123"},{"id":"tmdb://42"},{"id":"tvdb://9"}]}]}}`
		}
		if req.URL.Path == "/synthetic-feed" {
			body = `<rss><channel><item><title>Film</title><link>https://watch.plex.tv/movie/film</link>
				<category>movie</category><guid>imdb://tt123</guid><guid>tmdb://42</guid><guid>tvdb://9</guid>
				</item></channel></rss>`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })
	if err := manager.SyncList(ctx, list); err != nil {
		t.Fatal(err)
	}
	added := movieService.added
	if added == nil || added.IMDBID == nil || *added.IMDBID != "tt123" ||
		added.TMDBID == nil || *added.TMDBID != "42" || added.TVDBID == nil || *added.TVDBID != "9" {
		t.Fatalf("movie external IDs lost: %+v", added)
	}
	items, err := store.ListItems(ctx, list.ID)
	if err != nil || len(items) != 1 || items[0].IMDbID != "tt123" || items[0].TMDbID != "42" || items[0].TVDbID != "9" || items[0].Status != ItemStatusAdded {
		t.Fatalf("stored source IDs lost: %+v, %v", items, err)
	}
}

func TestPlexSyncRequiresConnection(t *testing.T) {
	ctx := context.Background()
	store := discoverStore(t)
	list := &ImportList{Name: "Plex missing", ListType: ListTypePlexWatchlist, MediaType: MediaTypeMovie, Mode: ListModeDiscover}
	if err := store.Create(ctx, list); err != nil {
		t.Fatal(err)
	}
	manager := NewSyncManager(store, nil)
	manager.SetConnectService(plexConnectionsStub{connections: []*connect.Connection{
		{Provider: connect.ProviderPlex, Enabled: false, Settings: connect.ProviderSettings{APIKey: "disabled"}},
	}})
	if err := manager.SyncList(ctx, list); err == nil || !strings.Contains(err.Error(), "connect an enabled Plex") {
		t.Fatalf("expected missing connection error, got %v", err)
	}
	manager.SetConnectService(plexConnectionsStub{err: errors.New("database unavailable")})
	if err := manager.SyncList(ctx, list); err == nil || !strings.Contains(err.Error(), "unable to load connections") {
		t.Fatalf("expected connection lookup error, got %v", err)
	}
	stored, err := store.Get(ctx, list.ID)
	if err != nil || stored.LastSync != nil {
		t.Fatalf("failed sync changed last sync: %+v, %v", stored, err)
	}
}

func (s plexConnectionsStub) ListConnections(context.Context) ([]*connect.Connection, error) {
	return s.connections, s.err
}

type plexTransport func(*http.Request) (*http.Response, error)

func (f plexTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPlexSyncEnrichesMissingIMDbID(t *testing.T) {
	for _, mediaType := range []MediaType{MediaTypeMovie, MediaTypeSeries} {
		for _, cached := range []bool{false, true} {
			name := string(mediaType) + "/new"
			if cached {
				name = string(mediaType) + "/cached"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				store := discoverStore(t)
				list := &ImportList{Name: "Plex", ListType: ListTypePlexWatchlist, MediaType: mediaType,
					Mode: ListModeDiscover, AccessToken: "token"}
				if err := store.Create(ctx, list); err != nil {
					t.Fatal(err)
				}
				if cached {
					if err := store.UpsertItem(ctx, &ImportListItem{
						ListID: list.ID, ExternalID: "/library/metadata/title", Title: "Title",
						TMDbID: "42", MediaType: string(mediaType), Status: ItemStatusAdded,
						PosterPath: "/cached.jpg", Genres: []string{"Drama"},
					}); err != nil {
						t.Fatal(err)
					}
				}
				requests := 0
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests++
					path := "/movie/42"
					if mediaType == MediaTypeSeries {
						path = "/tv/42"
					}
					if r.URL.Path != path || r.URL.Query().Get("append_to_response") != "external_ids" {
						t.Errorf("unexpected metadata request: %s", r.URL)
					}
					_, _ = io.WriteString(w, `{"id":42,"title":"Title","name":"Title","imdb_id":"tt123",
						"external_ids":{"imdb_id":"tt123","tvdb_id":7},"poster_path":"/poster.jpg","genres":[{"id":18,"name":"Drama"}]}`)
				}))
				defer upstream.Close()
				original := http.DefaultTransport
				http.DefaultTransport = plexTransport(func(req *http.Request) (*http.Response, error) {
					if req.URL.Host != "discover.provider.plex.tv" {
						return original.RoundTrip(req)
					}
					kind := "movie"
					if mediaType == MediaTypeSeries {
						kind = "show"
					}
					body := `{"MediaContainer":{"totalSize":1,"Metadata":[{"key":"/library/metadata/title","title":"Title","type":"` + kind + `"}]}}`
					if req.URL.Path == "/library/metadata/title" {
						body = `{"MediaContainer":{"Metadata":[{"Guid":[{"id":"tmdb://42"}]}]}}`
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
				})
				t.Cleanup(func() { http.DefaultTransport = original })
				manager := NewSyncManager(store, nil)
				manager.SetTMDBClient(tmdb.NewClient(tmdb.Config{APIKey: "test", BaseURL: upstream.URL}))
				for range 2 {
					if err := manager.SyncList(ctx, list); err != nil {
						t.Fatal(err)
					}
					items, err := store.ListItems(ctx, list.ID)
					if err != nil || len(items) != 1 || items[0].IMDbID != "tt123" || items[0].TMDbID != "42" || items[0].TVDbID != "7" {
						t.Fatalf("cached external IDs = %+v, %v", items, err)
					}
					if cached && (items[0].Status != ItemStatusAdded || items[0].PosterPath != "/cached.jpg") {
						t.Fatalf("resync changed status or cached artwork: %+v", items[0])
					}
				}
				if requests != 1 {
					t.Fatalf("external IDs should be cached, got %d TMDB requests", requests)
				}
				item, err := store.FindItemByExternalID(ctx, list.ID, "/library/metadata/title")
				if err != nil || item == nil {
					t.Fatalf("find cached item: %v", err)
				}
				item.IMDbID, item.TVDbID = "tt789", "99"
				item.PosterPath = ""
				if err := store.UpsertItem(ctx, item); err != nil {
					t.Fatal(err)
				}
				if err := manager.SyncList(ctx, list); err != nil {
					t.Fatal(err)
				}
				item, err = store.FindItemByExternalID(ctx, list.ID, item.ExternalID)
				if err != nil || item == nil || item.IMDbID != "tt789" || item.TVDbID != "99" {
					t.Fatalf("existing IDs overwritten by missing Plex IDs or TMDB enrichment: %+v, %v", item, err)
				}
			})
		}
	}
}

func TestPlexSyncUsesEnabledConnection(t *testing.T) {
	ctx := context.Background()
	store := discoverStore(t)
	list := &ImportList{Name: "Plex", ListType: ListTypePlexWatchlist, MediaType: MediaTypeSeries, Mode: ListModeDiscover, Enabled: true}
	if err := store.Create(ctx, list); err != nil {
		t.Fatal(err)
	}
	manager := NewSyncManager(store, nil)
	manager.SetConnectService(plexConnectionsStub{connections: []*connect.Connection{
		{Provider: connect.ProviderPlex, Enabled: false, Settings: connect.ProviderSettings{APIKey: "disabled"}},
		{Provider: connect.ProviderPlex, Enabled: true, Settings: connect.ProviderSettings{APIKey: "account-token"}},
	}})
	original := http.DefaultTransport
	http.DefaultTransport = plexTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("X-Plex-Token") != "account-token" {
			t.Fatalf("wrong connection token")
		}
		body := `{"MediaContainer":{"totalSize":1,"Metadata":[{"key":"/library/metadata/show","title":"Show","type":"show"}]}}`
		if req.URL.Path == "/library/metadata/show" {
			body = `{"MediaContainer":{"Metadata":[{"Guid":[{"id":"tmdb://88"},{"id":"imdb://tt456"},{"id":"tvdb://7"}]}]}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })
	if err := manager.SyncList(ctx, list); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListItems(ctx, list.ID)
	if err != nil || len(items) != 1 || items[0].TMDbID != "88" || items[0].IMDbID != "tt456" || items[0].TVDbID != "7" || items[0].MediaType != "series" {
		t.Fatalf("stored items = %+v, %v", items, err)
	}
	stored, err := store.Get(ctx, list.ID)
	if err != nil || stored.LastSync == nil {
		t.Fatalf("last sync not persisted: %+v, %v", stored, err)
	}
}
