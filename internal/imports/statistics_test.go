package imports

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ebenderooock/loom/internal/downloads"
	"github.com/ebenderooock/loom/internal/indexerstats"
)

func TestImportStatisticsNeverBlameIndexerForChecksOrApplicationErrors(t *testing.T) {
	p, _, _, _ := newMusicTransferPipeline(t, ImportModeCopy, false)
	ctx := context.Background()
	stats, err := indexerstats.New(ctx, p.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.statistics = stats
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO download_history
		(id,download_id,client_id,title,category,status,completed_at,acquisition_key)
		VALUES ('attempt','download','client','Release','music','acquired','2026-12-01','attempt')`); err != nil {
		t.Fatal(err)
	}
	if err := stats.Admit(ctx, tx, "attempt", "provider", "music", "client", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := stats.Submit(ctx, tx, "attempt", "download", "client", false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	event := &downloads.DownloadCompletedEvent{ClientID: "client", DownloadID: "download"}
	for _, tt := range []struct {
		name           string
		paths          []string
		err            error
		outcome, cause string
	}{
		{"policy", nil, ErrNoMatch, "failed", "policy"},
		{"permission", nil, os.ErrPermission, "failed", "application"},
		{"unverified corruption", nil, errors.New("invalid archive"), "failed", "unknown"},
		{"partial pack", []string{"episode-1"}, errors.New("episode-2 failed"), "partial", "unknown"},
		{"review", nil, errImportPendingReview, "review", "policy"},
		{"all skipped", nil, nil, "failed", "policy"},
		{"recovered", []string{"episode-1", "episode-2"}, nil, "success", "none"},
		{"late failure cannot undo recovery", nil, ErrNoMatch, "success", "none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p.observeImport(ctx, event, tt.paths, tt.err)
			var outcome, cause string
			if err := p.db.QueryRow(`SELECT import_state,responsibility FROM indexer_stats_attempts WHERE id='attempt'`).Scan(&outcome, &cause); err != nil {
				t.Fatal(err)
			}
			if outcome != tt.outcome || cause != tt.cause {
				t.Fatalf("outcome=%s cause=%s, want %s/%s", outcome, cause, tt.outcome, tt.cause)
			}
		})
	}
}
