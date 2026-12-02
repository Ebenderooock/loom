package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestContentWarningsHandler(t *testing.T) {
	for _, mediaType := range []string{"movie", "series"} {
		t.Run(mediaType, func(t *testing.T) {
			s, _, _ := titleActionFixture(t, mediaType)
			table := "movies"
			itemType := "Movie"
			if mediaType == "series" {
				table, itemType = "series", "TV"
			}
			if _, err := s.db.DB().Exec("UPDATE "+table+" SET tmdb_id = ? WHERE id = ?", "42", "title"); err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/items" {
					fmt.Fprintf(w, `[{"id":7,"itemTypeName":%q,"tmdbId":42}]`, itemType)
				} else {
					fmt.Fprint(w, `{"id":7,"name":"Title","topicItemStats":[{"topicId":153,"topicName":"a dog dies","yesSum":5,"noSum":2,"numComments":1}]}`)
				}
			}))
			defer upstream.Close()
			client := newWarningClient("secret")
			client.baseURL = upstream.URL
			router := chi.NewRouter()
			router.Get("/content-warnings/{mediaType}/{id}", s.contentWarnings(client))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/content-warnings/"+mediaType+"/title", nil))
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"yes_sum":5`) ||
				strings.Contains(response.Body.String(), "secret") || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
			}

			disabled := chi.NewRouter()
			disabled.Get("/content-warnings/{mediaType}/{id}", s.contentWarnings(newWarningClient("")))
			response = httptest.NewRecorder()
			disabled.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/content-warnings/"+mediaType+"/title", nil))
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("disabled: got %d", response.Code)
			}
		})
	}
}

func TestWarningLookupRequiresExactIdentityAndMediaType(t *testing.T) {
	var paths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "test-key" {
			t.Error("API key was not sent")
		}
		paths = append(paths, r.URL.RequestURI())
		switch r.URL.RequestURI() {
		case "/items?tmdb=42":
			fmt.Fprint(w, `[{"id":1,"name":"Wrong type","itemTypeName":"TV","tmdbId":42},{"id":2,"name":"Wrong identity","itemTypeName":"Movie","tmdbId":43}]`)
		case "/items?imdb=tt123":
			fmt.Fprint(w, `[{"id":3,"name":"Correct","itemTypeName":"Movie","imdbId":"tt123"}]`)
		case "/items/3":
			fmt.Fprint(w, `{"id":3,"name":"Correct","topicItemStats":[{"topicId":153,"topicName":"a dog dies","yesSum":5,"noSum":2,"numComments":1}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	client := newWarningClient("test-key")
	client.baseURL = upstream.URL
	tmdb, imdb := "42", "tt123"
	item, err := client.lookup(context.Background(), "movie", &tmdb, &imdb)
	if err != nil || item.ID != 3 || len(item.Topics) != 1 || item.Topics[0].YesSum != 5 {
		t.Fatalf("unexpected result: %+v, %v", item, err)
	}
	if strings.Join(paths, ",") != "/items?tmdb=42,/items?imdb=tt123,/items/3" {
		t.Fatalf("unexpected requests: %v", paths)
	}
}

func TestWarningLookupRejectsAmbiguousAndMissingMatches(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id":1,"itemTypeName":"TV","tmdbId":42},{"id":2,"itemTypeName":"TV","tmdbId":42}]`)
	}))
	defer upstream.Close()
	client := newWarningClient("test-key")
	client.baseURL = upstream.URL
	tmdb := "42"
	for _, test := range []struct {
		name string
		id   *string
	}{
		{"ambiguous", &tmdb},
		{"missing IDs", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := client.lookup(context.Background(), "series", test.id, nil)
			if !errors.Is(err, errWarningNotFound) {
				t.Fatalf("expected no unambiguous match, got %v", err)
			}
		})
	}
}

func TestWarningClientRejectsRedirect(t *testing.T) {
	redirected := false
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected = true
	}))
	defer destination.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer upstream.Close()
	client := newWarningClient("test-key")
	client.baseURL = upstream.URL
	var result []warningItem
	if err := client.get(context.Background(), "/items?tmdb=42", &result); err == nil || redirected {
		t.Fatalf("redirect was not rejected: err=%v redirected=%v", err, redirected)
	}
}

func TestWarningLookupReportsRateLimit(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()
	client := newWarningClient("test-key")
	client.baseURL = upstream.URL
	tmdb := "42"
	_, err := client.lookup(context.Background(), "movie", &tmdb, nil)
	if !errors.Is(err, errWarningRateLimited) {
		t.Fatalf("expected rate limit error, got %v", err)
	}
}
