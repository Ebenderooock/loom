package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const plexDiscoverURL = "https://discover.provider.plex.tv"
const plexPageSize = 100

var plexMetadataKey = regexp.MustCompile(`^/library/metadata/[a-zA-Z0-9_-]+(?:/children)?$`)

// PlexProvider fetches a Plex account watchlist or its legacy RSS feed.
type PlexProvider struct {
	client    *http.Client
	mediaType string
}

// NewPlexWatchlist returns a watchlist provider for movies or series.
func NewPlexWatchlist(mediaType string) *PlexProvider {
	return &PlexProvider{
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		mediaType: mediaType,
	}
}

type plexMetadata struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Type  string `json:"type"`
	Year  int    `json:"year"`
	GUID  []struct {
		ID string `json:"id"`
	} `json:"Guid"`
}

type plexContainer struct {
	TotalSize *int           `json:"totalSize"`
	Metadata  []plexMetadata `json:"Metadata"`
}

func (p *PlexProvider) Fetch(ctx context.Context, cfg ProviderConfig) ([]Item, error) {
	// Preserve existing Plex lists configured with an RSS URL.
	if cfg.URL != "" {
		return NewRSS().Fetch(ctx, cfg)
	}
	if cfg.AccessToken == "" {
		return nil, fmt.Errorf("plex: connect an enabled Plex account in Settings > Connections")
	}
	if p.mediaType != "movie" && p.mediaType != "series" {
		return nil, fmt.Errorf("plex: media type must be movie or series")
	}

	var items []Item
	for start := 0; ; {
		query := url.Values{
			"X-Plex-Container-Start": {strconv.Itoa(start)},
			"X-Plex-Container-Size":  {strconv.Itoa(plexPageSize)},
		}
		page, err := p.get(ctx, "/library/sections/watchlist/all?"+query.Encode(), cfg.AccessToken)
		if err != nil {
			return nil, err
		}
		if page.TotalSize == nil || *page.TotalSize < 0 || start+len(page.Metadata) > *page.TotalSize {
			return nil, fmt.Errorf("plex: invalid watchlist pagination")
		}
		for _, entry := range page.Metadata {
			kind := entry.Type
			if kind == "show" {
				kind = "series"
			}
			if kind != p.mediaType {
				continue
			}
			if !plexMetadataKey.MatchString(entry.Key) || entry.Title == "" {
				return nil, fmt.Errorf("plex: invalid watchlist item")
			}
			key := strings.TrimSuffix(entry.Key, "/children")
			detail, err := p.get(ctx, key+"?includeGuids=1", cfg.AccessToken)
			if err != nil {
				return nil, err
			}
			if len(detail.Metadata) != 1 {
				return nil, fmt.Errorf("plex: invalid metadata response")
			}
			item := Item{ExternalID: key, Title: entry.Title, Year: entry.Year, MediaType: kind}
			if item.Year == 0 {
				item.Year = detail.Metadata[0].Year
			}
			for _, metadata := range []plexMetadata{entry, detail.Metadata[0]} {
				for _, guid := range metadata.GUID {
					setGUID(&item, guid.ID)
				}
			}
			if item.IMDbID == "" && item.TMDbID == "" && item.TVDbID == "" {
				return nil, fmt.Errorf("plex: metadata for %s has no external IDs", key)
			}
			items = append(items, item)
		}
		start += len(page.Metadata)
		if start >= *page.TotalSize {
			return items, nil
		}
		if len(page.Metadata) == 0 {
			return nil, fmt.Errorf("plex: incomplete watchlist page")
		}
	}
}

func (p *PlexProvider) get(ctx context.Context, path, token string) (*plexContainer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, plexDiscoverURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("plex: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Token", token)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plex: request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("plex: unexpected status %d", resp.StatusCode)
	}
	var result struct {
		MediaContainer *plexContainer `json:"MediaContainer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&result); err != nil || result.MediaContainer == nil {
		return nil, fmt.Errorf("plex: invalid response")
	}
	return result.MediaContainer, nil
}
