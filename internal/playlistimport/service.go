package playlistimport

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ebenderooock/loom/internal/libraries"
	"github.com/ebenderooock/loom/internal/metadata/musicbrainz"
	"github.com/ebenderooock/loom/internal/music"
)

var (
	// ErrEncryptionUnavailable indicates that credential encryption is not configured.
	ErrEncryptionUnavailable = errors.New("Spotify credential encryption is unavailable; configure a random auth.session_secret of at least 32 bytes")
	// ErrReauthorizationRequired indicates that Spotify must be connected again.
	ErrReauthorizationRequired = errors.New("Spotify authorization expired; reconnect and authorize again")
)

const (
	spotifyAuthorizeURL = "https://accounts.spotify.com/authorize"
	spotifyTokenURL     = "https://accounts.spotify.com/api/token" // #nosec G101 -- public OAuth endpoint, not a credential
	spotifyScopes       = "playlist-read-private playlist-read-collaborative"
)

// SpotifyStatus deliberately contains no credentials, token values, or
// provider response data.
type SpotifyStatus struct {
	Configured            bool   `json:"configured"`
	Connected             bool   `json:"connected"`
	NeedsReauthorization  bool   `json:"needsReauthorization"`
	EncryptionAvailable   bool   `json:"encryptionAvailable"`
	RefreshTokenExpiresAt string `json:"refreshTokenExpiresAt,omitempty"`
	Message               string `json:"message,omitempty"`
}

// ISRCSource is the narrow MusicBrainz capability needed by the shared import
// process. Provider-specific API details stay behind this adapter boundary.
type ISRCSource interface {
	GetISRCRecordings(context.Context, string) (*musicbrainz.ISRCResponse, error)
}

// SpotifyService owns encrypted Spotify credentials, OAuth state and the
// provider-independent import orchestration.
type SpotifyService struct {
	db        *sql.DB
	store     *EncryptedStore
	source    ISRCSource
	music     music.Service
	libraries interface {
		List(context.Context) ([]libraries.Library, error)
	}
	httpClient *http.Client
	now        func() time.Time

	credentialsMu sync.Mutex
	stateMu       sync.Mutex
	states        map[string]time.Time
	importJobs    *importJobQueue
}

// NewSpotifyService constructs the Spotify connection and import service.
func NewSpotifyService(db *sql.DB, engine, masterSecret string, source ISRCSource, musicSvc music.Service, librarySvc interface {
	List(context.Context) ([]libraries.Library, error)
}, transport http.RoundTripper) *SpotifyService {
	store, _ := NewEncryptedStore(db, engine, masterSecret)
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if transport != nil {
		client.Transport = transport
	}
	return &SpotifyService{
		db: db, store: store, source: source, music: musicSvc,
		libraries: librarySvc, httpClient: client, now: time.Now,
		states: make(map[string]time.Time), importJobs: newImportJobQueue(),
	}
}

// Status returns the connection state without exposing credentials.
func (s *SpotifyService) Status(ctx context.Context) (SpotifyStatus, error) {
	status := SpotifyStatus{EncryptionAvailable: s.store != nil}
	if s.store == nil {
		if s.db != nil {
			var one int
			err := s.db.QueryRowContext(ctx, `SELECT 1 FROM playlist_import_credentials WHERE provider = 'spotify'`).Scan(&one)
			if err == nil {
				status.Configured = true
				status.NeedsReauthorization = true
				status.Message = "Stored Spotify credentials cannot be read with the current encryption key. Disconnect and configure a new key before reconnecting."
				return status, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return status, errors.New("could not read Spotify connection status")
			}
		}
		status.Message = ErrEncryptionUnavailable.Error()
		return status, nil
	}
	credentials, err := s.store.Get()
	if errors.Is(err, errCredentialsNotFound) {
		return status, nil
	}
	if err != nil {
		status.EncryptionAvailable = false
		status.Configured = true
		status.NeedsReauthorization = true
		status.Message = "Stored Spotify credentials cannot be read with the current encryption key. Disconnect and configure a new key before reconnecting."
		return status, nil //nolint:nilerr // Report unreadable credentials through the status, not an API error.
	}
	status.Configured = true
	refreshExpired := credentials.RefreshToken != "" &&
		(credentials.RefreshTokenExpiresAt.IsZero() || !s.now().Before(credentials.RefreshTokenExpiresAt))
	status.NeedsReauthorization = credentials.NeedsReauthorization || refreshExpired
	status.Connected = credentials.RefreshToken != "" && !status.NeedsReauthorization
	if !credentials.RefreshTokenExpiresAt.IsZero() {
		status.RefreshTokenExpiresAt = credentials.RefreshTokenExpiresAt.UTC().Format(time.RFC3339)
	}
	if status.NeedsReauthorization {
		status.Message = "Spotify authorization expired. Reconnect and authorize again."
	} else if !status.Connected {
		status.Message = "Spotify is not connected."
	}
	return status, nil
}

