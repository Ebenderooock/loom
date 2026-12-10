-- +goose Up
-- Earlier prereleases recorded playlist credentials at version 109. They skip
-- the statistics migration now using that version; recover it without
-- renumbering any more migrations or replacing existing statistics.
CREATE TABLE IF NOT EXISTS indexer_stats_meta (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    started_at BIGINT NOT NULL,
    gap_at BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS indexer_stats_searches (
    id TEXT PRIMARY KEY,
    indexer_id TEXT NOT NULL,
    indexer_name TEXT NOT NULL,
    media_type TEXT NOT NULL,
    observed_at BIGINT NOT NULL,
    status TEXT NOT NULL,
    raw_results BIGINT NOT NULL,
    usable_results BIGINT NOT NULL,
    response_ms BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_indexer_stats_search_time ON indexer_stats_searches(observed_at);
CREATE INDEX IF NOT EXISTS idx_indexer_stats_search_name ON indexer_stats_searches(indexer_id, observed_at);
CREATE TABLE IF NOT EXISTS indexer_stats_results (
    id TEXT PRIMARY KEY,
    search_id TEXT NOT NULL REFERENCES indexer_stats_searches(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    evaluated_at BIGINT NOT NULL DEFAULT 0,
    media_type TEXT NOT NULL DEFAULT '',
    identity_state INTEGER NOT NULL DEFAULT 0,
    quality_state INTEGER NOT NULL DEFAULT 0,
    reason TEXT NOT NULL DEFAULT '',
    UNIQUE(search_id, fingerprint)
);
CREATE TABLE IF NOT EXISTS indexer_stats_attempts (
    id TEXT PRIMARY KEY,
    indexer_id TEXT NOT NULL,
    media_type TEXT NOT NULL,
    admitted_at BIGINT NOT NULL,
    client_id TEXT NOT NULL,
    download_id TEXT NOT NULL DEFAULT '',
    submission TEXT NOT NULL DEFAULT 'pending',
    download_state TEXT NOT NULL DEFAULT 'pending',
    import_state TEXT NOT NULL DEFAULT 'pending',
    responsibility TEXT NOT NULL DEFAULT 'unknown',
    discrepancy TEXT NOT NULL DEFAULT '',
    verification_source TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_indexer_stats_attempt_time ON indexer_stats_attempts(admitted_at);
CREATE INDEX IF NOT EXISTS idx_indexer_stats_download ON indexer_stats_attempts(client_id, download_id);

-- +goose Down
-- Recovery must not remove statistics owned by an earlier migration/history.
SELECT 1;
