package playlistimport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ebenderooock/loom/internal/metadata/musicbrainz"
)

const (
	publicISRC              = "GBAYE0601498"
	publicRecordingID       = "b2181aae-5cba-496c-bb0c-b4cc0109ebf8"
	publicRecordingTitle    = "Yellow Submarine"
	publicRecordingArtist   = "The Beatles"
	publicRevolverReleaseID = "c7f648e2-9c6d-32df-b5ee-ccab3e696a51"
	publicRevolverGroupID   = "72d15666-99a7-321e-b1f3-a3f8c09dff9f"
)

// This raw JSON uses the live MusicBrainz JSON field names and public
// GBAYE0601498 recording/artist IDs. In particular, JSON uses "recordings"
// (not XML's "recording-list").
const publicISRCFixture = `{
  "isrc": "GBAYE0601498",
  "recordings": [{
    "first-release-date": "1966-08-05",
    "title": "Yellow Submarine",
    "artist-credit": [{
      "joinphrase": "",
      "name": "The Beatles",
      "artist": {
        "id": "b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d",
        "name": "The Beatles"
      }
    }],
    "id": "b2181aae-5cba-496c-bb0c-b4cc0109ebf8",
    "length": 160000
  }]
}`

func TestPublicISRCResolutionBrowsesEveryReleaseBeforeSelecting(t *testing.T) {
	var offsets []int
	server := publicMusicBrainzFixtureServer(t, "complete", &offsets)
	defer server.Close()

	client := musicbrainz.NewClient(&musicbrainz.Config{
		BaseURL: server.URL + "/ws/2", Timeout: 2 * time.Second,
	})
	resolver := MusicBrainzResolver{Source: musicbrainz.NewProvider(client)}
	entry := Entry{
		Title: publicRecordingTitle, Artists: []string{publicRecordingArtist},
		Album: "Revolver", ISRC: publicISRC,
	}
	library := &testLibrary{}
	results, err := Import(context.Background(), testProvider{entries: []Entry{entry}}, resolver,
		library, "fixture-playlist", Destination{})
	if err != nil {
		t.Fatal(err)
	}
	if len(offsets) != 2 || offsets[0] != 0 || offsets[1] != 100 {
		t.Fatalf("release browse did not fetch both pages: offsets=%v", offsets)
	}
	if len(results) != 1 || results[0].Status != "added" ||
		len(library.groups) != 1 || library.groups[0] != publicRevolverGroupID {
		t.Fatalf("unexpected resolution: results=%#v added=%v", results, library.groups)
	}
}

func TestIncompleteOrAmbiguousPaginatedReleasesNeverSelectAGroup(t *testing.T) {
	tests := []struct {
		name        string
		mode        string
		wantStatus  string
		wantOffsets int
	}{
		{name: "missing second page", mode: "incomplete", wantStatus: "error", wantOffsets: 2},
		{name: "changed total", mode: "changed-total", wantStatus: "error", wantOffsets: 2},
		{name: "missing pagination metadata", mode: "missing-count", wantStatus: "error", wantOffsets: 1},
		{name: "missing release group", mode: "missing-group", wantStatus: "error", wantOffsets: 1},
		{name: "second exact album group", mode: "ambiguous", wantStatus: "ambiguous", wantOffsets: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var offsets []int
			server := publicMusicBrainzFixtureServer(t, tt.mode, &offsets)
			defer server.Close()
			client := musicbrainz.NewClient(&musicbrainz.Config{
				BaseURL: server.URL + "/ws/2", Timeout: 2 * time.Second,
			})
			resolver := MusicBrainzResolver{Source: musicbrainz.NewProvider(client)}
			entry := Entry{
				Title: publicRecordingTitle, Artists: []string{publicRecordingArtist},
				Album: "Revolver", ISRC: publicISRC,
			}
			library := &testLibrary{}
			results, err := Import(context.Background(), testProvider{entries: []Entry{entry}}, resolver,
				library, "fixture-playlist", Destination{})
			if err != nil {
				t.Fatal(err)
			}
			if len(offsets) != tt.wantOffsets {
				t.Fatalf("browse offsets=%v, want %d requests", offsets, tt.wantOffsets)
			}
			if len(results) != 1 || results[0].Status != tt.wantStatus || len(library.groups) != 0 {
				t.Fatalf("unsafe result: results=%#v added=%v", results, library.groups)
			}
		})
	}
}

func publicMusicBrainzFixtureServer(t *testing.T, mode string, offsets *[]int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws/2/isrc/" + publicISRC:
			if r.URL.Query().Get("fmt") != "json" ||
				r.URL.Query().Get("inc") != "artist-credits" {
				t.Errorf("unexpected ISRC lookup query: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(publicISRCFixture))
		case "/ws/2/release":
			query := r.URL.Query()
			if query.Get("fmt") != "json" ||
				query.Get("inc") != "artist-credits release-groups" ||
				query.Get("limit") != "100" ||
				query.Get("recording") != publicRecordingID {
				t.Errorf("unexpected release browse query: %s", r.URL.RawQuery)
			}
			offset, err := strconv.Atoi(query.Get("offset"))
			if err != nil {
				t.Errorf("invalid release offset %q", query.Get("offset"))
				http.Error(w, "bad offset", http.StatusBadRequest)
				return
			}
			*offsets = append(*offsets, offset)
			switch mode {
			case "incomplete":
				if offset == 100 {
					_, _ = w.Write([]byte(`{"release-count":180,"release-offset":100,"releases":[]}`))
					return
				}
			case "changed-total":
				if offset == 100 {
					_, _ = w.Write([]byte(`{"release-count":181,"release-offset":100,"releases":[]}`))
					return
				}
			case "missing-count":
				_, _ = w.Write([]byte(`{"release-offset":0,"releases":[]}`))
				return
			case "missing-group":
				_, _ = w.Write([]byte(`{"release-count":1,"release-offset":0,"releases":[{"id":"c7f648e2-9c6d-32df-b5ee-ccab3e696a51","title":"Revolver","artist-credit":[{"name":"The Beatles","artist":{"id":"b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d","name":"The Beatles"}}]}]}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(publicReleaseBrowseFixture(offset, mode)))
		default:
			http.NotFound(w, r)
		}
	}))
}

func publicReleaseBrowseFixture(offset int, mode string) string {
	const total = 180
	end := offset + 100
	if end > total {
		end = total
	}
	var body strings.Builder
	fmt.Fprintf(&body, `{"release-count":%d,"release-offset":%d,"releases":[`, total, offset)
	for i := offset; i < end; i++ {
		if i > offset {
			body.WriteByte(',')
		}
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		title := fmt.Sprintf("Other album %03d", i)
		groupID := fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1)
		groupTitle := title
		switch i {
		case 0:
			id, title, groupID, groupTitle = publicRevolverReleaseID, "Revolver", publicRevolverGroupID, "Revolver"
		case 1:
			id, title, groupID, groupTitle = "b4b04cbf-118a-3944-9545-38a0a88ff1a2", "Revolver", publicRevolverGroupID, "Revolver"
		}
		if mode == "ambiguous" && i == 100 {
			title, groupTitle = "Revolver", "Revolver"
		}
		fmt.Fprintf(&body,
			`{"id":%q,"title":%q,"artist-credit":[{"name":"The Beatles","artist":{"id":"b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d","name":"The Beatles"}}],"release-group":{"id":%q,"title":%q,"primary-type":"Album"}}`,
			id, title, groupID, groupTitle)
	}
	body.WriteString(`]}`)
	return body.String()
}