// Configure saves the Spotify application credentials and redirect URI.
func (s *SpotifyService) Configure(clientID, clientSecret, redirectURI string) error {
	if s.store == nil {
		return ErrEncryptionUnavailable
	}
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	redirectURI = strings.TrimSpace(redirectURI)
	if clientID == "" || clientSecret == "" {
		return errors.New("Spotify client ID and client secret are required")
	}
	if len(clientID) > 256 || len(clientSecret) > 1024 {
		return errors.New("Spotify client credentials are invalid")
	}
	if err := validateSpotifyRedirectURI(redirectURI); err != nil {
		return err
	}
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	credentials := spotifyCredentials{ClientID: clientID, ClientSecret: clientSecret, RedirectURI: redirectURI}
	if previous, err := s.store.Get(); err == nil &&
		previous.ClientID == clientID && previous.ClientSecret == clientSecret && previous.RedirectURI == redirectURI {
		credentials = previous
	} else if err != nil && !errors.Is(err, errCredentialsNotFound) {
		return err
	}
	return s.store.Save(credentials)
}

func validateSpotifyRedirectURI(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" ||
		parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
		return errors.New("Spotify redirect URI must be an absolute HTTPS URL (or HTTP on literal 127.0.0.1 or ::1)")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		if parsed.Hostname() == "" {
			return errors.New("Spotify redirect URI must be an absolute HTTPS URL")
		}
	case "http":
		ip := net.ParseIP(parsed.Hostname())
		if ip == nil || (!ip.Equal(net.ParseIP("127.0.0.1")) && !ip.Equal(net.ParseIP("::1"))) {
			return errors.New("Spotify requires HTTPS redirect URIs; HTTP is allowed only for literal 127.0.0.1 or ::1, not localhost")
		}
	default:
		return errors.New("Spotify redirect URI must use HTTPS (or the permitted loopback HTTP address)")
	}
	return nil
}

// BeginAuthorization creates an OAuth authorization URL with a one-time state.
func (s *SpotifyService) BeginAuthorization() (string, error) {
	if s.store == nil {
		return "", ErrEncryptionUnavailable
	}
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	credentials, err := s.store.Get()
	if err != nil {
		if errors.Is(err, errCredentialsNotFound) {
			return "", errors.New("configure Spotify app credentials before connecting")
		}
		return "", err
	}
	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		return "", errors.New("could not create Spotify authorization state")
	}
	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	s.stateMu.Lock()
	now := s.now()
	for key, expires := range s.states {
		if now.After(expires) {
			delete(s.states, key)
		}
	}
	if len(s.states) >= 64 {
		var oldest string
		var earliest time.Time
		for key, expires := range s.states {
			if oldest == "" || expires.Before(earliest) {
				oldest, earliest = key, expires
			}
		}
		delete(s.states, oldest)
	}
	s.states[state] = now.Add(10 * time.Minute)
	s.stateMu.Unlock()

	params := url.Values{
		"response_type": {"code"},
		"client_id":     {credentials.ClientID},
		"redirect_uri":  {credentials.RedirectURI},
		"scope":         {spotifyScopes},
		"state":         {state},
	}
	return spotifyAuthorizeURL + "?" + params.Encode(), nil
}

