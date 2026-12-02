package playlistimport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestSpotifyPaginationAndItemVersions(t *testing.T) {
	var calls int
	spotify := Spotify{AccessToken: "synthetic-token", Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.spotify.com" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		if calls == 1 {
			return response(200, `{"items":[{"item":{"type":"track","name":"First","artists":[{"name":"Artist"}],"album":{"name":"Album"},"external_ids":{"isrc":"USABC1234567"}}},{"item":null}],"next":"https://attacker.invalid/steal"}`), nil
		}
		if r.URL.Query().Get("offset") != "2" {
			t.Fatalf("offset: %s", r.URL.RawQuery)
		}
		return response(200, `{"items":[{"track":{"type":"track","name":"Old","artists":[],"album":{}}},{"is_local":true},{"item":{"type":"episode","name":"Episode"}}],"next":null}`), nil
	})}
	entries, err := spotify.ReadPlaylist(context.Background(), "0123456789ABCDEFGHIJKL")
	if err != nil || len(entries) != 5 || calls != 2 {
		t.Fatalf("entries=%v calls=%d err=%v", entries, calls, err)
	}
	if entries[0].ISRC != "USABC1234567" || entries[1].Reason == "" || entries[2].Title != "Old" || entries[3].Reason == "" || entries[4].Reason == "" {
		t.Fatalf("entries: %#v", entries)
	}
}

func TestSpotifyLegacyAndAccessDenied(t *testing.T) {
	var calls int
	spotify := Spotify{AccessToken: "synthetic", Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if strings.HasSuffix(r.URL.Path, "/items") {
			return response(404, `{}`), nil
		}
		return response(403, `{"error":"private"}`), nil
	})}
	_, err := spotify.ReadPlaylist(context.Background(), "0123456789ABCDEFGHIJKL")
	if err == nil || !strings.Contains(err.Error(), "development-mode") || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestSpotifyRejectsURLAndRedirect(t *testing.T) {
	spotify := Spotify{AccessToken: "synthetic", Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res := response(302, "")
		res.Header.Set("Location", "https://attacker.invalid/")
		return res, nil
	})}
	if _, err := spotify.ReadPlaylist(context.Background(), "https://attacker.invalid/"); err == nil {
		t.Fatal("accepted a URL")
	}

	if _, err := spotify.ReadPlaylist(context.Background(), "0123456789ABCDEFGHIJKL"); err == nil {
		t.Fatal("followed a redirect")
	}
}

func TestSpotifyListPlaylistsUsesLocalPagination(t *testing.T) {
	var calls int
	spotify := Spotify{AccessToken: "synthetic-token", Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.spotify.com" || r.URL.Path != "/v1/me/playlists" ||
			r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatalf("unexpected request %s", r.URL)
		}

		if calls == 1 {
			return response(http.StatusOK, `{"items":[{"id":"0123456789ABCDEFGHIJKL","name":"Synthetic list","owner":{"display_name":"Fixture owner"},"tracks":{"total":3}}],"next":"https://attacker.invalid/steal"}`), nil
		}
		if r.URL.Query().Get("offset") != "1" {
			t.Fatalf("unexpected pagination offset: %s", r.URL.RawQuery)
		}
		return response(http.StatusOK, `{"items":[{"id":"ABCDEFGHIJKL0123456789","name":"Second list","tracks":{"total":0}}],"next":null}`), nil
	})}
	playlists, err := spotify.ListPlaylists(context.Background())
	if err != nil || len(playlists) != 2 || calls != 2 {
		t.Fatalf("playlists=%#v calls=%d err=%v", playlists, calls, err)
	}
	if playlists[0].Name != "Synthetic list" || playlists[0].Owner != "Fixture owner" || playlists[0].TrackCount != 3 {
		t.Fatalf("unexpected playlist mapping: %#v", playlists[0])
	}
}

func TestSpotifyPlaylistReadRejectsItemsBeyondBoundedImportLimit(t *testing.T) {
	calls := 0
	spotify := Spotify{AccessToken: "synthetic-token", Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("limit") != "50" || r.URL.Query().Get("offset") != fmt.Sprint((calls-1)*50) {
			t.Fatalf("unexpected bounded page request: %s", r.URL.RawQuery)
		}
		var body strings.Builder
		body.WriteString(`{"items":[`)
		for i := 0; i < 50; i++ {
			if i > 0 {
				body.WriteByte(',')
			}
			body.WriteString(`{"item":{"type":"episode","name":"Synthetic episode"}}`)
		}
		body.WriteString(`],"next":"https://api.spotify.com/v1/next"}`)
		return response(http.StatusOK, body.String()), nil
	})}
	entries, err := spotify.ReadPlaylist(context.Background(), "0123456789ABCDEFGHIJKL")
	if err == nil || entries != nil || calls != maxPlaylistImportItems/50 {
		t.Fatalf("oversized playlist was accepted: entries=%d calls=%d err=%v", len(entries), calls, err)
	}
}
