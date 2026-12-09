// Package playlistimport contains provider-independent playlist import logic.
// It does not persist provider data or maintain a synchronized playlist.
package playlistimport

import (
	"context"
	"errors"
	"strings"
	"unicode"
)

// Entry is a normalized provider playlist item. Unsupported items have a
// reason instead of track metadata, so they can be reported to the user.
type Entry struct {
	Title   string   `json:"title,omitempty"`
	Artists []string `json:"artists,omitempty"`
	Album   string   `json:"album,omitempty"`
	ISRC    string   `json:"isrc,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// Provider reads one playlist; implementations must not mutate the source.
type Provider interface {
	ReadPlaylist(context.Context, string) ([]Entry, error)
}

// Candidate describes a recording and the release group containing it.
type Candidate struct {
	RecordingID    string
	ReleaseGroupID string
	Title          string
	Artists        []string
	Album          string
	ISRC           string
}

// Resolver finds candidates for an ISRC. Callers must also verify identity
// because an ISRC can be associated with multiple recordings or releases.
type Resolver interface {
	Resolve(context.Context, string) ([]Candidate, error)
}

// Library is responsible for validating the destination, adding a release
// group without duplication and monitoring it without unmonitoring anything.
type Library interface {
	Validate(context.Context, Destination) error
	AddAndMonitor(context.Context, Destination, string) (string, bool, error)
}

// Destination identifies the library and profiles used for an import.
type Destination struct {
	LibraryID         string `json:"libraryId"`
	QualityProfileID  string `json:"qualityProfileId"`
	MetadataProfileID string `json:"metadataProfileId,omitempty"`
}

// Result describes the outcome of importing one playlist entry.
type Result struct {
	Entry   Entry  `json:"entry"`
	Status  string `json:"status"`
	AlbumID string `json:"albumId,omitempty"`
	Message string `json:"message,omitempty"`
}

// Progress is emitted after the source has been read and after each item has
// been resolved. It contains only the item result, never provider credentials.
type Progress struct {
	Phase     string
	Total     int
	Processed int
	Result    *Result
}

// Import reads the complete source before changing the library. Individual
// resolution and add failures are reported, not silently discarded.
func Import(ctx context.Context, provider Provider, resolver Resolver, library Library, playlistID string, destination Destination) ([]Result, error) {
	return ImportWithProgress(ctx, provider, resolver, library, playlistID, destination, nil)
}

// ImportWithProgress performs a one-shot import and emits bounded, per-item
// progress updates when onProgress is non-nil.
func ImportWithProgress(ctx context.Context, provider Provider, resolver Resolver, library Library, playlistID string, destination Destination, onProgress func(Progress)) ([]Result, error) {
	if provider == nil || resolver == nil || library == nil {
		return nil, errors.New("playlist import is not configured")
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "validating"})
	}
	if err := library.Validate(ctx, destination); err != nil {
		return nil, err
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "reading_playlist"})
	}
	entries, err := provider.ReadPlaylist(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "processing", Total: len(entries)})
	}
	results := make([]Result, 0, len(entries))
	added := make(map[string]string)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		result := Result{Entry: entry}
		switch {
		case entry.Reason != "":
			result.Status, result.Message = "skipped", entry.Reason
		case !validISRC(entry.ISRC) || entry.Title == "" || entry.Album == "" || len(entry.Artists) == 0:
			result.Status, result.Message = "unmatched", "Missing ISRC or track identity."
		default:
			candidates, err := resolver.Resolve(ctx, strings.ToUpper(entry.ISRC))
			if err != nil {
				result.Status, result.Message = "error", "Could not resolve this track."
			} else {
				matches := matchingCandidates(entry, candidates)
				switch len(matches) {
				case 0:
					result.Status, result.Message = "unmatched", "No exact recording and album match."
				case 1:
					group := matches[0].ReleaseGroupID
					if id, ok := added[group]; ok {
						result.Status, result.AlbumID = "already_added", id
					} else {
						id, alreadyAdded, err := library.AddAndMonitor(ctx, destination, group)
						if err != nil {
							result.Status, result.Message = "error", "Could not add or monitor this album."
						} else {
							added[group] = id
							result.AlbumID = id
							if alreadyAdded {
								result.Status = "already_added"
							} else {
								result.Status = "added"
							}
						}
					}
				default:
					result.Status, result.Message = "ambiguous", "Multiple exact recording or album matches."
				}
			}
		}
		results = append(results, result)
		if onProgress != nil {
			completed := result
			onProgress(Progress{
				Phase: "processing", Total: len(entries),
				Processed: len(results), Result: &completed,
			})
		}
	}
	return results, nil
}

func validISRC(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i, r := range strings.ToUpper(s) {
		if i < 2 && (r < 'A' || r > 'Z') {
			return false
		}
		if i >= 2 && i < 5 && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
		if i >= 5 && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func equalName(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.FieldsFunc(a, unicode.IsSpace), " "), strings.Join(strings.FieldsFunc(b, unicode.IsSpace), " "))
}

func matchingCandidates(entry Entry, candidates []Candidate) []Candidate {
	seen := make(map[string]bool)
	matches := make([]Candidate, 0)
	for _, candidate := range candidates {
		if candidate.RecordingID == "" || candidate.ReleaseGroupID == "" ||
			!strings.EqualFold(entry.ISRC, candidate.ISRC) ||
			!equalName(entry.Title, candidate.Title) || !equalName(entry.Album, candidate.Album) {
			continue
		}
		if len(entry.Artists) != len(candidate.Artists) {
			continue
		}
		sameArtists := true
		for i := range entry.Artists {
			if !equalName(entry.Artists[i], candidate.Artists[i]) {
				sameArtists = false
				break
			}
		}
		key := candidate.RecordingID + "\x00" + candidate.ReleaseGroupID
		if sameArtists && !seen[key] {
			matches = append(matches, candidate)
			seen[key] = true
		}
	}
	return matches
}
