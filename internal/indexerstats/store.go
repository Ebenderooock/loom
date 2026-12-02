package indexerstats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Retention bounds the age of statistics observations.
const Retention = 90 * 24 * time.Hour

// Stage is recorded only when the corresponding domain check actually ran.
type Stage int

// Evaluation stages distinguish omitted checks from passes and rejections.
const (
	NotEvaluated Stage = iota
	Passed
	Rejected
)

// Store persists bounded indexer observations and their collection coverage.
type Store struct {
	db     *sql.DB
	logger *slog.Logger
	now    func() time.Time
	gap    atomic.Int64
}

// New initializes a collector and preserves the original tracking start.
func New(ctx context.Context, db *sql.DB, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Store{db: db, logger: logger, now: time.Now}
	_, err := db.ExecContext(ctx, `INSERT INTO indexer_stats_meta (id, started_at) VALUES (1,$1) ON CONFLICT(id) DO NOTHING`, s.now().Unix())
	if err != nil {
		return nil, fmt.Errorf("initialize indexer statistics: %w", err)
	}
	return s, nil
}

// Warn makes collection failures visible without repeating acquisition side effects.
func (s *Store) Warn(ctx context.Context, err error) {
	if s == nil || err == nil {
		return
	}
	s.logger.Error("indexer statistics collection incomplete", "error", err)
	at := s.now().Unix()
	s.gap.Store(at)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if _, saveErr := s.db.ExecContext(ctx, `UPDATE indexer_stats_meta SET gap_at = $1 WHERE id = 1`, at); saveErr != nil {
		s.logger.Error("persist indexer statistics collection gap", "error", saveErr)
	}
}

// Search describes one logical per-provider search observation.
type Search struct {
	IndexerID, IndexerName, MediaType, Status string
	At                                        time.Time
	Raw, Usable                               int
	ResponseMS                                int64
}

// RecordSearch persists one logical provider call and opaque result receipts.
// Only hashes of evaluation inputs are stored, never result links or payloads.
func (s *Store) RecordSearch(ctx context.Context, v Search, fingerprints []string) ([]string, error) {
	if v.At.IsZero() {
		v.At = s.now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	id := uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO indexer_stats_searches
		(id,indexer_id,indexer_name,media_type,observed_at,status,raw_results,usable_results,response_ms)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, v.IndexerID, v.IndexerName, media(v.MediaType),
		v.At.Unix(), v.Status, v.Raw, v.Usable, v.ResponseMS)
	if err != nil {
		return nil, err
	}
	tokens := make([]string, len(fingerprints))
	seen := make(map[string]string)
	for i, hash := range fingerprints {
		token := seen[hash]
		if token == "" {
			token = uuid.NewString()
			if _, err := tx.ExecContext(ctx, `INSERT INTO indexer_stats_results (id,search_id,fingerprint) VALUES ($1,$2,$3)`,
				token, id, hash); err != nil {
				return nil, err
			}
			seen[hash] = token
		}
		tokens[i] = token
	}
	return tokens, tx.Commit()
}

// Evaluate consumes a real server receipt once. Changing result inputs, previewing
// another profile, or replaying an Evaluate request cannot inflate observations.
func (s *Store) Evaluate(ctx context.Context, tokens []string, fingerprint, mediaType string, identity, quality Stage, reason string) error {
	if identity == NotEvaluated && quality == NotEvaluated {
		return nil
	}
	for _, token := range tokens {
		_, err := s.db.ExecContext(ctx, `UPDATE indexer_stats_results
			SET evaluated_at=$1,media_type=$2,identity_state=$3,quality_state=$4,reason=$5
			WHERE id=$6 AND fingerprint=$7 AND evaluated_at=0
			AND search_id IN (SELECT id FROM indexer_stats_searches WHERE observed_at >= $8)`,
			s.now().Unix(), media(mediaType), identity, quality, boundedReason(reason), token, fingerprint, s.now().Add(-Retention).Unix())
		if err != nil {
			return err
		}
	}
	return nil
}

