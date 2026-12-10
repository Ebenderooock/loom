package connect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDoesTheDogDieProviderTest(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		status     int
		wantErr    string
		wantHeader string
	}{
		{name: "missing key", wantErr: "API key is required"},
		{name: "invalid key", key: "key with spaces", wantErr: "without spaces"},
		{name: "valid key", key: "synthetic-api-key", status: http.StatusOK, wantHeader: "synthetic-api-key"},
		{name: "rejected key", key: "synthetic-api-key", status: http.StatusUnauthorized, wantErr: "unexpected status 401", wantHeader: "synthetic-api-key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotKey string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotKey = r.Header.Get("X-API-KEY")
				w.WriteHeader(tt.status)
			}))
			defer server.Close()

			provider := &doesTheDogDieProvider{
				apiURL: server.URL,
			}
			err := provider.Test(context.Background(), ProviderSettings{APIKey: tt.key})
			if tt.wantErr == "" && err != nil {
				t.Fatalf("Test() error = %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("Test() error = %v, want containing %q", err, tt.wantErr)
			}
			if gotKey != tt.wantHeader {
				t.Fatalf("X-API-KEY = %q, want %q", gotKey, tt.wantHeader)
			}
		})
	}
}

func TestProviderForDoesTheDogDie(t *testing.T) {
	provider, err := ProviderFor(ProviderDoesTheDogDie)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := provider.(*doesTheDogDieProvider); !ok {
		t.Fatalf("ProviderFor() returned %T, want DoesTheDogDie provider", provider)
	}
}

func TestDoesTheDogDieProviderDoesNotFollowRedirects(t *testing.T) {
	redirected := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected <- struct{}{}
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()

	provider := &doesTheDogDieProvider{apiURL: redirect.URL}
	err := provider.Test(context.Background(), ProviderSettings{APIKey: "synthetic-api-key"})
	if err == nil || !strings.Contains(err.Error(), "unexpected status 302") {
		t.Fatalf("Test() error = %v, want redirect status error", err)
	}
	select {
	case <-redirected:
		t.Fatal("redirect target received the request")
	default:
	}
}
