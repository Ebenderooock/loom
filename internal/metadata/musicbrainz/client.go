package musicbrainz

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebenderooock/loom/internal/buildinfo"
)

// Config holds MusicBrainz client configuration.
type Config struct {
	BaseURL string        // MusicBrainz API base URL (default: https://musicbrainz.org/ws/2)
	Timeout time.Duration // HTTP request timeout (default: 10s)
	// RequestInterval is the minimum gap between requests. Zero disables
	// throttling, except for the public MusicBrainz server, which is always
	// limited to PublicRequestInterval.
	RequestInterval time.Duration
	// AuthHeaderName and AuthHeaderValue are sent with every request when set,
	// for hosted mirrors that require a token.
	AuthHeaderName  string
	AuthHeaderValue string
}

// PublicBaseURL is the public MusicBrainz web service.
const PublicBaseURL = "https://musicbrainz.org/ws/2"

// PublicRequestInterval is the public MusicBrainz rate limit.
const PublicRequestInterval = time.Second

// DefaultConfig returns the default MusicBrainz configuration.
func DefaultConfig() *Config {
	return &Config{
		BaseURL:         PublicBaseURL,
		Timeout:         10 * time.Second,
		RequestInterval: PublicRequestInterval,
	}
}

// IsPublicHost reports whether baseURL points at musicbrainz.org.
func IsPublicHost(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "musicbrainz.org" || strings.HasSuffix(host, ".musicbrainz.org")
}

// Client is the MusicBrainz HTTP client.
// It manages rate limiting, retries, and request throttling.
type Client struct {
	config     *Config
	httpClient *http.Client

	// Throttler enforces 1s minimum delay between requests.
	throttler *Throttler
}

// Throttler ensures at most one request per second (MusicBrainz rate limit).
// It uses a mutex to serialize requests and a timer for the 1s delay.
type Throttler struct {
	mu       sync.Mutex
	lastReq  time.Time
	interval time.Duration
}

// NewThrottler creates a new throttler with the specified interval.
func NewThrottler(interval time.Duration) *Throttler {
	return &Throttler{
		interval: interval,
		lastReq:  time.Now().Add(-interval), // Allow first request immediately
	}
}

// Wait blocks until the throttler permits a new request.
// It ensures at least 'interval' has elapsed since the last request.
func (t *Throttler) Wait() {
	t.mu.Lock()
	defer t.mu.Unlock()

	elapsed := time.Since(t.lastReq)
	if elapsed < t.interval {
		time.Sleep(t.interval - elapsed)
	}
	t.lastReq = time.Now()
}

