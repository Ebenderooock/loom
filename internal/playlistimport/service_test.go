package playlistimport

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ebenderooock/loom/internal/metadata/musicbrainz"
)

func serviceTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE playlist_import_credentials (
		provider TEXT PRIMARY KEY, ciphertext TEXT NOT NULL, updated_at DATETIME NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSpotifyOAuthRefreshPreservesRefreshTokenLifetime(t *testing.T) {
	db := serviceTestDB(t)
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	var refreshRequests int
	service := NewSpotifyService(db, "sqlite", strings.Repeat("k", 32), nil, nil, nil,
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != spotifyTokenURL {
				t.Fatalf("unexpected token URL %q", r.URL)
			}
			id, secret, ok := r.BasicAuth()
			if !ok || id != "synthetic-client" || secret != "synthetic-secret" {
				t.Fatalf("unexpected synthetic Basic auth")
			}
			form, _ := url.ParseQuery(readBody(t, r))
			if form.Get("grant_type") == "authorization_code" {
				return response(http.StatusOK, `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","expires_in":3600}`), nil
			}
			if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "synthetic-refresh" {
				t.Fatalf("unexpected refresh form")
			}
			refreshRequests++
			// Spotify may omit refresh_token in a refresh response.
			return response(http.StatusOK, `{"access_token":"synthetic-access-2","expires_in":3600}`), nil
		}))
	service.now = func() time.Time { return now }
	if err := service.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	authorizeURL, err := service.BeginAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if parsed.Query().Get("scope") != spotifyScopes {
		t.Fatalf("unexpected scopes: %q", parsed.Query().Get("scope"))
	}
	if err := service.CompleteAuthorization(context.Background(), "synthetic-code", state, ""); err != nil {
		t.Fatal(err)
	}
	credentials, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	initialExpiry := credentials.RefreshTokenExpiresAt
	if !initialExpiry.Equal(now.AddDate(0, 6, 0)) {
		t.Fatalf("refresh expiry=%s", initialExpiry)
	}
	if err := service.CompleteAuthorization(context.Background(), "synthetic-code", state, ""); err == nil {
		t.Fatal("OAuth state was reusable")
	}

	now = credentials.AccessTokenExpiresAt.Add(time.Second)
	if _, err := service.accessToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	credentials, err = service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	if credentials.RefreshToken != "synthetic-refresh" || !credentials.RefreshTokenExpiresAt.Equal(initialExpiry) {
		t.Fatalf("refresh response changed token or six-month deadline: %#v", credentials)
	}
	if credentials.AccessToken != "synthetic-access-2" || refreshRequests != 1 {
		t.Fatalf("refresh was not applied: %#v requests=%d", credentials, refreshRequests)
	}
}

func TestDisconnectSerializesWithRefreshAndAuthorizationWrites(t *testing.T) {
	for _, mode := range []string{"refresh", "authorization"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			service := NewSpotifyService(serviceTestDB(t), "sqlite", strings.Repeat("k", 32), nil, nil, nil,
				roundTripFunc(func(r *http.Request) (*http.Response, error) {
					close(started)
					<-release
					form, _ := url.ParseQuery(readBody(t, r))
					if mode == "refresh" {
						if form.Get("grant_type") != "refresh_token" {
							t.Fatalf("unexpected grant type: %q", form.Get("grant_type"))
						}
						return response(http.StatusOK, `{"access_token":"synthetic-refreshed","expires_in":3600}`), nil
					}
					if form.Get("grant_type") != "authorization_code" {
						t.Fatalf("unexpected grant type: %q", form.Get("grant_type"))
					}
					return response(http.StatusOK, `{"access_token":"synthetic-authorized","refresh_token":"synthetic-new-refresh","expires_in":3600}`), nil
				}))
			if err := service.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
				t.Fatal(err)
			}
			credentials, err := service.store.Get()
			if err != nil {
				t.Fatal(err)
			}
			credentials.RefreshToken = "synthetic-refresh"
			credentials.RefreshTokenExpiresAt = time.Now().AddDate(0, 6, 0)
			if mode == "refresh" {
				credentials.AccessToken = "synthetic-expired"
				credentials.AccessTokenExpiresAt = time.Now().Add(-time.Second)
			}
			if err := service.store.Save(credentials); err != nil {
				t.Fatal(err)
			}

			operationDone := make(chan error, 1)
			if mode == "refresh" {
				go func() {
					_, err := service.accessToken(context.Background())
					operationDone <- err
				}()
			} else {
				authorizeURL, err := service.BeginAuthorization()
				if err != nil {
					t.Fatal(err)
				}
				parsed, err := url.Parse(authorizeURL)
				if err != nil {
					t.Fatal(err)
				}
				go func() {
					operationDone <- service.CompleteAuthorization(
						context.Background(), "synthetic-code", parsed.Query().Get("state"), "",
					)
				}()
			}
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("credential operation did not start")
			}

			disconnectDone := make(chan error, 1)
			go func() { disconnectDone <- service.Disconnect() }()
			select {
			case err := <-disconnectDone:
				t.Fatalf("disconnect returned before in-flight %s completed: %v", mode, err)
			case <-time.After(20 * time.Millisecond):
			}

			close(release)
			if err := <-operationDone; err != nil {
				t.Fatalf("%s operation failed: %v", mode, err)
			}
			if err := <-disconnectDone; err != nil {
				t.Fatalf("disconnect failed: %v", err)
			}
			if _, err := service.store.Get(); !errors.Is(err, errCredentialsNotFound) {
				t.Fatalf("%s recreated credentials after disconnect: err=%v", mode, err)
			}
		})
	}
}