func (s *SpotifyService) consumeState(state string) bool {
	if state == "" {
		return false
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	expires, ok := s.states[state]
	delete(s.states, state)
	return ok && s.now().Before(expires)
}

// CompleteAuthorization validates the OAuth callback and stores the tokens.
func (s *SpotifyService) CompleteAuthorization(ctx context.Context, code, state, providerError string) error {
	if s.store == nil {
		return ErrEncryptionUnavailable
	}
	// Keep the read/exchange/save sequence serialized with refresh, configure,
	// and disconnect. Disconnect either runs after this save and deletes it, or
	// runs first and causes this callback to observe the missing credentials.
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	if !s.consumeState(state) {
		return errors.New("Spotify authorization state is invalid or expired; start the connection again")
	}
	if providerError != "" {
		return errors.New("Spotify authorization was not completed; start the connection again")
	}
	if code == "" || len(code) > 4096 {
		return errors.New("Spotify authorization code is missing or invalid")
	}
	credentials, err := s.store.Get()
	if err != nil {
		return errors.New("Spotify app credentials are not configured")
	}
	token, err := s.exchangeToken(ctx, credentials, url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {credentials.RedirectURI},
	})
	if err != nil {
		return err
	}
	if token.AccessToken == "" || token.RefreshToken == "" || !validAccessTokenResponse(token) {
		return errors.New("Spotify did not return a usable authorization; reconnect and try again")
	}
	now := s.now().UTC()
	credentials.AccessToken = token.AccessToken
	credentials.RefreshToken = token.RefreshToken
	credentials.AccessTokenExpiresAt = now.Add(time.Duration(token.ExpiresIn) * time.Second)
	credentials.RefreshTokenExpiresAt = now.AddDate(0, 6, 0)
	credentials.NeedsReauthorization = false
	return s.store.Save(credentials)
}

type spotifyTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
}

func (s *SpotifyService) exchangeToken(ctx context.Context, credentials spotifyCredentials, form url.Values) (spotifyTokenResponse, error) {
	var result spotifyTokenResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spotifyTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return result, errors.New("could not create Spotify authorization request")
	}
	req.SetBasicAuth(credentials.ClientID, credentials.ClientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return result, errors.New("Spotify authorization request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		var failure spotifyTokenResponse
		_ = json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&failure)
		if failure.Error == "invalid_grant" {
			return result, ErrReauthorizationRequired
		}
		return result, fmt.Errorf("Spotify authorization failed (HTTP %d)", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&result); err != nil {
		return spotifyTokenResponse{}, errors.New("Spotify returned an invalid authorization response")
	}
	return result, nil
}

func (s *SpotifyService) refresh(ctx context.Context, credentials *spotifyCredentials) error {
	// Called with credentialsMu held by accessToken.
	now := s.now().UTC()
	if credentials.NeedsReauthorization || credentials.RefreshToken == "" ||
		credentials.RefreshTokenExpiresAt.IsZero() || !now.Before(credentials.RefreshTokenExpiresAt) {
		credentials.NeedsReauthorization = true
		credentials.AccessToken = ""
		_ = s.store.Save(*credentials)
		return ErrReauthorizationRequired
	}
	token, err := s.exchangeToken(ctx, *credentials, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {credentials.RefreshToken},
	})
	if errors.Is(err, ErrReauthorizationRequired) {
		credentials.AccessToken = ""
		credentials.NeedsReauthorization = true
		_ = s.store.Save(*credentials)
		return ErrReauthorizationRequired
	}
	if err != nil {
		return err
	}
	if !validAccessTokenResponse(token) {
		return errors.New("Spotify returned an invalid refresh response")
	}
	credentials.AccessToken = token.AccessToken
	credentials.AccessTokenExpiresAt = now.Add(time.Duration(token.ExpiresIn) * time.Second)
	// Spotify may omit refresh_token. Keep both the previous token and its
	// original six-month expiration; a refresh alone does not extend lifetime.
	if token.RefreshToken != "" {
		credentials.RefreshToken = token.RefreshToken
	}
	return s.store.Save(*credentials)
}

func validAccessTokenResponse(token spotifyTokenResponse) bool {
	const maxAccessTokenLifetime = int64((31 * 24 * time.Hour) / time.Second)
	return token.AccessToken != "" && len(token.AccessToken) <= 16<<10 &&
		len(token.RefreshToken) <= 16<<10 &&
		token.ExpiresIn > 0 && token.ExpiresIn <= maxAccessTokenLifetime
}

