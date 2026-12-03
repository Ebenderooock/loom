package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestPlexWatchlistFetch(t *testing.T) {
	for _, mediaType := range []string{"movie", "series"} {
		t.Run(mediaType, func(t *testing.T) {
			p := NewPlexWatchlist(mediaType)
			var paths []string
			p.client.Transport = imdbRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "discover.provider.plex.tv" || req.Header.Get("X-Plex-Token") != "account-token" || req.Header.Get("Accept") != "application/json" {
					t.Fatalf("unexpected request: %v", req)
				}
				paths = append(paths, req.URL.Path)
				switch req.URL.Path {
				case "/library/sections/watchlist/all":
					if req.URL.Query().Get("X-Plex-Container-Size") != "100" {
						t.Fatal("missing page size")
					}
					switch req.URL.Query().Get("X-Plex-Container-Start") {
					case "0":
						return imdbResponse(200, `{"MediaContainer":{"totalSize":2,"Metadata":[{"key":"/library/metadata/film","title":"Film","year":2024,"type":"movie"}]}}`), nil
					case "1":
						return imdbResponse(200, `{"MediaContainer":{"totalSize":2,"Metadata":[{"key":"/library/metadata/show/children","title":"Show","type":"show"}]}}`), nil
					}
				case "/library/metadata/film":
					if req.URL.Query().Get("includeGuids") != "1" {
						return imdbResponse(200, `{"MediaContainer":{"Metadata":[{}]}}`), nil
					}
					return imdbResponse(200, `{"MediaContainer":{"Metadata":[{"Guid":[{"id":"imdb://tt123"},{"id":"tmdb://42"},{"id":"tvdb://9"}]}]}}`), nil
				case "/library/metadata/show":
					if req.URL.Query().Get("includeGuids") != "1" {
						return imdbResponse(200, `{"MediaContainer":{"Metadata":[{}]}}`), nil
					}
					return imdbResponse(200, `{"MediaContainer":{"Metadata":[{"year":2023,"Guid":[{"id":"tvdb://7"},{"id":"tmdb://88"}]}]}}`), nil
				}
				t.Fatalf("unexpected request %s", req.URL)
				return nil, nil
			})
			items, err := p.Fetch(context.Background(), ProviderConfig{AccessToken: "account-token"})
			if err != nil {
				t.Fatal(err)
			}
			want := []Item{{ExternalID: "/library/metadata/film", Title: "Film", Year: 2024, IMDbID: "tt123", TMDbID: "42", TVDbID: "9", MediaType: "movie"}}
			wantPaths := []string{"/library/sections/watchlist/all", "/library/metadata/film", "/library/sections/watchlist/all"}
			if mediaType == "series" {
				want = []Item{{ExternalID: "/library/metadata/show", Title: "Show", Year: 2023, TMDbID: "88", TVDbID: "7", MediaType: "series"}}
				wantPaths = []string{"/library/sections/watchlist/all", "/library/sections/watchlist/all", "/library/metadata/show"}
			}
			if !reflect.DeepEqual(items, want) || !reflect.DeepEqual(paths, wantPaths) {
				t.Fatalf("items = %+v, paths = %v", items, paths)
			}
		})
	}
}

func TestPlexWatchlistMetadataWithoutGUIDs(t *testing.T) {
	for _, entryGUID := range []string{"", `,"Guid":[{"id":"tmdb://42"}]`} {
		p := NewPlexWatchlist("movie")
		p.client.Transport = imdbRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/library/sections/watchlist/all" {
				return imdbResponse(200, `{"MediaContainer":{"totalSize":1,"Metadata":[{"key":"/library/metadata/film","title":"Film","type":"movie"`+entryGUID+`}]}}`), nil
			}
			return imdbResponse(200, `{"MediaContainer":{"Metadata":[{}]}}`), nil
		})
		items, err := p.Fetch(context.Background(), ProviderConfig{AccessToken: "token"})
		if entryGUID == "" {
			if err == nil || !strings.Contains(err.Error(), "no external IDs") {
				t.Fatalf("missing IDs should fail explicitly: %v, %v", items, err)
			}
		} else if err != nil || len(items) != 1 || items[0].TMDbID != "42" {
			t.Fatalf("watchlist entry IDs were lost: %v, %v", items, err)
		}
	}
}

func TestPlexWatchlistRSSGUIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<rss><channel>
			<item><title>Film (2024)</title><link>https://watch.plex.tv/movie/film</link><category>movie</category>
				<guid>imdb://tt123</guid><guid>tmdb://42</guid><guid>tvdb://9</guid></item>
			<item><title>Show (2023)</title><link>https://watch.plex.tv/show/show</link><category>show</category>
				<guid>tvdb://7</guid></item>
			</channel></rss>`))
	}))
	defer server.Close()
	items, err := NewPlexWatchlist("movie").Fetch(context.Background(), ProviderConfig{URL: server.URL})
	want := []Item{
		{ExternalID: "tvdb://9", Title: "Film", Year: 2024, IMDbID: "tt123", TMDbID: "42", TVDbID: "9", MediaType: "movie"},
		{ExternalID: "tvdb://7", Title: "Show", Year: 2023, TVDbID: "7", MediaType: "series"},
	}
	if err != nil || !reflect.DeepEqual(items, want) {
		t.Fatalf("RSS IDs = %+v, %v; want %+v", items, err, want)
	}
}

func TestPlexWatchlistFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"unauthorized", "", 401},
		{"bad json", "bad", 200},
		{"missing pagination", `{"MediaContainer":{"Metadata":[]}}`, 200},
		{"incomplete page", `{"MediaContainer":{"totalSize":1,"Metadata":[]}}`, 200},
		{"unsafe metadata key", `{"MediaContainer":{"totalSize":1,"Metadata":[{"key":"https://evil.example/","title":"Film","type":"movie"}]}}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPlexWatchlist("movie")
			p.client.Transport = imdbRoundTripper(func(*http.Request) (*http.Response, error) {
				return imdbResponse(tc.status, tc.body), nil
			})
			if _, err := p.Fetch(context.Background(), ProviderConfig{AccessToken: "secret"}); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("expected safe error, got %v", err)
			}
		})
	}
	p := NewPlexWatchlist("movie")
	if _, err := p.Fetch(context.Background(), ProviderConfig{}); err == nil {
		t.Fatal("missing token accepted")
	}
	p.client.Transport = imdbRoundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("secret")
	})
	if _, err := p.Fetch(context.Background(), ProviderConfig{AccessToken: "secret"}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected sanitized transport error, got %v", err)
	}
}

func TestPlexWatchlistEmptyAndLegacyRSS(t *testing.T) {
	p := NewPlexWatchlist("movie")
	p.client.Transport = imdbRoundTripper(func(*http.Request) (*http.Response, error) {
		return imdbResponse(200, `{"MediaContainer":{"totalSize":0}}`), nil
	})
	items, err := p.Fetch(context.Background(), ProviderConfig{AccessToken: "token"})
	if err != nil || len(items) != 0 {
		t.Fatalf("empty watchlist = %v, %v", items, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<rss><channel><item><title>Film (2024)</title><guid>film</guid></item></channel></rss>`))
	}))
	defer server.Close()
	items, err = p.Fetch(context.Background(), ProviderConfig{URL: server.URL})
	if err != nil || len(items) != 1 || items[0].ExternalID != "film" {
		t.Fatalf("legacy RSS = %v, %v", items, err)
	}
}
