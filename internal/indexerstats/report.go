package indexerstats

import (
	"context"
	"errors"
	"sort"
	"time"
)

// Rate carries its sample counts and is null when no denominator exists.
type Rate struct {
	Value       *float64 `json:"value"`
	Numerator   int64    `json:"numerator"`
	Denominator int64    `json:"denominator"`
}

func ratio(n, d int64) Rate {
	r := Rate{Numerator: n, Denominator: d}
	if d > 0 {
		value := float64(n) / float64(d)
		r.Value = &value
	}
	return r
}

// SearchCounts summarizes logical search outcomes and usable result yield.
type SearchCounts struct {
	Successful int64 `json:"successful"`
	Failed     int64 `json:"failed"`
	Cancelled  int64 `json:"cancelled"`
	Skipped    int64 `json:"skipped"`
	Raw        int64 `json:"raw_results"`
	Usable     int64 `json:"usable_results"`
	Empty      int64 `json:"empty"`
	ResponseMS int64 `json:"response_ms"`
	Samples    int64 `json:"response_samples"`
	Yield      Rate  `json:"yield"`
}

// MatchingCounts reports actual identity and quality evaluations.
type MatchingCounts struct {
	Identity Rate             `json:"identity"`
	Quality  Rate             `json:"quality"`
	Reasons  map[string]int64 `json:"reasons"`
}

// AcquisitionCounts summarizes outcomes of attempts admitted in the period.
type AcquisitionCounts struct {
	Attempts         int64            `json:"attempts"`
	Queued           int64            `json:"queued"`
	Pending          int64            `json:"pending_submissions"`
	SubmissionErrors map[string]int64 `json:"submission_errors"`
	Downloads        map[string]int64 `json:"downloads"`
	Completion       Rate             `json:"completion"`
	Imports          ImportCounts     `json:"imports"`
	ImportReasons    map[string]int64 `json:"import_responsibility"`
	Reliability      Rate             `json:"import_reliability"`
}

// Row contains one indexer's effectiveness statistics.
type Row struct {
	IndexerID   string            `json:"indexer_id"`
	IndexerName string            `json:"indexer_name"`
	Configured  bool              `json:"configured"`
	Enabled     bool              `json:"enabled"`
	Search      SearchCounts      `json:"search"`
	Matching    MatchingCounts    `json:"matching"`
	Acquisition AcquisitionCounts `json:"acquisition"`
}

// NewRow initializes an indexer row with empty outcome maps.
func NewRow(id, name string) Row {
	return Row{
		IndexerID: id, IndexerName: name,
		Matching: MatchingCounts{Reasons: map[string]int64{}},
		Acquisition: AcquisitionCounts{
			SubmissionErrors: map[string]int64{}, Downloads: map[string]int64{}, ImportReasons: map[string]int64{},
		},
	}
}

// Report describes the reporting window, coverage, and per-indexer results.
type Report struct {
	From          time.Time  `json:"from"`
	To            time.Time  `json:"to"`
	TrackingSince time.Time  `json:"tracking_since"`
	Complete      bool       `json:"complete"`
	LastGap       *time.Time `json:"last_collection_gap,omitempty"`
	Version       int        `json:"definition_version"`
	MediaType     string     `json:"media_type"`
	Data          []Row      `json:"data"`
}

