package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Spotify reads Spotify playlist items using an already-authorized access
// token. Authorization and token lifecycle must be handled by the caller.
// The client never follows redirects or the provider's pagination URLs.
type Spotify struct {
	AccessToken string
	Transport   http.RoundTripper
}

const spotifyAPI = "https://api.spotify.com/v1"

// maxPlaylistImportItems bounds provider reads and retained result size.
const maxPlaylistImportItems = 500

// Playlist is the safe subset of Spotify's playlist metadata shown to the
// user. It never includes API URLs or authorization data.
type Playlist struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Owner      string `json:"owner,omitempty"`
	TrackCount int    `json:"trackCount"`
}

func validSpotifyID(id string) bool {
	if len(id) != 22 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

type spotifyTrack struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	IsLocal    bool   `json:"is_local"`
	IsPlayable *bool  `json:"is_playable"`
	Artists    []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name string `json:"name"`
	} `json:"album"`
	ExternalIDs struct {
		ISRC string `json:"isrc"`
	} `json:"external_ids"`
}

type spotifyItem struct {
	IsLocal bool          `json:"is_local"`
	Item    *spotifyTrack `json:"item"`
	Track   *spotifyTrack `json:"track"`
}

type spotifyPage struct {
	Items []spotifyItem `json:"items"`
	Next  *string       `json:"next"`
}

type spotifyPlaylistPage struct {
	Items []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Owner struct {
			DisplayName string `json:"display_name"`
		} `json:"owner"`
		Tracks struct {
			Total int `json:"total"`
		} `json:"tracks"`
	} `json:"items"`
	Next *string `json:"next"`
}

// ListPlaylists lists the authorized user's available playlists. The API
// pagination URL is never followed; subsequent pages are constructed locally.
func (s Spotify) ListPlaylists(ctx context.Context) ([]Playlist, error) {
	if strings.TrimSpace(s.AccessToken) == "" {
		return nil, errors.New("Spotify authorization is required")
	}
	client := &http.Client{
		Transport:     s.Transport,
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var playlists []Playlist
	for offset := 0; offset < 1000; {
		var page spotifyPlaylistPage
		status, err := s.getJSON(ctx, client, "/me/playlists", offset, &page)
		if err != nil {
			return nil, spotifyReadError(status, err)
		}
		if page.Items == nil {
			return nil, errors.New("Spotify playlist response has no items")
		}
		for _, item := range page.Items {
			if validSpotifyID(item.ID) {
				playlists = append(playlists, Playlist{
					ID: item.ID, Name: item.Name, Owner: item.Owner.DisplayName,
					TrackCount: item.Tracks.Total,
				})
			}
		}
		if page.Next == nil || *page.Next == "" {
			return playlists, nil
		}
		if len(page.Items) == 0 {
			return nil, errors.New("Spotify returned an invalid empty playlist page with a continuation")
		}
		offset += len(page.Items)
	}
	return nil, errors.New("Spotify returned more than 1000 playlists")
}

// ReadPlaylist accepts a Spotify playlist ID, not a URL. Pagination is
// generated locally to prevent tokens from being sent to arbitrary URLs.
func (s Spotify) ReadPlaylist(ctx context.Context, id string) ([]Entry, error) {
	if !validSpotifyID(id) {
		return nil, errors.New("invalid Spotify playlist ID")
	}
	if strings.TrimSpace(s.AccessToken) == "" {
		return nil, errors.New("Spotify authorization is required")
	}
	client := &http.Client{
		Transport:     s.Transport,
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	entries := make([]Entry, 0)
	path := "/playlists/" + id + "/items"
	for offset := 0; offset < maxPlaylistImportItems; {
		var page spotifyPage
		status, err := s.getJSON(ctx, client, path, offset, &page)
		// Older Spotify API applications use the tracks endpoint instead.
		if offset == 0 && status == http.StatusNotFound && path == "/playlists/"+id+"/items" {
			path = "/playlists/" + id + "/tracks"
			status, err = s.getJSON(ctx, client, path, offset, &page)
		}
		if err != nil {
			return nil, spotifyReadError(status, err)
		}
		if page.Items == nil {
			return nil, errors.New("Spotify playlist response has no items")
		}
		if len(entries)+len(page.Items) > maxPlaylistImportItems {
			return nil, errors.New("Spotify playlist exceeds the 500 item import limit")
		}
		for _, item := range page.Items {
			entries = append(entries, normalizeSpotifyItem(item))
		}
		if page.Next == nil || *page.Next == "" {
			return entries, nil
		}
		if len(page.Items) == 0 {
			return nil, errors.New("Spotify returned an invalid empty page with a continuation")
		}
		offset += len(page.Items)
	}
	return nil, errors.New("Spotify playlist exceeds the 500 item import limit")
}

func (s Spotify) getJSON(ctx context.Context, client *http.Client, path string, offset int, result any) (int, error) {
	q := url.Values{"limit": {"50"}, "offset": {strconv.Itoa(offset)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spotifyAPI+path+"?"+q.Encode(), nil)
	if err != nil {
		return 0, errors.New("could not create Spotify request")
	}
	req.Header.Set("Authorization", "Bearer "+s.AccessToken)
	resp, err := client.Do(req)
	if err != nil {
		// Do not return transport errors, which may contain the request URL.
		return 0, errors.New("Spotify request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("Spotify request failed (HTTP %d)", resp.StatusCode)
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 4<<20))
	if err := dec.Decode(result); err != nil {
		return resp.StatusCode, errors.New("invalid Spotify response")
	}
	return resp.StatusCode, nil
}

func spotifyReadError(status int, err error) error {
	if status == http.StatusUnauthorized {
		return ErrReauthorizationRequired
	}
	if status == http.StatusForbidden || status == http.StatusNotFound {
		return errors.New("Spotify denied access or the playlist was not found. Confirm the playlist read permissions and, for development-mode apps, that the authorized user owns or collaborates on the playlist")
	}
	return err
}

func normalizeSpotifyItem(item spotifyItem) Entry {
	track := item.Item
	if track == nil {
		track = item.Track
	}
	if item.IsLocal || track != nil && track.IsLocal {
		return Entry{Reason: "Local files are not supported."}
	}
	if track == nil {
		return Entry{Reason: "Unavailable playlist item."}
	}
	if track.Type != "" && track.Type != "track" {
		return Entry{Title: track.Name, Reason: "Non-track playlist item."}
	}
	if track.IsPlayable != nil && !*track.IsPlayable {
		return Entry{Title: track.Name, Reason: "Unavailable track."}
	}
	entry := Entry{Title: track.Name, Album: track.Album.Name, ISRC: track.ExternalIDs.ISRC}
	for _, artist := range track.Artists {
		entry.Artists = append(entry.Artists, artist.Name)
	}
	return entry
}