func TestConfigureCannotBeOverwrittenByInFlightRefresh(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	service := NewSpotifyService(serviceTestDB(t), "sqlite", strings.Repeat("k", 32), nil, nil, nil,
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			close(started)
			<-release
			return response(http.StatusOK, `{"access_token":"synthetic-refreshed","expires_in":3600}`), nil
		}))
	if err := service.Configure("old-client", "old-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	credentials, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	credentials.AccessToken = "synthetic-expired"
	credentials.RefreshToken = "synthetic-refresh"
	credentials.AccessTokenExpiresAt = time.Now().Add(-time.Second)
	credentials.RefreshTokenExpiresAt = time.Now().AddDate(0, 6, 0)
	if err := service.store.Save(credentials); err != nil {
		t.Fatal(err)
	}

	refreshDone := make(chan error, 1)
	go func() {
		_, err := service.accessToken(context.Background())
		refreshDone <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}

	configureDone := make(chan error, 1)
	go func() {
		configureDone <- service.Configure("new-client", "new-secret", "https://example.test/music/import")
	}()
	select {
	case err := <-configureDone:
		t.Fatalf("configuration completed during refresh: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-refreshDone; err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if err := <-configureDone; err != nil {
		t.Fatalf("configure failed: %v", err)
	}
	saved, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	if saved.ClientID != "new-client" || saved.ClientSecret != "new-secret" ||
		saved.AccessToken != "" || saved.RefreshToken != "" {
		t.Fatalf("refresh overwrote the new configuration: %#v", saved)
	}
}

func TestStalePlaylistUnauthorizedResponseCannotRestoreDisconnectedCredentials(t *testing.T) {
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	service := NewSpotifyService(serviceTestDB(t), "sqlite", strings.Repeat("k", 32), nil, nil, nil,
		roundTripFunc(func(*http.Request) (*http.Response, error) {
			close(requestStarted)
			<-releaseRequest
			return response(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
		}))
	if err := service.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	credentials, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	credentials.AccessToken = "synthetic-access"
	credentials.RefreshToken = "synthetic-refresh"
	credentials.AccessTokenExpiresAt = time.Now().Add(time.Hour)
	credentials.RefreshTokenExpiresAt = time.Now().AddDate(0, 6, 0)
	if err := service.store.Save(credentials); err != nil {
		t.Fatal(err)
	}

	listDone := make(chan error, 1)
	go func() {
		_, err := service.ListPlaylists(context.Background())
		listDone <- err
	}()
	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("playlist request did not start")
	}
	if err := service.Disconnect(); err != nil {
		t.Fatal(err)
	}
	close(releaseRequest)
	if err := <-listDone; !errors.Is(err, ErrReauthorizationRequired) {
		t.Fatalf("unexpected playlist response error: %v", err)
	}
	if _, err := service.store.Get(); !errors.Is(err, errCredentialsNotFound) {
		t.Fatalf("stale unauthorized response recreated credentials: err=%v", err)
	}
}

func TestSpotifyRedirectURIRequirements(t *testing.T) {
	valid := []string{
		"https://example.test/music/import",
		"http://127.0.0.1:8080/music/import",
		"http://[::1]:8080/music/import",
	}
	for _, uri := range valid {
		if err := validateSpotifyRedirectURI(uri); err != nil {
			t.Errorf("rejected valid URI %q: %v", uri, err)
		}
	}
	invalid := []string{
		"http://localhost:8080/music/import",
		"http://192.168.1.3/music/import",
		"ftp://example.test/callback",
		"https://user:pass@example.test/callback",
		"https://example.test/callback?token=synthetic-token",
		"https://example.test/callback#fragment",
	}
	for _, uri := range invalid {
		if err := validateSpotifyRedirectURI(uri); err == nil {
			t.Errorf("accepted invalid URI %q", uri)
		}
	}
}

func TestSpotifyInvalidGrantRequiresReauthorizationWithoutEchoingProviderBody(t *testing.T) {
	db := serviceTestDB(t)
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	service := NewSpotifyService(db, "sqlite", strings.Repeat("k", 32), nil, nil, nil,
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return response(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"synthetic-provider-detail"}`), nil
		}))
	service.now = func() time.Time { return now }
	if err := service.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	credentials, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	credentials.AccessToken = "synthetic-expired-access"
	credentials.RefreshToken = "synthetic-refresh"
	credentials.AccessTokenExpiresAt = now.Add(-time.Second)
	credentials.RefreshTokenExpiresAt = now.AddDate(0, 6, 0)
	if err := service.store.Save(credentials); err != nil {
		t.Fatal(err)
	}
	_, err = service.accessToken(context.Background())
	if !errors.Is(err, ErrReauthorizationRequired) || strings.Contains(err.Error(), "synthetic-provider-detail") {
		t.Fatalf("unsafe invalid_grant error: %v", err)
	}
	saved, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.NeedsReauthorization || saved.AccessToken != "" || saved.RefreshToken != "synthetic-refresh" {
		t.Fatalf("invalid_grant did not safely invalidate access: %#v", saved)
	}
}

func TestPlaylistImportAPINeverReturnsCredentials(t *testing.T) {
	db := serviceTestDB(t)
	service := NewSpotifyService(db, "sqlite", strings.Repeat("k", 32), nil, nil, nil, nil)
	router := Router(service)
	req := httptest.NewRequest(http.MethodPut, "/spotify/config", strings.NewReader(
		`{"clientId":"synthetic-client","clientSecret":"synthetic-secret","redirectUri":"https://example.test/music/import"}`,
	))
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	status, err := service.Status(context.Background())
	if err != nil || !status.Configured || status.Connected {
		t.Fatalf("status=%#v err=%v", status, err)
	}
	body := res.Body.String()
	for _, secret := range []string{"synthetic-secret", "synthetic-client", "access_token", "refresh_token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaked credential marker %q: %s", secret, body)
		}
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("credential-related response is cacheable")
	}
}

func TestCredentialKeyRotationCanBeRecoveredWithDisconnect(t *testing.T) {
	db := serviceTestDB(t)
	first := NewSpotifyService(db, "sqlite", strings.Repeat("a", 32), nil, nil, nil, nil)
	if err := first.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	rotated := NewSpotifyService(db, "sqlite", strings.Repeat("b", 32), nil, nil, nil, nil)
	status, err := rotated.Status(context.Background())
	if err != nil || !status.Configured || status.Connected || status.EncryptionAvailable ||
		!status.NeedsReauthorization {
		t.Fatalf("unexpected rotated-key status: %#v err=%v", status, err)
	}
	if strings.Contains(status.Message, "synthetic-secret") {
		t.Fatal("status disclosed a stored client secret")
	}
	if err := rotated.Disconnect(); err != nil {
		t.Fatal(err)
	}
	status, err = rotated.Status(context.Background())
	if err != nil || status.Configured {
		t.Fatalf("disconnect did not clear undecryptable credentials: %#v err=%v", status, err)
	}
}

func TestMusicBrainzResolverMapsSyntheticISRCReleaseGroup(t *testing.T) {
	resolver := MusicBrainzResolver{Source: fakeISRCSource{response: &musicbrainz.ISRCResponse{
		Recordings: []musicbrainz.ISRCRecording{{
			ID: "synthetic-recording", Title: "Synthetic Song",
			Artists:  []musicbrainz.ArtistCreditResponse{{Artist: musicbrainz.ArtistResponse{Name: "Synthetic Artist"}}},
			Releases: []musicbrainz.ISRCRelease{{ID: "synthetic-release", Title: "Synthetic Album", ReleaseGroup: &musicbrainz.ReleaseGroupResponse{ID: "synthetic-release-group"}}},
		}},
	}}}
	candidates, err := resolver.Resolve(context.Background(), "USABC1234567")
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidates=%#v err=%v", candidates, err)
	}
	got := candidates[0]
	if got.ReleaseGroupID != "synthetic-release-group" || got.Title != "Synthetic Song" ||
		got.Album != "Synthetic Album" || got.Artists[0] != "Synthetic Artist" {
		t.Fatalf("candidate mapping: %#v", got)
	}
}

func TestMusicBrainzResolverRejectsIncompleteLinkedReleaseData(t *testing.T) {
	resolver := MusicBrainzResolver{Source: fakeISRCSource{response: &musicbrainz.ISRCResponse{
		Recordings: []musicbrainz.ISRCRecording{{
			ID: "synthetic-recording", Title: "Synthetic Song",
			Artists: []musicbrainz.ArtistCreditResponse{{Artist: musicbrainz.ArtistResponse{Name: "Synthetic Artist"}}},
			Releases: []musicbrainz.ISRCRelease{
				{ID: "complete-release", Title: "Synthetic Album", ReleaseGroup: &musicbrainz.ReleaseGroupResponse{ID: "complete-group"}},
				{ID: "incomplete-release", Title: "Synthetic Album"},
			},
		}},
	}}}
	if candidates, err := resolver.Resolve(context.Background(), "USABC1234567"); err == nil || candidates != nil {
		t.Fatalf("incomplete linked release data was accepted: candidates=%#v err=%v", candidates, err)
	}
}

type fakeISRCSource struct {
	response *musicbrainz.ISRCResponse
}

func (f fakeISRCSource) GetISRCRecordings(context.Context, string) (*musicbrainz.ISRCResponse, error) {
	return f.response, nil
}

func readBody(t *testing.T, r *http.Request) string {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