// Report aggregates in SQL so request memory is proportional to indexers, not
// the number of searches. Acquisition figures use admission-time cohorts.
func (s *Store) Report(ctx context.Context, days int, mediaType string) (*Report, error) {
	if days != 7 && days != 30 && days != 90 {
		return nil, errors.New("days must be 7, 30, or 90")
	}
	if mediaType != "" && mediaType != "movie" && mediaType != "tv" && mediaType != "music" && mediaType != "other" {
		return nil, errors.New("media_type must be movie, tv, music, or other")
	}
	now := s.now().UTC().Truncate(time.Second)
	r := &Report{From: now.Add(-time.Duration(days) * 24 * time.Hour), To: now, Complete: true, Version: 1, MediaType: mediaType, Data: []Row{}}
	var start, gap int64
	if err := s.db.QueryRowContext(ctx, `SELECT started_at,gap_at FROM indexer_stats_meta WHERE id=1`).Scan(&start, &gap); err != nil {
		return nil, err
	}
	r.TrackingSince = time.Unix(start, 0).UTC()
	if pending := s.gap.Load(); pending > gap {
		if _, err := s.db.ExecContext(ctx, `UPDATE indexer_stats_meta SET gap_at=$1 WHERE id=1 AND gap_at<$1`, pending); err != nil {
			return nil, err
		}
		gap = pending
	}
	if gap >= r.From.Unix() {
		r.Complete = false
		at := time.Unix(gap, 0).UTC()
		r.LastGap = &at
	}
	byID := map[string]*Row{}
	get := func(id string) *Row {
		if row := byID[id]; row != nil {
			return row
		}
		row := NewRow(id, id)
		byID[id] = &row
		return &row
	}
	rows, err := s.db.QueryContext(ctx, `SELECT indexer_id,status,COUNT(*),SUM(raw_results),SUM(usable_results),
		SUM(CASE WHEN status='ok' AND usable_results=0 THEN 1 ELSE 0 END),SUM(response_ms)
		FROM indexer_stats_searches WHERE observed_at >= $1 AND observed_at < $2 AND ($3='' OR media_type=$3)
		GROUP BY indexer_id,status`, r.From.Unix(), r.To.Unix(), mediaType)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, status string
		var count, raw, usable, empty, ms int64
		if err := rows.Scan(&id, &status, &count, &raw, &usable, &empty, &ms); err != nil {
			_ = rows.Close()
			return nil, err
		}
		v := &get(id).Search
		switch status {
		case "ok":
			v.Successful += count
			v.Raw += raw
			v.Usable += usable
			v.Empty += empty
		case "cancelled":
			v.Cancelled += count
		case "skipped":
			v.Skipped += count
		default:
			v.Failed += count
		}
		if status != "skipped" {
			v.ResponseMS += ms
			v.Samples += count
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT s.indexer_id,r.identity_state,r.quality_state,r.reason,COUNT(*)
		FROM indexer_stats_results r JOIN indexer_stats_searches s ON s.id=r.search_id
		WHERE r.evaluated_at >= $1 AND r.evaluated_at < $2 AND ($3='' OR r.media_type=$3)
		GROUP BY s.indexer_id,r.identity_state,r.quality_state,r.reason`, r.From.Unix(), r.To.Unix(), mediaType)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, reason string
		var identity, quality Stage
		var count int64
		if err := rows.Scan(&id, &identity, &quality, &reason, &count); err != nil {
			_ = rows.Close()
			return nil, err
		}
		v := &get(id).Matching
		if identity != NotEvaluated {
			v.Identity.Denominator += count
			if identity == Passed {
				v.Identity.Numerator += count
			}
		}
		if quality != NotEvaluated {
			v.Quality.Denominator += count
			if quality == Passed {
				v.Quality.Numerator += count
			}
		}
		if reason != "" {
			v.Reasons[reason] += count
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT indexer_id,submission,download_state,import_state,responsibility,COUNT(*)
		FROM indexer_stats_attempts WHERE admitted_at >= $1 AND admitted_at < $2 AND ($3='' OR media_type=$3)
		GROUP BY indexer_id,submission,download_state,import_state,responsibility`, r.From.Unix(), r.To.Unix(), mediaType)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, submission, download, outcome, responsibility string
		var count int64
		if err := rows.Scan(&id, &submission, &download, &outcome, &responsibility, &count); err != nil {
			_ = rows.Close()
			return nil, err
		}
		v := &get(id).Acquisition
		v.Attempts += count
		switch submission {
		case "queued":
			v.Queued += count
			v.Downloads[download] += count
		case "pending":
			v.Pending += count
		default:
			v.SubmissionErrors[submission] += count
		}
		if download == "completed" {
			switch ImportOutcome(outcome) {
			case ImportSuccess:
				v.Imports.Successful += count
			case ImportReview:
				v.Imports.Review += count
			case ImportFailed, ImportPartial:
				if ImportOutcome(outcome) == ImportPartial {
					v.Imports.Partial += count
				}
				if Responsibility(responsibility) == ResponsibilityIndexer {
					v.Imports.Confirmed += count
				} else {
					v.Imports.Neutral += count
				}
				v.ImportReasons[responsibility] += count
			default:
				v.Imports.Pending += count
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	// Last-known names survive configuration deletion without storing secrets.
	rows, err = s.db.QueryContext(ctx, `SELECT s.indexer_id,s.indexer_name FROM indexer_stats_searches s
		WHERE s.observed_at=(SELECT MAX(n.observed_at) FROM indexer_stats_searches n WHERE n.indexer_id=s.indexer_id)`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if row := byID[id]; row != nil {
			row.IndexerName = name
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for _, row := range byID {
		row.Search.Yield = ratio(row.Search.Usable, row.Search.Successful)
		row.Matching.Identity = ratio(row.Matching.Identity.Numerator, row.Matching.Identity.Denominator)
		row.Matching.Quality = ratio(row.Matching.Quality.Numerator, row.Matching.Quality.Denominator)
		v := &row.Acquisition
		v.Completion = ratio(v.Downloads["completed"], v.Downloads["completed"]+v.Downloads["failed"])
		v.Reliability = ratio(v.Imports.Successful, v.Imports.Successful+v.Imports.Confirmed)
		r.Data = append(r.Data, *row)
	}
	sort.Slice(r.Data, func(i, j int) bool { return r.Data[i].IndexerID < r.Data[j].IndexerID })
	return r, nil
}
