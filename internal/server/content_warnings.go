package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type warningClient struct {
	key     string
	baseURL string
	http    *http.Client
}

type warningItem struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	ItemTypeName string `json:"itemTypeName"`
	TMDBID       int    `json:"tmdbId"`
	IMDBID       string `json:"imdbId"`
	Topics       []struct {
		TopicID     int    `json:"topicId"`
		TopicName   string `json:"topicName"`
		YesSum      int    `json:"yesSum"`
		NoSum       int    `json:"noSum"`
		NumComments int    `json:"numComments"`
	} `json:"topicItemStats"`
}

type warningRating struct {
	ID                 int    `json:"id"`
	Yes                int    `json:"yes"`
	No                 int    `json:"no"`
	TriggerDescription string `json:"triggerDescription"`
	CueDescription     string `json:"cueDescription"`
}

type contentWarningComment struct {
	ID                 int    `json:"id"`
	Vote               string `json:"vote"`
	TriggerDescription string `json:"trigger_description,omitempty"`
	CueDescription     string `json:"cue_description,omitempty"`
}

var errWarningNotFound = errors.New("content warning match not found")
var errWarningRateLimited = errors.New("content warning provider rate limit reached")
var errWarningTitleUnavailable = errors.New("title service unavailable")

func newWarningClient(key string) *warningClient {
	return &warningClient{
		key:     strings.TrimSpace(key),
		baseURL: "https://www.doesthedogdie.com/api/v3",
		http: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *warningClient) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil) //nolint:gosec // Production origin is fixed; paths contain only encoded IDs.
	if err != nil {
		return err
	}
	req.Header.Set("X-API-KEY", c.key)
	resp, err := c.http.Do(req) //nolint:gosec // Requests use the fixed provider origin and redirects are disabled.
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		return errWarningRateLimited
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func (c *warningClient) lookup(ctx context.Context, mediaType string, tmdbID, imdbID *string) (*warningItem, error) {
	type identity struct{ name, value string }
	var ids []identity
	if tmdbID != nil && strings.TrimSpace(*tmdbID) != "" {
		ids = append(ids, identity{"tmdb", strings.TrimSpace(*tmdbID)})
	}
	if imdbID != nil && strings.TrimSpace(*imdbID) != "" {
		ids = append(ids, identity{"imdb", strings.TrimSpace(*imdbID)})
	}
	for _, id := range ids {
		var items []warningItem
		if err := c.get(ctx, "/items?"+url.Values{id.name: {id.value}}.Encode(), &items); err != nil {
			return nil, err
		}
		var match *warningItem
		for i := range items {
			item := &items[i]
			correctType := mediaType == "movie" && strings.EqualFold(item.ItemTypeName, "movie") ||
				mediaType == "series" && strings.EqualFold(item.ItemTypeName, "tv")
			correctID := id.name == "tmdb" && strconv.Itoa(item.TMDBID) == id.value ||
				id.name == "imdb" && strings.EqualFold(item.IMDBID, id.value)
			if !correctType || !correctID || item.ID <= 0 {
				continue
			}
			if match != nil {
				return nil, errWarningNotFound
			}
			match = item
		}
		if match != nil {
			var detail warningItem
			if err := c.get(ctx, "/items/"+strconv.Itoa(match.ID), &detail); err != nil {
				return nil, err
			}
			if detail.ID != match.ID {
				return nil, fmt.Errorf("provider returned an unexpected item")
			}
			return &detail, nil
		}
	}
	return nil, errWarningNotFound
}

func (c *warningClient) ratings(ctx context.Context, itemID, topicID int) ([]warningRating, error) {
	var ratings []warningRating
	path := fmt.Sprintf("/items/%d/ratings?%s", itemID, url.Values{
		"topicId": {strconv.Itoa(topicID)},
	}.Encode())
	if err := c.get(ctx, path, &ratings); err != nil {
		return nil, err
	}
	return ratings, nil
}