// NewClient creates a new MusicBrainz client with the given config.
func NewClient(cfg *Config) *Client {
	if cfg == nil {
		cfg = DefaultConfig()
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	httpClient := &http.Client{
		Timeout: timeout,
	}

	interval := cfg.RequestInterval
	if interval < 0 {
		interval = 0
	}
	if IsPublicHost(cfg.BaseURL) && interval < PublicRequestInterval {
		interval = PublicRequestInterval
	}

	return &Client{
		config:     cfg,
		httpClient: httpClient,
		throttler:  NewThrottler(interval),
	}
}

// GetArtist fetches an artist by MBID.
func (c *Client) GetArtist(ctx context.Context, mbid string) (*ArtistMetadata, error) {
	url := fmt.Sprintf("%s/artist/%s?fmt=json&inc=genres+url-rels+ratings", c.config.BaseURL, url.QueryEscape(mbid))
	resp := &ArtistResponse{}

	if err := c.doRequest(ctx, url, resp); err != nil {
		return nil, err
	}

	return MapArtist(resp), nil
}

// GetRelease fetches a release/album by MBID.
func (c *Client) GetRelease(ctx context.Context, mbid string) (*ReleaseMetadata, error) {
	url := fmt.Sprintf("%s/release/%s?fmt=json&inc=artist-credits+media+release-groups", c.config.BaseURL, url.QueryEscape(mbid))
	resp := &ReleaseResponse{}

	if err := c.doRequest(ctx, url, resp); err != nil {
		return nil, err
	}

	return MapRelease(resp), nil
}

// GetRecording fetches a recording/track by MBID.
func (c *Client) GetRecording(ctx context.Context, mbid string) (*RecordingMetadata, error) {
	url := fmt.Sprintf("%s/recording/%s?fmt=json&inc=artist-credits", c.config.BaseURL, url.QueryEscape(mbid))
	resp := &RecordingResponse{}

	if err := c.doRequest(ctx, url, resp); err != nil {
		return nil, err
	}

	return MapRecording(resp), nil
}

// GetISRCRecordings returns every recording and linked release group indexed
// under an exact ISRC. MusicBrainz's ISRC lookup only returns recordings; the
// associated releases must be browsed separately and paginated.
func (c *Client) GetISRCRecordings(ctx context.Context, isrc string) (*ISRCResponse, error) {
	isrc = strings.ToUpper(strings.TrimSpace(isrc))
	if len(isrc) != 12 {
		return nil, fmt.Errorf("musicbrainz: invalid ISRC")
	}
	for i, r := range isrc {
		if i < 2 && (r < 'A' || r > 'Z') ||
			i >= 2 && i < 5 && !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) ||
			i >= 5 && (r < '0' || r > '9') {
			return nil, fmt.Errorf("musicbrainz: invalid ISRC")
		}
	}
	params := url.Values{
		"fmt": {"json"},
		"inc": {"artist-credits"},
	}
	endpoint := fmt.Sprintf("%s/isrc/%s?%s", c.config.BaseURL, url.PathEscape(isrc), params.Encode())
	resp := &ISRCResponse{}
	if err := c.doRequest(ctx, endpoint, resp); err != nil {
		return nil, err
	}
	for i := range resp.Recordings {
		recording := &resp.Recordings[i]
		if recording.ID == "" || recording.Title == "" || len(recording.Artists) == 0 {
			return nil, fmt.Errorf("musicbrainz: incomplete recording data for ISRC %s", isrc)
		}
		for _, credit := range recording.Artists {
			if credit.Artist.Name == "" && credit.Name == "" {
				return nil, fmt.Errorf("musicbrainz: incomplete artist credits for ISRC %s", isrc)
			}
		}
		releases, err := c.getISRCRecordingReleases(ctx, recording.ID)
		if err != nil {
			return nil, err
		}
		recording.Releases = releases
	}
	return resp, nil
}

const (
	isrcReleaseBrowsePageSize = 100
	isrcMaxLinkedReleases     = 10_000
)

// getISRCRecordingReleases browses every linked release. A recording lookup's
// embedded release list is capped and omits release-group data, so it is not
// safe for selecting an album. Any inconsistent, truncated, or incomplete
// browse response fails the whole ISRC lookup instead of returning candidates
// from only the visible subset.
func (c *Client) getISRCRecordingReleases(ctx context.Context, recordingID string) ([]ISRCRelease, error) {
	offset := 0
	total := -1
	seen := make(map[string]struct{})
	releases := make([]ISRCRelease, 0)
	for {
		params := url.Values{
			"fmt":       {"json"},
			"inc":       {"artist-credits release-groups"},
			"limit":     {strconv.Itoa(isrcReleaseBrowsePageSize)},
			"offset":    {strconv.Itoa(offset)},
			"recording": {recordingID},
		}
		endpoint := fmt.Sprintf("%s/release?%s", c.config.BaseURL, params.Encode())
		var page ISRCReleaseBrowseResponse
		if err := c.doRequest(ctx, endpoint, &page); err != nil {
			return nil, err
		}
		if page.ReleaseCount == nil || page.ReleaseOffset == nil ||
			*page.ReleaseOffset != offset || *page.ReleaseCount < 0 ||
			*page.ReleaseCount > isrcMaxLinkedReleases ||
			(total >= 0 && *page.ReleaseCount != total) {
			return nil, fmt.Errorf("musicbrainz: inconsistent release pagination for recording %s", recordingID)
		}
		if total < 0 {
			total = *page.ReleaseCount
		}
		if len(page.Releases) == 0 && offset < total {
			return nil, fmt.Errorf("musicbrainz: incomplete release browse for recording %s", recordingID)
		}
		if offset+len(page.Releases) > total || len(page.Releases) > isrcReleaseBrowsePageSize {
			return nil, fmt.Errorf("musicbrainz: invalid release page for recording %s", recordingID)
		}
		for _, release := range page.Releases {
			if release.ID == "" || release.Title == "" ||
				release.ReleaseGroup == nil || release.ReleaseGroup.ID == "" {
				return nil, fmt.Errorf("musicbrainz: incomplete linked release data for recording %s", recordingID)
			}
			if _, duplicate := seen[release.ID]; duplicate {
				return nil, fmt.Errorf("musicbrainz: duplicate linked release in browse for recording %s", recordingID)
			}
			seen[release.ID] = struct{}{}
			releases = append(releases, release)
		}
		offset += len(page.Releases)
		if offset == total {
			return releases, nil
		}
	}
}

