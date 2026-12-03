package musicsearch

import (
	"context"

	"github.com/ebenderooock/loom/internal/indexers"
	"github.com/ebenderooock/loom/internal/indexerstats"
	"github.com/ebenderooock/loom/internal/music"
)

func (e *Engine) recordStatistics(ctx context.Context, result indexers.Result, identity, hasProfile, allowed bool, reason string) {
	i, q := indexerstats.Rejected, indexerstats.NotEvaluated
	if identity {
		i = indexerstats.Passed
		if hasProfile {
			q = indexerstats.Rejected
			if allowed {
				q = indexerstats.Passed
			} else if reason == "" {
				reason = "quality_not_allowed"
			}
		}
	}
	if e.indexerSvc != nil {
		e.indexerSvc.RecordEvaluation(ctx, result, "music", i, q, reason)
	}
}

func (e *Engine) recordSourceStatistics(ctx context.Context, result indexers.Result, defs []*music.AudioQualityDefinition, profile *music.AudioQualityProfile, matches func(indexers.Result) bool) {
	for _, source := range result.StatsSources {
		if !matches(source) {
			e.recordStatistics(ctx, source, false, profile != nil, false, "identity_mismatch")
			continue
		}
		parsed := music.ParseMusic(source.Title)
		score := music.ScoreAudioRelease(parsed, defs, profile, seeders(source), source.Size)
		reason := ""
		if profile != nil && score.Allowed {
			formatScore, _ := e.formatScore(profile, parsed, &source)
			if formatScore < profile.MinFormatScore {
				reason = "below_min_format_score"
			}
		}
		e.recordStatistics(ctx, source, true, profile != nil, score.Allowed, reason)
	}
}
