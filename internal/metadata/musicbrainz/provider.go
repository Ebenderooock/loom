package musicbrainz

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/ebenderooock/loom/internal/metadata"
)

// coverArtArchiveBase is the free Cover Art Archive endpoint. Requesting
// /release-group/{mbid}/front redirects to the front cover image.
const coverArtArchiveBase = "https://coverartarchive.org"

// Provider implements metadata.MusicMetadataProvider backed by MusicBrainz
// (with cover art from the Cover Art Archive).
type Provider struct {
	mu sync.RWMutex
	// lookup serves entity lookups and browses; search serves free-text
	// artist search, which a database-only mirror cannot answer.
	lookup *Client
	search *Client
}

// NewProvider builds a MusicBrainz music metadata provider.
func NewProvider(client *Client) *Provider {
	if client == nil {
		client = NewClient(DefaultConfig())
	}
	return &Provider{lookup: client, search: client}
}

// Configure replaces the endpoints used for lookups and for artist search.
// A nil search config sends search to the lookup endpoint. In-flight requests
// finish on the previous clients.
func (p *Provider) Configure(lookup, search *Config) {
	lookupClient := NewClient(lookup)
	searchClient := lookupClient
	if search != nil {
		searchClient = NewClient(search)
	}
	p.mu.Lock()
	p.lookup, p.search = lookupClient, searchClient
	p.mu.Unlock()
}

func (p *Provider) lookupClient() *Client {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.lookup
}

func (p *Provider) searchClient() *Client {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.search
}

// connectionTestArtistMBID is the stable "Various Artists" entity.
const connectionTestArtistMBID = "89ad4ac3-39f7-470e-963a-56509c546377"

// TestEndpoint checks that cfg answers an artist lookup and, when
// checkSearch is set, an artist search.
func TestEndpoint(ctx context.Context, cfg *Config, checkSearch bool) (lookupErr, searchErr error) {
	client := NewClient(cfg)
	if _, err := client.GetArtist(ctx, connectionTestArtistMBID); err != nil {
		lookupErr = err
	}
	if checkSearch {
		if _, err := client.SearchArtist(ctx, "test", 0, 1); err != nil {
			searchErr = err
		}
	}
	return lookupErr, searchErr
}

// Name returns the provider identifier.
func (p *Provider) Name() string { return "musicbrainz" }

// GetISRCRecordings resolves a track-level ISRC without broad text search.
func (p *Provider) GetISRCRecordings(ctx context.Context, isrc string) (*ISRCResponse, error) {
	return p.lookupClient().GetISRCRecordings(ctx, isrc)
}

// SearchArtist implements metadata.MusicMetadataProvider.
func (p *Provider) SearchArtist(ctx context.Context, query string, limit int) ([]*metadata.ArtistMetadata, error) {
	if limit <= 0 {
		limit = 10
	}
	results, err := p.searchClient().SearchArtist(ctx, query, 0, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*metadata.ArtistMetadata, 0, len(results))
	for _, a := range results {
		if a == nil {
			continue
		}
		out = append(out, &metadata.ArtistMetadata{
			MBID:           a.MBID,
			Name:           a.Name,
			Disambiguation: a.Disambiguation,
			Country:        a.Area,
			SortName:       a.SortName,
			Type:           a.Type,
			Genres:         a.Genres,
		})
	}
	return out, nil
}

// SearchAlbum returns release-group search results with all credited artists.
func (p *Provider) SearchAlbum(ctx context.Context, query string, limit int) ([]*metadata.AlbumMetadata, error) {
	if limit <= 0 {
		limit = 10
	}
	groups, err := p.searchClient().SearchReleaseGroup(ctx, query, 0, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*metadata.AlbumMetadata, 0, len(groups))
	for _, group := range groups {
		if group != nil {
			out = append(out, mapReleaseGroup(group))
		}
	}
	return out, nil
}