// SearchArtist searches for artists by query string.
// Returns a list of matching artists with pagination support.
func (c *Client) SearchArtist(ctx context.Context, query string, offset, limit int) ([]*ArtistMetadata, error) {
	params := url.Values{
		"fmt":    {"json"},
		"query":  {query},
		"offset": {strconv.Itoa(offset)},
		"limit":  {strconv.Itoa(limit)},
	}
	url := fmt.Sprintf("%s/artist?%s", c.config.BaseURL, params.Encode())

	resp := &SearchResponse{}
	if err := c.doRequest(ctx, url, resp); err != nil {
		return nil, err
	}

	var results []*ArtistMetadata
	for _, artist := range resp.Artists {
		if mapped := MapArtist(&artist); mapped != nil {
			results = append(results, mapped)
		}
	}

	return results, nil
}

// SearchReleaseGroup searches for abstract albums rather than concrete
// editions, so different pressings of the same album are returned as one hit.
func (c *Client) SearchReleaseGroup(ctx context.Context, query string, offset, limit int) ([]*ReleaseGroupFull, error) {
	params := url.Values{
		"fmt":    {"json"},
		"query":  {query},
		"offset": {strconv.Itoa(offset)},
		"limit":  {strconv.Itoa(limit)},
	}
	endpoint := fmt.Sprintf("%s/release-group?%s", c.config.BaseURL, params.Encode())
	resp := &SearchResponse{}
	if err := c.doRequest(ctx, endpoint, resp); err != nil {
		return nil, err
	}
	results := make([]*ReleaseGroupFull, 0, len(resp.ReleaseGroup))
	for i := range resp.ReleaseGroup {
		group := resp.ReleaseGroup[i]
		results = append(results, &group)
	}
	return results, nil
}

// SearchRelease searches for releases/albums by query string.
// Returns a list of matching releases with pagination support.
func (c *Client) SearchRelease(ctx context.Context, query string, offset, limit int) ([]*ReleaseMetadata, error) {
	params := url.Values{
		"fmt":    {"json"},
		"query":  {query},
		"offset": {strconv.Itoa(offset)},
		"limit":  {strconv.Itoa(limit)},
	}
	url := fmt.Sprintf("%s/release?%s", c.config.BaseURL, params.Encode())

	resp := &SearchResponse{}
	if err := c.doRequest(ctx, url, resp); err != nil {
		return nil, err
	}

	var results []*ReleaseMetadata
	for _, release := range resp.Releases {
		if mapped := MapRelease(&release); mapped != nil {
			results = append(results, mapped)
		}
	}

	return results, nil
}

