package indexers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/ebenderooock/loom/internal/indexerstats"
)

// Statistics returns the service's optional effectiveness collector.
func (s *Service) Statistics() *indexerstats.Store { return s.statistics }

// Fingerprints contain evaluation inputs only, so identical releases can carry
// multiple source receipts without persisting download URLs or credentials.
func resultFingerprint(r Result) string {
	data, _ := json.Marshal(struct {
		IndexerID, GUID, Infohash  string
		Title                      string
		Size                       int64
		Seeders, Peers             *int
		PubDate                    time.Time
		Quality                    string
		Freeleech, Internal, Scene bool
	}{r.IndexerID, r.GUID, r.Infohash, r.Title, r.Size, r.Seeders, r.Peers, r.PubDate, r.Quality, r.Freeleech, r.Internal, r.Scene})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func queryMedia(q Query) string {
	for _, category := range q.Categories {
		switch int(category) / 1000 {
		case 2:
			return "movie"
		case 3:
			return "music"
		case 5:
			return "tv"
		}
	}
	if q.TVDBID != "" || q.Season > 0 || q.Episode > 0 {
		return "tv"
	}
	if q.IMDBID != "" || q.TMDBID != "" {
		return "movie"
	}
	return "other"
}

func (s *Service) observeSearch(ctx context.Context, q Query, id, name string, results *Results, elapsed time.Duration, searchErr error, skipped bool) {
	if s.statistics == nil {
		return
	}
	status := "ok"
	var denied *BudgetDenied
	switch {
	case skipped || errors.As(searchErr, &denied):
		status = "skipped"
	case errors.Is(searchErr, context.Canceled):
		status = "cancelled"
	case searchErr != nil:
		status = "failed"
	}
	var raw int
	var usable []Result
	if results != nil && searchErr == nil {
		raw = len(results.Items)
		usable = validateResults(results.Items)
		if len(q.Categories) > 0 {
			usable = filterByCategory(usable, q.Categories)
		}
	}
	hashes := make([]string, len(usable))
	for i, r := range usable {
		hashes[i] = resultFingerprint(r)
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tokens, err := s.statistics.RecordSearch(saveCtx, indexerstats.Search{
		IndexerID: id, IndexerName: name, MediaType: queryMedia(q), Status: status,
		Raw: raw, Usable: len(usable), ResponseMS: elapsed.Milliseconds(),
	}, hashes)
	s.statistics.Warn(saveCtx, err)
	if err != nil || results == nil {
		return
	}
	byHash := make(map[string]string, len(hashes))
	for i, hash := range hashes {
		byHash[hash] = tokens[i]
	}
	for i := range results.Items {
		if token := byHash[resultFingerprint(results.Items[i])]; token != "" {
			results.Items[i].StatsTokens = []string{token}
		}
	}
}

// RecordEvaluation records actual evaluation stages against trusted result receipts.
func (s *Service) RecordEvaluation(ctx context.Context, r Result, mediaType string, identity, quality indexerstats.Stage, reason string) {
	if s.statistics == nil {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.statistics.Warn(saveCtx, s.statistics.Evaluate(saveCtx, r.StatsTokens, resultFingerprint(r), mediaType, identity, quality, reason))
}
