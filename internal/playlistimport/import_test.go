package playlistimport

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type testProvider struct {
	entries []Entry
	err     error
}

func (p testProvider) ReadPlaylist(context.Context, string) ([]Entry, error) {
	return p.entries, p.err
}

type testResolver struct {
	candidates []Candidate
	err        error
}

func (r testResolver) Resolve(context.Context, string) ([]Candidate, error) {
	return r.candidates, r.err
}

type testLibrary struct {
	groups []string
	err    error
}

func (l *testLibrary) Validate(context.Context, Destination) error { return l.err }
func (l *testLibrary) AddAndMonitor(_ context.Context, _ Destination, group string) (string, bool, error) {
	l.groups = append(l.groups, group)
	return "album-id", false, l.err
}

func TestImportReportsAndDeduplicates(t *testing.T) {
	entry := Entry{Title: "Example", Artists: []string{"Artist"}, Album: "Album", ISRC: "USABC1234567"}
	match := Candidate{Title: "example", Artists: []string{"Artist"}, Album: "Album", ISRC: entry.ISRC, RecordingID: "recording", ReleaseGroupID: "group"}
	library := &testLibrary{}
	results, err := Import(context.Background(), testProvider{entries: []Entry{entry, entry, {Reason: "Local file"}, {Title: "No ISRC"}}}, testResolver{candidates: []Candidate{match, match}}, library, "id", Destination{})
	if err != nil {
		t.Fatal(err)
	}
	statuses := make([]string, 0, len(results))
	for _, result := range results {
		statuses = append(statuses, result.Status)
	}
	if !reflect.DeepEqual(statuses, []string{"added", "already_added", "skipped", "unmatched"}) {
		t.Fatalf("statuses: %v", statuses)
	}
	if !reflect.DeepEqual(library.groups, []string{"group"}) {
		t.Fatalf("groups: %v", library.groups)
	}
}

func TestImportRequiresUnambiguousExactIdentity(t *testing.T) {
	entry := Entry{Title: "Example", Artists: []string{"Artist"}, Album: "Album", ISRC: "USABC1234567"}
	match := Candidate{Title: entry.Title, Artists: entry.Artists, Album: entry.Album, ISRC: entry.ISRC, RecordingID: "one", ReleaseGroupID: "group"}
	other := match
	other.RecordingID = "two"
	library := &testLibrary{}
	results, err := Import(context.Background(), testProvider{entries: []Entry{entry}}, testResolver{candidates: []Candidate{match, other}}, library, "id", Destination{})
	if err != nil || len(results) != 1 || results[0].Status != "ambiguous" || len(library.groups) != 0 {
		t.Fatalf("results=%v groups=%v err=%v", results, library.groups, err)
	}
	other.Album = "Other"
	if got := matchingCandidates(entry, []Candidate{other}); len(got) != 0 {
		t.Fatalf("matched a different album: %v", got)
	}
	other = match
	other.Artists = []string{"Another Artist"}
	if got := matchingCandidates(entry, []Candidate{other}); len(got) != 0 {
		t.Fatalf("matched a different artist: %v", got)
	}
}

func TestImportFailsBeforeAddingOnSourceError(t *testing.T) {
	library := &testLibrary{}
	_, err := Import(context.Background(), testProvider{err: errors.New("unavailable")}, testResolver{}, library, "id", Destination{})
	if err == nil || len(library.groups) != 0 {
		t.Fatalf("err=%v groups=%v", err, library.groups)
	}
}