func (s *SpotifyService) accessToken(ctx context.Context) (spotifyCredentials, error) {
	if s.store == nil {
		return spotifyCredentials{}, ErrEncryptionUnavailable
	}
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	credentials, err := s.store.Get()
	if err != nil {
		return spotifyCredentials{}, errors.New("configure and connect Spotify before importing playlists")
	}
	if credentials.NeedsReauthorization {
		return spotifyCredentials{}, ErrReauthorizationRequired
	}
	if credentials.AccessToken == "" || !s.now().Add(30*time.Second).Before(credentials.AccessTokenExpiresAt) {
		if err := s.refresh(ctx, &credentials); err != nil {
			return spotifyCredentials{}, err
		}
	}
	return credentials, nil
}

// markNeedsReauthorization only updates the credential version whose access
// token produced the provider's invalid_grant response. A concurrent
// disconnect, reconfiguration, or successful refresh makes the response stale.
func (s *SpotifyService) markNeedsReauthorization(credentials spotifyCredentials) {
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	current, err := s.store.Get()
	if err != nil || current.ClientID != credentials.ClientID ||
		current.ClientSecret != credentials.ClientSecret ||
		current.AccessToken != credentials.AccessToken {
		return
	}
	current.NeedsReauthorization = true
	current.AccessToken = ""
	_ = s.store.Save(current)
}

// ListPlaylists returns playlists accessible to the connected Spotify account.
func (s *SpotifyService) ListPlaylists(ctx context.Context) ([]Playlist, error) {
	credentials, err := s.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	spotify := Spotify{AccessToken: credentials.AccessToken, Transport: s.httpClient.Transport}
	playlists, err := spotify.ListPlaylists(ctx)
	if errors.Is(err, ErrReauthorizationRequired) {
		s.markNeedsReauthorization(credentials)
	}
	return playlists, err
}

// Import imports a Spotify playlist into the selected destination.
func (s *SpotifyService) Import(ctx context.Context, playlistID string, destination Destination) ([]Result, error) {
	return s.importWithProgress(ctx, playlistID, destination, nil)
}

func (s *SpotifyService) importWithProgress(ctx context.Context, playlistID string, destination Destination, onProgress func(Progress)) ([]Result, error) {
	if s.source == nil || s.music == nil || s.libraries == nil {
		return nil, errors.New("playlist import is not configured")
	}
	credentials, err := s.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	library := musicAlbumLibrary{music: s.music, libraries: s.libraries}
	results, err := ImportWithProgress(ctx, Spotify{AccessToken: credentials.AccessToken, Transport: s.httpClient.Transport},
		MusicBrainzResolver{Source: s.source}, library, playlistID, destination, onProgress)
	if errors.Is(err, ErrReauthorizationRequired) {
		s.markNeedsReauthorization(credentials)
	}
	return results, err
}

// Disconnect cancels imports and removes the stored Spotify credentials.
func (s *SpotifyService) Disconnect() error {
	s.cancelActiveImportJobs()
	s.credentialsMu.Lock()
	defer s.credentialsMu.Unlock()
	s.stateMu.Lock()
	s.states = make(map[string]time.Time)
	s.stateMu.Unlock()
	if s.store != nil {
		return s.store.Delete()
	}
	if s.db == nil {
		return ErrEncryptionUnavailable
	}
	if _, err := s.db.Exec(`DELETE FROM playlist_import_credentials WHERE provider = 'spotify'`); err != nil {
		return errors.New("could not disconnect playlist provider")
	}
	return nil
}

// MusicBrainzResolver maps the exact ISRC lookup into generic candidates.
type MusicBrainzResolver struct {
	Source ISRCSource
}

