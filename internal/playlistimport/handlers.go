package playlistimport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Router exposes a user-initiated, one-shot import API. The caller must mount
// it behind authentication and an administrator authorization middleware.
func Router(service *SpotifyService) chi.Router {
	r := chi.NewRouter()
	r.Get("/status", func(w http.ResponseWriter, r *http.Request) {
		status, err := service.Status(r.Context())
		if err != nil {
			writeSafeError(w, http.StatusInternalServerError, "Could not read Spotify connection status.")
			return
		}
		writeSafeJSON(w, http.StatusOK, status)
	})
	r.Put("/spotify/config", configureSpotify(service))
	r.Post("/spotify/authorize", authorizeSpotify(service))
	r.Post("/spotify/callback", spotifyCallback(service))
	r.Get("/spotify/playlists", listSpotifyPlaylists(service))
	r.Post("/import", startSpotifyPlaylistImport(service))
	r.Get("/imports/{id}", getSpotifyPlaylistImport(service))
	r.Delete("/imports/{id}", cancelSpotifyPlaylistImport(service))
	r.Delete("/spotify", disconnectSpotify(service))
	return r
}

type configureRequest struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	RedirectURI  string `json:"redirectUri"`
}

func configureSpotify(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req configureRequest
		if !decodePlaylistJSON(w, r, &req) {
			return
		}
		if err := service.Configure(req.ClientID, req.ClientSecret, req.RedirectURI); err != nil {
			writeServiceError(w, err)
			return
		}
		status, err := service.Status(r.Context())
		if err != nil {
			writeSafeError(w, http.StatusInternalServerError, "Could not read Spotify connection status.")
			return
		}
		writeSafeJSON(w, http.StatusOK, status)
	}
}

func authorizeSpotify(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		authorizeURL, err := service.BeginAuthorization()
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeSafeJSON(w, http.StatusOK, map[string]string{"authorizeUrl": authorizeURL})
	}
}

type callbackRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func spotifyCallback(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req callbackRequest
		if !decodePlaylistJSON(w, r, &req) {
			return
		}
		if err := service.CompleteAuthorization(r.Context(), req.Code, req.State, req.Error); err != nil {
			writeServiceError(w, err)
			return
		}
		status, err := service.Status(r.Context())
		if err != nil {
			writeSafeError(w, http.StatusInternalServerError, "Could not read Spotify connection status.")
			return
		}
		writeSafeJSON(w, http.StatusOK, status)
	}
}

func listSpotifyPlaylists(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		playlists, err := service.ListPlaylists(r.Context())
		if err != nil {
			writeServiceError(w, err)
			return
		}
		if playlists == nil {
			playlists = []Playlist{}
		}
		writeSafeJSON(w, http.StatusOK, playlists)
	}
}

type importRequest struct {
	PlaylistID  string      `json:"playlistId"`
	Destination Destination `json:"destination"`
}

func startSpotifyPlaylistImport(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req importRequest
		if !decodePlaylistJSON(w, r, &req) {
			return
		}
		job, err := service.StartImport(r.Context(), req.PlaylistID, req.Destination)
		if err != nil {
			if errors.Is(err, ErrImportJobsBusy) {
				writeSafeError(w, http.StatusTooManyRequests, err.Error())
				return
			}
			if errors.Is(err, ErrImportJobsStopped) {
				writeSafeError(w, http.StatusServiceUnavailable, err.Error())
				return
			}
			writeServiceError(w, err)
			return
		}
		w.Header().Set("Location", "/api/v1/music/playlist-import/imports/"+job.ID)
		writeSafeJSON(w, http.StatusAccepted, map[string]any{"data": job})
	}
}

func getSpotifyPlaylistImport(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		offset, limit, ok := parseImportJobPage(w, r)
		if !ok {
			return
		}
		job := service.GetImportJob(chi.URLParam(r, "id"), offset, limit)
		if job == nil {
			writeSafeError(w, http.StatusNotFound, "Playlist import was not found or has expired.")
			return
		}
		writeSafeJSON(w, http.StatusOK, map[string]any{"data": job})
	}
}

func cancelSpotifyPlaylistImport(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		job := service.CancelImportJob(chi.URLParam(r, "id"))
		if job == nil {
			writeSafeError(w, http.StatusNotFound, "Playlist import was not found or has expired.")
			return
		}
		writeSafeJSON(w, http.StatusOK, map[string]any{"data": job})
	}
}

func parseImportJobPage(w http.ResponseWriter, r *http.Request) (offset, limit int, ok bool) {
	offset, limit = 0, maxImportJobPage
	for name, target := range map[string]*int{"offset": &offset, "limit": &limit} {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || (name == "limit" && value == 0) {
			writeSafeError(w, http.StatusBadRequest, "Invalid result page.")
			return 0, 0, false
		}
		*target = value
	}
	if limit > maxImportJobPage {
		limit = maxImportJobPage
	}
	return offset, limit, true
}

func disconnectSpotify(service *SpotifyService) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if err := service.Disconnect(); err != nil {
			writeServiceError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func decodePlaylistJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeSafeError(w, http.StatusBadRequest, "Invalid request body.")
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeSafeError(w, http.StatusBadRequest, "Invalid request body.")
		return false
	}
	return true
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrEncryptionUnavailable):
		writeSafeError(w, http.StatusServiceUnavailable, ErrEncryptionUnavailable.Error())
	case errors.Is(err, ErrReauthorizationRequired):
		writeSafeError(w, http.StatusConflict, ErrReauthorizationRequired.Error())
	case errors.Is(err, ErrImportJobsBusy):
		writeSafeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, ErrImportJobsStopped):
		writeSafeError(w, http.StatusServiceUnavailable, err.Error())
	case strings.HasPrefix(err.Error(), "Spotify denied access"):
		writeSafeError(w, http.StatusUnprocessableEntity, err.Error())
	case strings.HasPrefix(err.Error(), "invalid Spotify playlist ID"):
		writeSafeError(w, http.StatusBadRequest, err.Error())
	case strings.HasPrefix(err.Error(), "Spotify playlist exceeds"):
		writeSafeError(w, http.StatusUnprocessableEntity, err.Error())
	case strings.HasPrefix(err.Error(), "Spotify client") ||
		strings.HasPrefix(err.Error(), "Spotify redirect URI") ||
		strings.HasPrefix(err.Error(), "Spotify requires HTTPS") ||
		strings.HasPrefix(err.Error(), "Spotify authorization was not completed") ||
		strings.HasPrefix(err.Error(), "Spotify authorization code") ||
		strings.HasPrefix(err.Error(), "Spotify authorization state") ||
		strings.HasPrefix(err.Error(), "configure Spotify"):
		writeSafeError(w, http.StatusBadRequest, err.Error())
	case strings.HasPrefix(err.Error(), "a music library") ||
		strings.HasPrefix(err.Error(), "selected Loom library") ||
		strings.HasPrefix(err.Error(), "selected music") ||
		strings.HasPrefix(err.Error(), "album already belongs"):
		writeSafeError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		// Avoid echoing transport errors, database details, token endpoint
		// bodies, or any third-party response that might contain credentials.
		writeSafeError(w, http.StatusBadGateway, "Spotify playlist operation failed. Check the connection and try again.")
	}
}

func writeSafeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeSafeError(w http.ResponseWriter, status int, message string) {
	writeSafeJSON(w, status, map[string]any{"error": map[string]string{
		"code": http.StatusText(status), "message": message,
	}})
}
