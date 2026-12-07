package connect

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const doesTheDogDieAPIURL = "https://www.doesthedogdie.com/api/v3/items?q=old%20yeller"

type doesTheDogDieProvider struct {
	apiURL string
	client *http.Client
}

func (p *doesTheDogDieProvider) Test(ctx context.Context, settings ProviderSettings) error {
	key := strings.TrimSpace(settings.APIKey)
	if key == "" || len(key) > 256 {
		return fmt.Errorf("doesthedogdie test: a valid API key is required")
	}
	for _, c := range key {
		if c <= ' ' || c > '~' {
			return fmt.Errorf("doesthedogdie test: API key must contain printable characters without spaces")
		}
	}

	apiURL := p.apiURL
	if apiURL == "" {
		apiURL = doesTheDogDieAPIURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return fmt.Errorf("doesthedogdie test: create request: %w", err)
	}
	req.Header.Set("X-API-KEY", key)

	client := p.client
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("doesthedogdie test: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("doesthedogdie test: unexpected status %d", resp.StatusCode)
	}
	return nil
}

func (*doesTheDogDieProvider) NotifyLibraryUpdate(context.Context, ProviderSettings) error {
	return nil
}

func (*doesTheDogDieProvider) ActiveSessions(context.Context, ProviderSettings) ([]Session, error) {
	return nil, nil
}