// Resolve finds import candidates for an ISRC using MusicBrainz.
func (r MusicBrainzResolver) Resolve(ctx context.Context, isrc string) ([]Candidate, error) {
	if r.Source == nil {
		return nil, errors.New("MusicBrainz recording lookup is unavailable")
	}
	response, err := r.Source.GetISRCRecordings(ctx, isrc)
	if err != nil {
		return nil, err
	}
	if response == nil {
		return nil, nil
	}
	var candidates []Candidate
	for _, recording := range response.Recordings {
		if recording.ID == "" || recording.Title == "" || len(recording.Artists) == 0 {
			return nil, errors.New("MusicBrainz returned incomplete recording data")
		}
		artists := make([]string, 0, len(recording.Artists))
		for _, credit := range recording.Artists {
			name := credit.Artist.Name
			if name == "" {
				name = credit.Name
			}
			if name == "" {
				return nil, errors.New("MusicBrainz returned incomplete artist credits")
			}
			artists = append(artists, name)
		}
		for _, release := range recording.Releases {
			if release.ID == "" || release.Title == "" ||
				release.ReleaseGroup == nil || release.ReleaseGroup.ID == "" {
				return nil, errors.New("MusicBrainz returned incomplete linked release data")
			}
			candidates = append(candidates, Candidate{
				RecordingID: recording.ID, ReleaseGroupID: release.ReleaseGroup.ID,
				Title: recording.Title, Artists: artists, Album: release.Title, ISRC: isrc,
			})
		}
	}
	return candidates, nil
}

type musicAlbumLibrary struct {
	music     music.Service
	libraries interface {
		List(context.Context) ([]libraries.Library, error)
	}
}

func (l musicAlbumLibrary) Validate(ctx context.Context, destination Destination) error {
	if destination.LibraryID == "" || destination.QualityProfileID == "" {
		return errors.New("a music library and quality profile are required")
	}
	libraryList, err := l.libraries.List(ctx)
	if err != nil {
		return errors.New("could not validate the selected music library")
	}
	foundLibrary := false
	for _, library := range libraryList {
		if library.ID == destination.LibraryID && library.MediaType == "music" {
			foundLibrary = true
			break
		}
	}
	if !foundLibrary {
		return errors.New("selected Loom library is not a music library")
	}
	profiles, err := l.music.ListAudioQualityProfiles(ctx)
	if err != nil {
		return errors.New("could not validate the selected music quality profile")
	}
	foundProfile := false
	for _, profile := range profiles {
		if profile != nil && profile.ID == destination.QualityProfileID {
			foundProfile = true
			break
		}
	}
	if !foundProfile {
		return errors.New("selected music quality profile was not found")
	}
	if destination.MetadataProfileID != "" {
		metadataProfiles, err := l.music.ListMetadataProfiles(ctx)
		if err != nil {
			return errors.New("could not validate the selected music metadata profile")
		}
		found := false
		for _, profile := range metadataProfiles {
			if profile != nil && profile.ID == destination.MetadataProfileID {
				found = true
				break
			}
		}
		if !found {
			return errors.New("selected music metadata profile was not found")
		}
	}
	return nil
}

type albumByMBID interface {
	GetAlbumByMBID(context.Context, string) (*music.Album, error)
}

func (l musicAlbumLibrary) AddAndMonitor(ctx context.Context, destination Destination, releaseGroupID string) (string, bool, error) {
	var alreadyAdded bool
	if lookup, ok := l.music.(albumByMBID); ok {
		existing, err := lookup.GetAlbumByMBID(ctx, releaseGroupID)
		if err != nil {
			return "", false, errors.New("could not check existing music library items")
		}
		if existing != nil {
			if existing.LibraryID != "" && existing.LibraryID != destination.LibraryID {
				return "", false, errors.New("album already belongs to a different Loom library")
			}
			alreadyAdded = true
		}
	}
	monitored := true
	album, err := l.music.AddAlbum(ctx, music.AddAlbumRequest{
		MBID: releaseGroupID, LibraryID: destination.LibraryID,
		QualityProfileID: destination.QualityProfileID, MetadataProfileID: destination.MetadataProfileID,
		Monitored: &monitored,
	})
	if err != nil || album == nil {
		return "", alreadyAdded, errors.New("could not add the matched album")
	}
	if !album.Monitored {
		album, err = l.music.SetAlbumMonitored(ctx, album.ID, true)
		if err != nil || album == nil {
			return "", alreadyAdded, errors.New("could not monitor the matched album")
		}
	}
	return album.ID, alreadyAdded, nil
}