// doRequest performs an HTTP request with error handling, retries, and throttling.
// It implements exponential backoff for 429 responses and enforces the 1s throttle.
func (c *Client) doRequest(ctx context.Context, endpoint string, result interface{}) error {
	// Exponential backoff parameters
	const (
		maxRetries     = 5
		initialBackoff = 1 * time.Second
		maxBackoff     = 60 * time.Second
	)

	backoff := initialBackoff

	for attempt := 0; attempt <= maxRetries; attempt++ {
		// Check context before each attempt
		if ctx.Err() != nil {
			return NewContextError(ctx.Err())
		}
		// Retries are spaced like normal requests so concurrent jobs never
		// exceed the configured rate.
		c.throttler.Wait()

		req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		if err != nil {
			return NewNetworkError(err)
		}

		// Set User-Agent header (required by MusicBrainz)
		// MusicBrainz requires a descriptive User-Agent to identify clients
		req.Header.Set("User-Agent", userAgent())
		req.Header.Set("Accept", "application/json")
		if c.config.AuthHeaderName != "" && c.config.AuthHeaderValue != "" {
			req.Header.Set(c.config.AuthHeaderName, c.config.AuthHeaderValue)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			// Network error; retry with backoff
			if attempt < maxRetries {
				if err := sleepContext(ctx, backoff); err != nil {
					return NewContextError(err)
				}
				backoff = c.nextBackoff(backoff, maxBackoff)
				continue
			}
			return NewNetworkError(err)
		}
		defer resp.Body.Close()

		// Handle HTTP status codes
		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated:
			// Success; decode and return
			if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
				return NewResponseError(resp.StatusCode, err)
			}
			return nil

		case http.StatusNotFound:
			// 404: Entity not found (no retry)
			body, _ := io.ReadAll(resp.Body)
			return NewNotFoundError(fmt.Sprintf("entity not found: %s", string(body)))

		case http.StatusTooManyRequests:
			// 429: Rate limited; parse Retry-After header and backoff
			retryAfter := c.parseRetryAfter(resp, backoff)
			if attempt < maxRetries {
				_ = resp.Body.Close()
				if err := sleepContext(ctx, retryAfter); err != nil {
					return NewContextError(err)
				}
				backoff = c.nextBackoff(backoff, maxBackoff)
				continue
			}
			return NewRateLimitError("rate limit exceeded, max retries reached", int(retryAfter.Seconds()))

		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			// 4xx client errors (not retryable)
			body, _ := io.ReadAll(resp.Body)
			return NewClientError(resp.StatusCode, fmt.Sprintf("client error: %s", string(body)))

		case http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			// 5xx server errors; retry with backoff
			if attempt < maxRetries {
				_ = resp.Body.Close()
				if err := sleepContext(ctx, backoff); err != nil {
					return NewContextError(err)
				}
				backoff = c.nextBackoff(backoff, maxBackoff)
				continue
			}
			body, _ := io.ReadAll(resp.Body)
			return NewServerError(resp.StatusCode, fmt.Sprintf("server error: %s", string(body)))

		default:
			if resp.StatusCode >= 500 {
				// Server error; retry with backoff
				if attempt < maxRetries {
					_ = resp.Body.Close()
					if err := sleepContext(ctx, backoff); err != nil {
						return NewContextError(err)
					}
					backoff = c.nextBackoff(backoff, maxBackoff)
					continue
				}
				body, _ := io.ReadAll(resp.Body)
				return NewServerError(resp.StatusCode, fmt.Sprintf("server error: %s", string(body)))
			}

			// Other 4xx errors
			body, _ := io.ReadAll(resp.Body)
			return NewClientError(resp.StatusCode, fmt.Sprintf("client error: %s", string(body)))
		}
	}

	// Exhausted retries (should not reach here)
	return NewServerError(http.StatusServiceUnavailable, "max retries exhausted")
}

// userAgent identifies Loom with a version and contact URL, as MusicBrainz
// requires; generic agents are throttled more aggressively.
func userAgent() string {
	return fmt.Sprintf("Loom/%s ( https://github.com/ebenderooock/loom )", buildinfo.Version)
}

// sleepContext waits for d or until ctx is cancelled.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// parseRetryAfter extracts the Retry-After duration from response headers.
// Falls back to exponential backoff if header is not present.
func (c *Client) parseRetryAfter(resp *http.Response, fallback time.Duration) time.Duration {
	retryAfter := resp.Header.Get("Retry-After")
	if retryAfter == "" {
		return fallback
	}

	// Try parsing as seconds
	if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil {
		return time.Duration(seconds) * time.Second
	}

	// Try parsing as HTTP date
	if t, err := http.ParseTime(retryAfter); err == nil {
		if duration := time.Until(t); duration > 0 {
			return duration
		}
	}

	return fallback
}

// nextBackoff calculates the next backoff duration (exponential, capped at max).
func (c *Client) nextBackoff(current, max time.Duration) time.Duration {
	next := current * 2
	if next > max {
		return max
	}
	return next
}