func (s *Server) warningTitleIDs(ctx context.Context, mediaType, id string) (*string, *string, error) {
	switch mediaType {
	case "movie":
		if s.moviesSvc == nil {
			return nil, nil, errWarningTitleUnavailable
		}
		movie, err := s.moviesSvc.GetMovie(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if movie == nil {
			return nil, nil, sql.ErrNoRows
		}
		return movie.TMDBID, movie.IMDBID, nil
	case "series":
		if s.seriesSvc == nil {
			return nil, nil, errWarningTitleUnavailable
		}
		series, err := s.seriesSvc.GetSeries(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if series == nil {
			return nil, nil, sql.ErrNoRows
		}
		return series.TMDBID, series.IMDBID, nil
	default:
		return nil, nil, fmt.Errorf("unsupported media type %q", mediaType)
	}
}

func (s *Server) contentWarnings(client *warningClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		mediaType, id := chi.URLParam(r, "mediaType"), chi.URLParam(r, "id")
		if mediaType != "movie" && mediaType != "series" {
			titleActionError(w, http.StatusBadRequest, "Unsupported media type.")
			return
		}
		key, err := s.effectiveWarningKey(r.Context(), client.key)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "content warning settings lookup failed", "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not load content warning settings.")
			return
		}
		if key == "" {
			titleActionError(w, http.StatusServiceUnavailable, "Content warnings are not configured. Add a DoesTheDogDie connection in Settings > Integrations > Connect.")
			return
		}
		tmdbID, imdbID, err := s.warningTitleIDs(r.Context(), mediaType, id)
		if errors.Is(err, sql.ErrNoRows) {
			titleActionError(w, http.StatusNotFound, "Title not found.")
			return
		}
		if errors.Is(err, errWarningTitleUnavailable) {
			titleActionError(w, http.StatusServiceUnavailable, "Title service is unavailable.")
			return
		}
		if err != nil {
			s.logger.ErrorContext(r.Context(), "content warning title lookup failed", "media_type", mediaType, "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not load the title.")
			return
		}
		activeClient := *client
		activeClient.key = key
		item, err := activeClient.lookup(r.Context(), mediaType, tmdbID, imdbID)
		if errors.Is(err, errWarningNotFound) {
			titleActionError(w, http.StatusNotFound, "No unambiguous content warning match was found.")
			return
		}
		if errors.Is(err, errWarningRateLimited) {
			titleActionError(w, http.StatusTooManyRequests, "DoesTheDogDie.com rate limit reached. Try again later.")
			return
		}
		if err != nil {
			s.logger.WarnContext(r.Context(), "content warning provider request failed", "media_type", mediaType, "error", err)
			titleActionError(w, http.StatusBadGateway, "DoesTheDogDie.com is unavailable or rejected the request.")
			return
		}
		topics := make([]map[string]any, 0, len(item.Topics))
		for _, topic := range item.Topics {
			topics = append(topics, map[string]any{
				"topic_id": topic.TopicID, "topic_name": topic.TopicName,
				"yes_sum": topic.YesSum, "no_sum": topic.NoSum, "num_comments": topic.NumComments,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"item": map[string]any{"id": item.ID, "name": item.Name}, "topics": topics,
		})
	}
}

func (s *Server) contentWarningComments(client *warningClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		mediaType, id := chi.URLParam(r, "mediaType"), chi.URLParam(r, "id")
		if mediaType != "movie" && mediaType != "series" {
			titleActionError(w, http.StatusBadRequest, "Unsupported media type.")
			return
		}
		topicID, err := strconv.Atoi(chi.URLParam(r, "topicID"))
		if err != nil || topicID <= 0 {
			titleActionError(w, http.StatusBadRequest, "Invalid content warning topic.")
			return
		}
		key, err := s.effectiveWarningKey(r.Context(), client.key)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "content warning settings lookup failed", "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not load content warning settings.")
			return
		}
		if key == "" {
			titleActionError(w, http.StatusServiceUnavailable, "Content warnings are not configured. Add a DoesTheDogDie connection in Settings > Integrations > Connect.")
			return
		}
		tmdbID, imdbID, err := s.warningTitleIDs(r.Context(), mediaType, id)
		if errors.Is(err, sql.ErrNoRows) {
			titleActionError(w, http.StatusNotFound, "Title not found.")
			return
		}
		if errors.Is(err, errWarningTitleUnavailable) {
			titleActionError(w, http.StatusServiceUnavailable, "Title service is unavailable.")
			return
		}
		if err != nil {
			s.logger.ErrorContext(r.Context(), "content warning title lookup failed", "media_type", mediaType, "error", err)
			titleActionError(w, http.StatusInternalServerError, "Could not load the title.")
			return
		}

		activeClient := *client
		activeClient.key = key
		item, err := activeClient.lookup(r.Context(), mediaType, tmdbID, imdbID)
		if errors.Is(err, errWarningNotFound) {
			titleActionError(w, http.StatusNotFound, "No unambiguous content warning match was found.")
			return
		}
		if errors.Is(err, errWarningRateLimited) {
			titleActionError(w, http.StatusTooManyRequests, "DoesTheDogDie.com rate limit reached. Try again later.")
			return
		}
		if err != nil {
			s.logger.WarnContext(r.Context(), "content warning provider request failed", "media_type", mediaType, "error", err)
			titleActionError(w, http.StatusBadGateway, "DoesTheDogDie.com is unavailable or rejected the request.")
			return
		}
		topicFound := false
		for _, topic := range item.Topics {
			if topic.TopicID == topicID {
				topicFound = true
				break
			}
		}
		if !topicFound {
			titleActionError(w, http.StatusNotFound, "Content warning topic not found.")
			return
		}

		ratings, err := activeClient.ratings(r.Context(), item.ID, topicID)
		if errors.Is(err, errWarningRateLimited) {
			titleActionError(w, http.StatusTooManyRequests, "DoesTheDogDie.com rate limit reached. Try again later.")
			return
		}
		if err != nil {
			s.logger.WarnContext(r.Context(), "content warning comments request failed", "media_type", mediaType, "topic_id", topicID, "error", err)
			titleActionError(w, http.StatusBadGateway, "DoesTheDogDie.com is unavailable or rejected the request.")
			return
		}
		comments := make([]contentWarningComment, 0, len(ratings))
		for _, rating := range ratings {
			if strings.TrimSpace(rating.TriggerDescription) == "" &&
				strings.TrimSpace(rating.CueDescription) == "" {
				continue
			}
			vote := "Mixed"
			if rating.Yes > rating.No {
				vote = "Yes"
			} else if rating.No > rating.Yes {
				vote = "No"
			}
			comments = append(comments, contentWarningComment{
				ID:                 rating.ID,
				Vote:               vote,
				TriggerDescription: rating.TriggerDescription,
				CueDescription:     rating.CueDescription,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"comments": comments})
	}
}