// GetArtist implements metadata.MusicMetadataProvider.
func (p *Provider) GetArtist(ctx context.Context, mbid string) (*metadata.ArtistMetadata, error) {
	a, err := p.lookupClient().GetArtist(ctx, mbid)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, NewNotFoundError("artist not found")
	}
	return &metadata.ArtistMetadata{
		MBID:           a.MBID,
		Name:           a.Name,
		Disambiguation: a.Disambiguation,
		Country:        a.Area,
		SortName:       a.SortName,
		Type:           a.Type,
		Genres:         a.Genres,
		ImageURL:       a.ImageURL,
		BeginArea:      a.BeginArea,
		BeginDate:      a.BeginDate,
		EndDate:        a.EndDate,
		Ended:          a.Ended,
		Rating:         a.Rating,
		RatingVotes:    a.RatingVotes,
		Links:          a.Links,
	}, nil
}

// GetArtistAlbums returns studio albums, EPs and singles with an official edition.
// Multiple editions are collapsed to a single release-group entry.
func (p *Provider) GetArtistAlbums(ctx context.Context, artistMBID string) ([]*metadata.AlbumMetadata, error) {
	const pageSize = 100
	var albums []*metadata.AlbumMetadata
	seen := make(map[string]bool)
	offset := 0
	for {
		page, total, err := p.lookupClient().GetArtistOfficialReleases(ctx, artistMBID, offset, pageSize)
		if err != nil {
			return nil, err
		}
		for _, release := range page {
			rg := release.ReleaseGroup
			if !strings.EqualFold(release.Status, "Official") || rg == nil || rg.ID == "" || seen[rg.ID] {
				continue
			}
			switch strings.ToLower(rg.PrimaryType) {
			case "album", "ep", "single":
			default:
				continue
			}
			if len(rg.SecondaryTypes) != 0 {
				continue
			}
			seen[rg.ID] = true
			album := mapReleaseGroup(&ReleaseGroupFull{
				ID: rg.ID, Title: rg.Title, PrimaryType: rg.PrimaryType,
				SecondaryTypes: rg.SecondaryTypes, FirstReleaseDate: rg.FirstReleaseDate,
			})
			album.ArtistMBID = artistMBID
			albums = append(albums, album)
		}
		offset += len(page)
		if len(page) == 0 && offset < total {
			return nil, fmt.Errorf("incomplete official release catalogue: fetched %d of %d editions", offset, total)
		}
		if len(page) == 0 || offset >= total {
			break
		}
	}
	return albums, nil
}

// GetAlbum implements metadata.MusicMetadataProvider.
func (p *Provider) GetAlbum(ctx context.Context, releaseGroupMBID string) (*metadata.AlbumMetadata, []*metadata.AlbumReleaseMetadata, error) {
	rg, err := p.lookupClient().GetReleaseGroup(ctx, releaseGroupMBID)
	if err != nil {
		return nil, nil, err
	}
	album := mapReleaseGroup(rg)
	releases := make([]*metadata.AlbumReleaseMetadata, 0, len(rg.Releases))
	for i := range rg.Releases {
		releases = append(releases, mapReleaseSummary(&rg.Releases[i]))
	}
	return album, releases, nil
}

// GetAlbumRelease implements metadata.MusicMetadataProvider.
func (p *Provider) GetAlbumRelease(ctx context.Context, releaseMBID string) (*metadata.AlbumReleaseMetadata, error) {
	r, err := p.lookupClient().GetReleaseRaw(ctx, releaseMBID)
	if err != nil {
		return nil, err
	}
	return mapReleaseWithTracks(r), nil
}

// --- mapping helpers ---

