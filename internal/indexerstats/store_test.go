package indexerstats

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebenderooock/loom/internal/kernel/config"
	"github.com/ebenderooock/loom/internal/storage"
)

func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := storage.Open(ctx, config.StorageConfig{Engine: "sqlite", SQLite: config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "stats.db")}}, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, db.DB(), logger)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, db.DB()
}

func TestSearchReceiptsAndReporting(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	at := s.now().Add(-time.Hour)
	tokens, err := s.RecordSearch(ctx, Search{IndexerID: "one", IndexerName: "Original name", MediaType: "movie", Status: "ok", At: at, Raw: 4, Usable: 3, ResponseMS: 120}, []string{"same", "same", "other"})
	if err != nil {
		t.Fatal(err)
	}
	if tokens[0] != tokens[1] {
		t.Fatal("duplicate provider results received multiple receipts")
	}
	for i := 0; i < 2; i++ {
		if err := s.Evaluate(ctx, tokens[:2], "tampered", "movie", Passed, Passed, ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return at.Add(time.Minute) }
	if err := s.Evaluate(ctx, tokens[:2], "same", "movie", Passed, Rejected, "quality_not_allowed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Evaluate(ctx, tokens[:2], "same", "movie", Passed, Passed, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Evaluate(ctx, tokens[2:], "other", "movie", Rejected, NotEvaluated, "title_mismatch"); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return at.Add(time.Hour) }
	// Reopening the collector preserves observations and does not backfill.
	restarted, err := New(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	restarted.now = s.now
	report, err := restarted.Report(ctx, 30, "movie")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Data) != 1 {
		t.Fatalf("rows: %+v", report.Data)
	}
	row := report.Data[0]
	if row.Search.Raw != 4 || row.Search.Usable != 3 || row.Search.Yield.Value == nil || *row.Search.Yield.Value != 3 {
		t.Fatalf("yield: %+v", row.Search)
	}
	if row.Matching.Identity.Numerator != 1 || row.Matching.Identity.Denominator != 2 || row.Matching.Quality.Numerator != 0 || row.Matching.Quality.Denominator != 1 {
		t.Fatalf("evaluations inflated or unevaluated quality counted: %+v", row.Matching)
	}
	if row.Acquisition.Reliability.Value != nil {
		t.Fatal("no import observations must be unavailable")
	}
}

func addAttempt(t *testing.T, s *Store, db *sql.DB, id, download string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO download_history
		(id,download_id,client_id,title,category,status,completed_at,acquisition_key)
		VALUES ($1,$2,'client','Release','movie','acquired','2026-12-01',$1)`, id, download); err != nil {
		t.Fatal(err)
	}
	if err := s.Admit(ctx, tx, id, "one", "movie", "client", at); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(ctx, tx, id, download, "client", false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleNeutralityRecoveryAndReplay(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	addAttempt(t, s, db, "attempt", "download", s.now().Add(-time.Hour))
	for i := 0; i < 3; i++ {
		if err := s.Download(ctx, "client", "download", "completed"); err != nil {
			t.Fatal(err)
		}
	}
	for _, responsibility := range []Responsibility{ResponsibilityApplication, ResponsibilityPolicy, ResponsibilityUnknown} {
		if err := s.Import(ctx, "attempt", ImportFailed, responsibility, Evidence{}); err != nil {
			t.Fatal(err)
		}
		report, err := s.Report(ctx, 30, "")
		if err != nil {
			t.Fatal(err)
		}
		v := report.Data[0].Acquisition
		if v.Downloads["completed"] != 1 || v.Imports.Neutral != 1 || v.Reliability.Value != nil || v.Reliability.Denominator != 0 {
			t.Fatalf("neutral failure affected indexer: %+v", v)
		}
	}
	if err := s.Import(ctx, "attempt", ImportPartial, ResponsibilityUnknown, Evidence{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Import(ctx, "attempt", ImportSuccess, ResponsibilityNone, Evidence{}); err != nil {
		t.Fatal(err)
	}
	// Late replay must not undo either completion or successful recovery.
	if err := s.Download(ctx, "client", "download", "failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Import(ctx, "attempt", ImportFailed, ResponsibilityApplication, Evidence{}); err != nil {
		t.Fatal(err)
	}
	report, err := s.Report(ctx, 30, "")
	if err != nil {
		t.Fatal(err)
	}
	v := report.Data[0].Acquisition
	if v.Imports.Successful != 1 || v.Imports.Neutral != 0 || v.Downloads["completed"] != 1 || v.Reliability.Denominator != 1 || *v.Reliability.Value != 1 {
		t.Fatalf("replay or recovery counted incorrectly: %+v", v)
	}
	// Reused client IDs are ambiguous, not assigned to a guessed attempt.
	addAttempt(t, s, db, "second", "download", s.now().Add(-time.Minute))
	id, err := s.FindAttempt(ctx, "client", "download")
	if err != nil || id != "" {
		t.Fatalf("ambiguous attribution = %q, %v", id, err)
	}
}

func TestConfirmedEvidenceAndCohortRetention(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	addAttempt(t, s, db, "proven", "download", s.now().Add(-8*24*time.Hour))
	if err := s.Download(ctx, "client", "download", "completed"); err != nil {
		t.Fatal(err)
	}
	evidence := Evidence{Discrepancy: DiscrepancyQuality, Source: VerificationContentQuality,
		ProvenanceIntact: true, AdvertisedKnown: true, DeliveredDetected: true, Different: true, DefectCausedOutcome: true}
	if err := s.Import(ctx, "proven", ImportFailed, ResponsibilityUnknown, evidence); err != nil {
		t.Fatal(err)
	}
	recent, err := s.Report(ctx, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(recent.Data) != 0 {
		t.Fatal("late outcome assigned to completion date instead of admission cohort")
	}
	report, err := s.Report(ctx, 30, "movie")
	if err != nil {
		t.Fatal(err)
	}
	if v := report.Data[0].Acquisition; v.Imports.Confirmed != 1 || v.Reliability.Denominator != 1 || *v.Reliability.Value != 0 {
		t.Fatalf("confirmed discrepancy not counted: %+v", v)
	}
	now := s.now().Add(91 * 24 * time.Hour)
	s.now = func() time.Time { return now }
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Download(ctx, "client", "download", "completed"); err != nil {
		t.Fatal(err)
	}
	var operational, projected int
	if err := db.QueryRow(`SELECT COUNT(*) FROM download_history`).Scan(&operational); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM indexer_stats_attempts`).Scan(&projected); err != nil {
		t.Fatal(err)
	}
	if operational != 1 || projected != 0 {
		t.Fatalf("pruning operational=%d projected=%d", operational, projected)
	}
}

func TestReportingBoundariesAndGaps(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	from := s.now().Add(-7 * 24 * time.Hour)
	for _, at := range []time.Time{from.Add(-time.Second), from, s.now()} {
		if _, err := s.RecordSearch(ctx, Search{IndexerID: "one", MediaType: "music", Status: "ok", At: at}, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.Warn(ctx, errorsForTest{})
	report, err := s.Report(ctx, 7, "music")
	if err != nil {
		t.Fatal(err)
	}
	if report.Data[0].Search.Successful != 1 || report.Complete || report.LastGap == nil {
		t.Fatalf("boundary/gap report: %+v", report)
	}
}

type errorsForTest struct{}

func (errorsForTest) Error() string { return "test collection outage" }

func TestCollectionGapPersistsAfterCancellation(t *testing.T) {
	s, db := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Warn(ctx, errorsForTest{})
	var gap int64
	if err := db.QueryRow(`SELECT gap_at FROM indexer_stats_meta WHERE id=1`).Scan(&gap); err != nil {
		t.Fatal(err)
	}
	if gap != s.now().Unix() {
		t.Fatalf("persisted gap = %d, want %d", gap, s.now().Unix())
	}
}

func TestPendingSubmissionIsNotAnError(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.Admit(ctx, tx, "submitting", "one", "movie", "client", s.now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	report, err := s.Report(ctx, 30, "movie")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Data) != 1 {
		t.Fatalf("report: %+v", report)
	}
	v := report.Data[0].Acquisition
	if v.Attempts != 1 || v.Pending != 1 || v.Queued != 0 || len(v.SubmissionErrors) != 0 || v.Completion.Value != nil {
		t.Fatalf("in-flight submission misreported: %+v", v)
	}
}
