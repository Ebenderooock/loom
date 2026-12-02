package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/ebenderooock/loom/internal/storage"
)

type warningSettingsStatus struct {
	KeySet     bool `json:"key_set"`
	KeyFromEnv bool `json:"key_from_env"`
}

func (s *Server) contentWarningsAdmin(next http.Handler) http.Handler {
	if s.authSvc == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			titleActionError(w, http.StatusServiceUnavailable, "Administrator authentication is not configured.")
		})
	}
	return s.authSvc.RequireRole("admin")(next)
}

func (s *Server) storedWarningKey(ctx context.Context) (string, error) {
	var key string
	err := s.db.DB().QueryRowContext(ctx, "SELECT api_key FROM content_warning_settings WHERE id = 1").Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key, err
}

func (s *Server) effectiveWarningKey(ctx context.Context, envKey string) (string, error) {
	key, err := s.storedWarningKey(ctx)
	if err != nil {
		return "", err
	}
	if key == "" {
		return envKey, nil
	}
	return key, nil
}

func warningStatus(key, envKey string) warningSettingsStatus {
	return warningSettingsStatus{KeySet: key != "", KeyFromEnv: key == "" && envKey != ""}
}

func (s *Server) getContentWarningSettings(envKey string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		key, err := s.storedWarningKey(r.Context())
		if err != nil {
			s.logger.ErrorContext(r.Context(), "content warning settings lookup failed", "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not load content warning settings.")
			return
		}
		writeJSON(w, http.StatusOK, warningStatus(key, envKey))
	}
}

func (s *Server) updateContentWarningSettings(envKey string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var input struct {
			APIKey      string `json:"api_key"`
			ClearAPIKey bool   `json:"clear_api_key"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			titleActionError(w, http.StatusBadRequest, "Invalid content warning settings.")
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			titleActionError(w, http.StatusBadRequest, "Invalid content warning settings.")
			return
		}
		key := strings.TrimSpace(input.APIKey)
		if (input.ClearAPIKey && key != "") || (!input.ClearAPIKey && key == "") || len(key) > 256 {
			titleActionError(w, http.StatusBadRequest, "Provide an API key or explicitly clear the saved key.")
			return
		}
		for _, c := range key {
			if c <= ' ' || c > '~' {
				titleActionError(w, http.StatusBadRequest, "The API key must contain printable characters without spaces.")
				return
			}
		}
		query := `INSERT INTO content_warning_settings (id, api_key) VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET api_key = excluded.api_key`
		if s.db.Engine() == storage.EnginePostgres {
			query = `INSERT INTO content_warning_settings (id, api_key) VALUES (1, $1)
				ON CONFLICT(id) DO UPDATE SET api_key = excluded.api_key`
		}
		if _, err := s.db.DB().ExecContext(r.Context(), query, key); err != nil {
			s.logger.ErrorContext(r.Context(), "content warning settings save failed", "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not save content warning settings.")
			return
		}
		writeJSON(w, http.StatusOK, warningStatus(key, envKey))
	}
}
