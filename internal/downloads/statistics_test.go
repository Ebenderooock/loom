package downloads

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/ebenderooock/loom/internal/indexerstats"
)

func TestAcquisitionStatisticsAndCompletionReplay(t *testing.T) {
	ctx := context.Background()
	history := openHistoryTestStore(t)
	stats, err := indexerstats.New(ctx, history.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	history.SetStatistics(stats)
	reg, client := acquisitionRegistry(t, history, false)
	req := AddRequest{Title: "Example", IndexerID: "one", MediaType: "movie", TorrentURL: "https://provider.test/download"}
	if _, err := reg.Acquire(ctx, "client", req, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Acquire(ctx, "client", req, nil); !errors.Is(err, ErrAcquisitionDeferred) {
		t.Fatalf("duplicate admission: %v", err)
	}
	if client.calls.Load() != 1 {
		t.Fatal("remote Add repeated")
	}
	if err := history.RecordCompletion(ctx, &DownloadCompletedEvent{ClientID: "client", DownloadID: "download", CompletedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	monitor := &Monitor{historyStore: history, logger: slog.Default(), lastCompleted: map[string]bool{}}
	// Even an already-recorded completion repairs/replays the statistics once.
	for i := 0; i < 2; i++ {
		monitor.emitCompletions(ctx, []Item{{ClientID: "client", ID: "download", Status: StatusItemCompleted}})
	}
	var count int
	var submission, download string
	if err := history.db.QueryRow(`SELECT COUNT(*),MAX(submission),MAX(download_state) FROM indexer_stats_attempts`).Scan(&count, &submission, &download); err != nil {
		t.Fatal(err)
	}
	if count != 1 || submission != "queued" || download != "completed" {
		t.Fatalf("count=%d submission=%s download=%s", count, submission, download)
	}
}

func TestSearchAdmissionsNeverCountAsDownloadAttempts(t *testing.T) {
	ctx := context.Background()
	history := openHistoryTestStore(t)
	stats, err := indexerstats.New(ctx, history.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	history.SetStatistics(stats)
	id, err := history.beginAcquisition(ctx, AddRequest{
		IndexerID: "one", Title: "Search", MediaType: "movie", acquisitionScope: "search",
	}, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := history.finishAcquisition(ctx, id, "provider_search", AddResult{}, true, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := history.db.QueryRow(`SELECT COUNT(*) FROM indexer_stats_attempts`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("search created %d acquisition attempts", count)
	}
}
