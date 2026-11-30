package importlists

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestUpdatePlexListPreservesConfiguration(t *testing.T) {
	ctx := context.Background()
	store := discoverStore(t)
	list := &ImportList{
		Name: "Plex", ListType: ListTypePlexWatchlist, Enabled: true,
		URL: "https://example.com/feed", LibraryPath: "/movies",
		MediaType: MediaTypeMovie, SearchOnAdd: true, Mode: ListModeAuto,
	}
	if err := store.Create(ctx, list); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Put("/{id}", updateList(store))
	req := httptest.NewRequest(http.MethodPut, "/"+list.ID, strings.NewReader(`{"mode":"discover"}`))
	resp := httptest.NewRecorder()
	r.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("update: %d %s", resp.Code, resp.Body.String())
	}
	got, err := store.Get(ctx, list.ID)
	if err != nil || got.URL != list.URL || got.LibraryPath != list.LibraryPath || !got.Enabled || !got.SearchOnAdd || got.Mode != ListModeDiscover {
		t.Fatalf("configuration after update: %+v, %v", got, err)
	}
}