// Admit is called in the same transaction as the operational admission.
func (s *Store) Admit(ctx context.Context, tx *sql.Tx, id, indexerID, mediaType, clientID string, at time.Time) error {
	if indexerID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO indexer_stats_attempts
		(id,indexer_id,media_type,admitted_at,client_id) VALUES ($1,$2,$3,$4,$5)`,
		id, indexerID, media(mediaType), at.Unix(), clientID)
	return err
}

// Submit is atomic with the operational acquisition outcome.
func (s *Store) Submit(ctx context.Context, tx *sql.Tx, id, downloadID, stage string, failed bool) error {
	state, downloadState := "queued", "pending"
	if failed {
		state, downloadState = stage, "not_queued"
	}
	_, err := tx.ExecContext(ctx, `UPDATE indexer_stats_attempts SET download_id=$1,submission=$2,download_state=$3 WHERE id=$4`,
		downloadID, state, downloadState, id)
	if err == nil && !failed && downloadID != "" {
		_, err = tx.ExecContext(ctx, `UPDATE indexer_stats_attempts SET download_state='unknown'
			WHERE id=$1 AND (SELECT COUNT(*) FROM download_history h
			WHERE h.client_id=indexer_stats_attempts.client_id AND h.download_id=$2 AND h.acquisition_key <> '') > 1`,
			id, downloadID)
	}
	return err
}

// FindAttempt refuses ambiguous reused client IDs, including pre-rollout
// acquisitions. Never guess provider attribution from titles or newest rows.
func (s *Store) FindAttempt(ctx context.Context, clientID, downloadID string) (string, error) {
	if clientID == "" || downloadID == "" {
		return "", nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT a.id FROM indexer_stats_attempts a
		WHERE a.client_id=$1 AND a.download_id=$2 AND a.submission='queued' AND a.admitted_at >= $3
		AND (SELECT COUNT(*) FROM download_history h WHERE h.client_id=$1 AND h.download_id=$2 AND h.acquisition_key <> '')=1`,
		clientID, downloadID, s.now().Add(-Retention).Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Download updates an unambiguously attributed download's latest outcome.
func (s *Store) Download(ctx context.Context, clientID, downloadID, state string) error {
	switch state {
	case "completed", "failed", "cancelled", "abandoned":
	default:
		return fmt.Errorf("invalid statistics download state %q", state)
	}
	id, err := s.FindAttempt(ctx, clientID, downloadID)
	if err != nil || id == "" {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE indexer_stats_attempts SET download_state=$1
		WHERE id=$2 AND (download_state='pending' OR ($1='completed' AND download_state='failed'))`, state, id)
	return err
}

// Import updates the latest per-download result, independently of fault. A
// successful recovery replaces a neutral/partial failure; replay cannot undo success.
func (s *Store) Import(ctx context.Context, id string, outcome ImportOutcome, neutral Responsibility, evidence Evidence) error {
	if id == "" {
		return nil
	}
	switch outcome {
	case ImportPending, ImportReview, ImportPartial, ImportSuccess, ImportFailed:
	default:
		return fmt.Errorf("invalid statistics import outcome %q", outcome)
	}
	responsibility := ClassifyResponsibility(outcome, neutral, evidence)
	discrepancy, source := "", ""
	if responsibility == ResponsibilityIndexer {
		discrepancy, source = string(evidence.Discrepancy), string(evidence.Source)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE indexer_stats_attempts
		SET import_state=$1,responsibility=$2,discrepancy=$3,verification_source=$4
		WHERE id=$5 AND import_state <> 'success' AND admitted_at >= $6`,
		outcome, responsibility, discrepancy, source, id, s.now().Add(-Retention).Unix())
	return err
}

// Prune removes statistics older than Retention without deleting operational history.
func (s *Store) Prune(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := s.now().Add(-Retention).Unix()
	for _, query := range []string{
		`DELETE FROM indexer_stats_results WHERE search_id IN (SELECT id FROM indexer_stats_searches WHERE observed_at < $1)`,
		`DELETE FROM indexer_stats_searches WHERE observed_at < $1`,
		`DELETE FROM indexer_stats_attempts WHERE admitted_at < $1`,
	} {
		if _, err := tx.ExecContext(ctx, query, cutoff); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func media(value string) string {
	switch value {
	case "movie":
		return "movie"
	case "tv", "series", "episode":
		return "tv"
	case "music":
		return "music"
	default:
		return "other"
	}
}

func boundedReason(value string) string {
	switch value {
	case "", "title_mismatch", "year_mismatch", "season_mismatch", "episode_mismatch",
		"wrong_year", "wrong_embedded_id", "ambiguous_pack", "unverifiable_title", "identity_unverified",
		"not_a_season_pack", "wrong_season", "wrong_episode",
		"quality_not_allowed", "unknown_quality", "quality_cutoff_met", "upgrade_not_allowed",
		"not_an_upgrade", "existing_quality_unknown", "zero_seeders", "below_min_size",
		"above_max_size", "below_min_format_score", "blocklisted", "identity_mismatch":
		return value
	default:
		return "other"
	}
}
