package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ebenderooock/loom/internal/appconfig"
	"github.com/ebenderooock/loom/internal/auth"
)

func TestContentWarningSettingsAuthorizationAndPersistence(t *testing.T) {
	t.Setenv("LOOM_DOESTHEDOGDIE_API_KEY", "environment-key")
	s := newTestServer(t)
	store, err := auth.StoreFromDB(s.db)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("settings-test-session-secret-32b")
	s.authSvc, err = auth.NewService(auth.ServiceOptions{
		Store: store, Logger: s.logger, AppConfig: &appconfig.Config{},
		AppConfigPath: filepath.Join(t.TempDir(), "config.json"), SessionSecret: secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.authSvc.Close)
	cookies := map[string]string{}
	for _, role := range []string{"admin", "user"} {
		user, err := store.CreateUser(context.Background(), auth.CreateUserParams{
			Username: role, PasswordHash: "unused-test-hash", Role: role,
		})
		if err != nil {
			t.Fatal(err)
		}
		cookies[role], err = auth.SignSession(secret, auth.SessionPayload{
			UID: user.ID, IAT: time.Now().Unix(), EXP: time.Now().Add(time.Hour).Unix(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	router := s.newMux()
	request := func(method, role, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/content-warning-settings", strings.NewReader(body))
		if role != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookies[role]})
		}
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if w := request(method, "", `{}`); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d", method, w.Code)
		}
		if w := request(method, "user", `{}`); w.Code != http.StatusForbidden {
			t.Fatalf("user %s: %d", method, w.Code)
		}
	}
	for _, tc := range []struct {
		method, body, expected string
		status                 int
	}{
		{"GET", "", `"key_from_env":true`, 200},
		{"PUT", `{"api_key":"saved-key","clear_api_key":false}`, `"key_set":true`, 200},
		{"GET", "", `"key_set":true`, 200},
		{"PUT", `{"api_key":"bad key"}`, "printable", 400},
		{"PUT", `{"api_key":"another","clear_api_key":true}`, "Provide an API key", 400},
		{"PUT", `{"clear_api_key":true}`, `"key_from_env":true`, 200},
	} {
		w := request(tc.method, "admin", tc.body)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.expected) ||
			strings.Contains(w.Body.String(), "saved-key") || strings.Contains(w.Body.String(), "environment-key") {
			t.Fatalf("%s %s: %d %s", tc.method, tc.body, w.Code, w.Body.String())
		}
	}
	key, err := s.effectiveWarningKey(context.Background(), "environment-key")
	if err != nil || key != "environment-key" {
		t.Fatalf("expected fallback key after clearing: %v", err)
	}
}

func TestContentWarningSettingsFailClosedWithoutAuth(t *testing.T) {
	s := newTestServer(t)
	router := s.newMux()
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		result := httptest.NewRecorder()
		router.ServeHTTP(result, httptest.NewRequest(method, "/api/v1/content-warning-settings", strings.NewReader(`{"api_key":"new-key"}`)))
		if result.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without auth = %d", method, result.Code)
		}
	}
}

func TestContentWarningSettingsApplyWithoutRestart(t *testing.T) {
	s, _, _ := titleActionFixture(t, "movie")
	if _, err := s.db.DB().Exec("UPDATE movies SET tmdb_id = '42' WHERE id = 'title'"); err != nil {
		t.Fatal(err)
	}
	var sentKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sentKey = r.Header.Get("X-API-KEY")
		if r.URL.Path == "/items" {
			_, _ = w.Write([]byte(`[{"id":7,"itemTypeName":"Movie","tmdbId":42}]`))
		} else {
			_, _ = w.Write([]byte(`{"id":7,"name":"Title","topicItemStats":[]}`))
		}
	}))
	defer upstream.Close()
	client := newWarningClient("env-key")
	client.baseURL = upstream.URL
	save := httptest.NewRecorder()
	s.updateContentWarningSettings(client.key)(save, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"api_key":"saved-key"}`)))
	if save.Code != http.StatusOK {
		t.Fatalf("save failed: %s", save.Body.String())
	}
	router := chi.NewRouter()
	router.Get("/content-warnings/{mediaType}/{id}", s.contentWarnings(client))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/content-warnings/movie/title", nil))
	if response.Code != http.StatusOK || sentKey != "saved-key" {
		t.Fatalf("saved key not used by provider: %d %s", response.Code, response.Body.String())
	}
}