func mapReleaseGroup(rg *ReleaseGroupFull) *metadata.AlbumMetadata {
	if rg == nil {
		return nil
	}
	artists := mapArtistCredits(rg.Artists)
	artistMBID, artistName := "", ""
	if len(artists) > 0 {
		artistMBID, artistName = artists[0].ArtistMBID, artists[0].Name
	}
	rating, votes := mapRating(rg.Rating)
	links, _ := mapURLRelations(rg.Relations)
	return &metadata.AlbumMetadata{
		Rating:         rating,
		RatingVotes:    votes,
		Links:          links,
		MBID:           rg.ID,
		Title:          rg.Title,
		ArtistMBID:     artistMBID,
		ArtistName:     artistName,
		Artists:        artists,
		Type:           rg.PrimaryType,
		SecondaryTypes: rg.SecondaryTypes,
		ReleaseDate:    rg.FirstReleaseDate,
		Genres:         mapGenres(rg.Genres),
		CoverArtURL:    fmt.Sprintf("%s/release-group/%s/front", coverArtArchiveBase, rg.ID),
	}
}

func mapArtistCredits(credits []ArtistCreditResponse) []metadata.AlbumArtistMetadata {
	artists := make([]metadata.AlbumArtistMetadata, 0, len(credits))
	for _, credit := range credits {
		name := credit.Name
		if name == "" {
			name = credit.Artist.Name
		}
		if credit.Artist.ID == "" && name == "" {
			continue
		}
		artists = append(artists, metadata.AlbumArtistMetadata{
			ArtistMBID: credit.Artist.ID,
			Name:       name,
			JoinPhrase: credit.JoinPhrase,
		})
	}
	return artists
}

func mapReleaseSummary(r *ReleaseResponse) *metadata.AlbumReleaseMetadata {
	if r == nil {
		return nil
	}
	return &metadata.AlbumReleaseMetadata{
		MBID:        r.ID,
		Title:       r.Title,
		Status:      r.Status,
		ReleaseDate: r.Date,
		Format:      firstFormat(r.Media),
		MediaCount:  len(r.Media),
		TrackCount:  countTracks(r.Media),
	}
}

func mapReleaseWithTracks(r *ReleaseResponse) *metadata.AlbumReleaseMetadata {
	if r == nil {
		return nil
	}
	out := mapReleaseSummary(r)
	for discIdx, m := range r.Media {
		disc := m.Position
		if disc <= 0 {
			disc = discIdx + 1
		}
		for trackIdx, t := range m.Tracks {
			position := t.Position
			if position <= 0 {
				position = trackIdx + 1
			}
			track := metadata.TrackMetadata{
				TrackID:     t.ID,
				Title:       t.Title,
				TrackNumber: parsePosition(t.Number, position),
				DiscNumber:  disc,
				DurationMs:  t.Length,
			}
			if t.Recording != nil {
				track.MBID = t.Recording.ID
				if track.Title == "" {
					track.Title = t.Recording.Title
				}
				if track.DurationMs == 0 {
					track.DurationMs = t.Recording.Length
				}
			}
			out.Tracks = append(out.Tracks, track)
		}
	}
	return out
}

func firstArtist(credits []ArtistResponse) (mbid, name string) {
	if len(credits) == 0 {
		return "", ""
	}
	return credits[0].ID, credits[0].Name
}

func mapGenres(genres []GenreResponse) []string {
	if len(genres) == 0 {
		return nil
	}
	out := make([]string, 0, len(genres))
	for _, g := range genres {
		if g.Name != "" {
			out = append(out, g.Name)
		}
	}
	return out
}

func firstFormat(media []MediaResponse) string {
	for _, m := range media {
		if m.Format != "" {
			return m.Format
		}
	}
	return ""
}

func countTracks(media []MediaResponse) int {
	n := 0
	for _, m := range media {
		n += len(m.Tracks)
	}
	return n
}

// parsePosition parses a MusicBrainz position/number string (e.g. "1", "A1")
// into an int, returning fallback when it cannot be parsed cleanly.
func parsePosition(s string, fallback int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	// Vinyl-style numbering like "A1": strip leading non-digits.
	digits := strings.TrimLeftFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if n, err := strconv.Atoi(digits); err == nil {
		return n
	}
	return fallback
}
