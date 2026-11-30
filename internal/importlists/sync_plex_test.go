package importlists

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ebenderooock/loom/internal/connect"
)

type plexConnectionsStub struct {
	connections []*connect.Connection
	err         error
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
			body = `{"MediaContainer":{"Metadata":[{"Guid":[{"id":"tmdb://88"}]}]}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })
	if err := manager.SyncList(ctx, list); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListItems(ctx, list.ID)
	if err != nil || len(items) != 1 || items[0].TMDbID != "88" || items[0].MediaType != "series" {
		t.Fatalf("stored items = %+v, %v", items, err)
	}
	stored, err := store.Get(ctx, list.ID)
	if err != nil || stored.LastSync == nil {
		t.Fatalf("last sync not persisted: %+v, %v", stored, err)
	}
}
