package indexers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ebenderooock/loom/internal/indexers"
	"github.com/ebenderooock/loom/internal/indexerstats"
)

func TestStatisticsBatchStreamParityAndTrustedEvaluation(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "batch", true: "stream"}[stream], func(t *testing.T) {
			_, db := openTestDB(t)
			ctx := context.Background()
			stats, err := indexerstats.New(ctx, db, quietLogger())
			if err != nil {
				t.Fatal(err)
			}
			reg := indexers.NewRegistry()
			if err := reg.Register(&fakeIndexer{id: "one", name: "One", results: []indexers.Result{
				{IndexerID: "one", Title: "Example.2020.1080p", GUID: "valid", Link: "https://tracker.test/release?apikey=private", Size: 1000, Category: []indexers.Category{2000}},
				{IndexerID: "one", Title: "", Link: "https://tracker.test/invalid"},
				{IndexerID: "one", Title: "Wrong category", Link: "https://tracker.test/tv", Category: []indexers.Category{5000}},
			}}); err != nil {
				t.Fatal(err)
			}
			svc, err := indexers.NewService(indexers.ServiceOptions{Repository: indexers.NewSQLiteRepository(db), Registry: reg, Statistics: stats, Logger: quietLogger()})
			if err != nil {
				t.Fatal(err)
			}
			q := indexers.Query{Term: "Example", Categories: []indexers.Category{2000}}
			var result indexers.Result
			if stream {
				events := make(chan indexers.StreamEvent, 16)
				svc.SearchStream(ctx, q, nil, 0, events)
				close(events)
				for event := range events {
					if event.Type == indexers.EventIndexerResult {
						if len(event.Results) != 1 {
							t.Fatalf("filtered results: %+v", event.Results)
						}
						result = event.Results[0]
					}
				}
			} else {
				out := svc.Search(ctx, q, nil, 0)
				if len(out.Results) != 1 {
					t.Fatalf("filtered results: %+v", out.Results)
				}
				result = out.Results[0]
			}
			if len(result.StatsTokens) != 1 {
				t.Fatal("missing server receipt")
			}
			changed := result
			changed.Size++
			svc.RecordEvaluation(ctx, changed, "movie", indexerstats.Passed, indexerstats.Passed, "")
			changed = result
			changed.GUID = "another-release"
			svc.RecordEvaluation(ctx, changed, "movie", indexerstats.Passed, indexerstats.Passed, "")
			svc.RecordEvaluation(ctx, result, "movie", indexerstats.Passed, indexerstats.Rejected, "quality_not_allowed")
			svc.RecordEvaluation(ctx, result, "movie", indexerstats.Passed, indexerstats.Passed, "")
			var raw, usable, evaluated, quality int
			if err := db.QueryRow(`SELECT raw_results,usable_results FROM indexer_stats_searches`).Scan(&raw, &usable); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT COUNT(*),MAX(quality_state) FROM indexer_stats_results WHERE evaluated_at>0`).Scan(&evaluated, &quality); err != nil {
				t.Fatal(err)
			}
			if raw != 3 || usable != 1 || evaluated != 1 || quality != int(indexerstats.Rejected) {
				t.Fatalf("raw=%d usable=%d evaluations=%d quality=%d", raw, usable, evaluated, quality)
			}
			var receiptHash string
			if err := db.QueryRow(`SELECT fingerprint FROM indexer_stats_results`).Scan(&receiptHash); err != nil {
				t.Fatal(err)
			}
			if len(receiptHash) != 64 {
				t.Fatalf("expected digest, got %q", receiptHash)
			}
		})
	}
}

func TestStatisticsCooldownSkipsInBothPaths(t *testing.T) {
	_, db := openTestDB(t)
	ctx := context.Background()
	stats, err := indexerstats.New(ctx, db, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	reg := indexers.NewRegistry()
	if err := reg.Register(&fakeIndexer{id: "one", name: "One"}); err != nil {
		t.Fatal(err)
	}
	svc, err := indexers.NewService(indexers.ServiceOptions{
		Repository: indexers.NewSQLiteRepository(db), Registry: reg, Statistics: stats, Logger: quietLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Availability().RecordFailure("one")
	svc.Availability().RecordFailure("one")
	svc.Search(ctx, indexers.Query{Term: "Example"}, nil, 0)
	events := make(chan indexers.StreamEvent, 16)
	svc.SearchStream(ctx, indexers.Query{Term: "Example"}, nil, 0, events)
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM indexer_stats_searches WHERE indexer_id='one' AND indexer_name='One' AND status='skipped'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("cooldown observations = %d, want one skip per path", count)
	}
}

func TestStatisticsHTTPIncludesDisabledAndValidatesPeriod(t *testing.T) {
	_, db := openTestDB(t)
	ctx := context.Background()
	stats, err := indexerstats.New(ctx, db, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	repo := indexers.NewSQLiteRepository(db)
	if _, err := repo.Create(ctx, indexers.Definition{ID: "disabled", Name: "Disabled indexer", Kind: indexers.KindNull, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	svc, err := indexers.NewService(indexers.ServiceOptions{Repository: repo, Statistics: stats, Logger: quietLogger()})
	if err != nil {
		t.Fatal(err)
	}
	server := mountTestHTTP(t, svc)
	defer server.Close()
	for _, tt := range []struct {
		path string
		want int
	}{
		{"/stats?days=30", http.StatusOK},
		{"/stats?days=31", http.StatusBadRequest},
		{"/stats?media_type=invalid", http.StatusBadRequest},
		{"/disabled/stats?days=7", http.StatusOK},
		{"/missing/stats", http.StatusNotFound},
	} {
		resp, err := http.Get(server.URL + "/api/v1/indexers" + tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tt.want {
			t.Errorf("%s: got %d want %d", tt.path, resp.StatusCode, tt.want)
		}
		if tt.path == "/stats?days=30" {
			var report indexerstats.Report
			if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
				t.Fatal(err)
			}
			if len(report.Data) != 1 || !report.Data[0].Configured || report.Data[0].Enabled || report.Data[0].Acquisition.Reliability.Value != nil {
				t.Fatalf("disabled/no observations: %+v", report)
			}
		}
		_ = resp.Body.Close()
	}
}
