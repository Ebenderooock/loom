package autosearch

import (
	"testing"

	"github.com/ebenderooock/loom/internal/indexers"
	"github.com/ebenderooock/loom/internal/indexerstats"
	"github.com/ebenderooock/loom/internal/qualityprofiles"
)

func TestStatisticsTrackActualEvaluationStages(t *testing.T) {
	e, defs := explanationEngine()
	zero := 0
	for _, tt := range []struct {
		name, title, target string
		identity, quality   indexerstats.Stage
	}{
		{"wrong identity", "Other.2020.1080p.BluRay.x264", "Example", indexerstats.Rejected, indexerstats.NotEvaluated},
		{"seeder rejection after quality passes", "Example.2020.1080p.BluRay.x264", "Example", indexerstats.Passed, indexerstats.Passed},
		{"unscoped", "Example.2020.1080p.BluRay.x264", "", indexerstats.NotEvaluated, indexerstats.NotEvaluated},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sr := e.evaluateResult(SearchRequest{Title: tt.target, MediaType: "movie"}, indexers.Result{Title: tt.title, Seeders: &zero}, defs,
				map[string]int{"bluray": 0}, map[string]bool{"bluray": true}, nil,
				&qualityprofiles.QualityProfile{}, existingQuality{}, -1, false)
			if sr.IdentityState != tt.identity || sr.QualityState != tt.quality {
				t.Fatalf("stages identity=%v quality=%v rejection=%s", sr.IdentityState, sr.QualityState, sr.RejectReason)
			}
			if tt.name == "seeder rejection after quality passes" && sr.RejectReason != "zero_seeders" {
				t.Fatalf("unexpected rejection: %s", sr.RejectReason)
			}
		})
	}
}
