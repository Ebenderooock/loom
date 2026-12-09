-- +goose Up
-- This schema is shared by SQLite and PostgreSQL.
CREATE TABLE indexer_stats_meta (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    started_at BIGINT NOT NULL,
    gap_at BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE indexer_stats_searches (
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
CREATE INDEX idx_indexer_stats_search_time ON indexer_stats_searches(observed_at);
CREATE INDEX idx_indexer_stats_search_name ON indexer_stats_searches(indexer_id, observed_at);
CREATE TABLE indexer_stats_results (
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
CREATE TABLE indexer_stats_attempts (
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
CREATE INDEX idx_indexer_stats_attempt_time ON indexer_stats_attempts(admitted_at);
CREATE INDEX idx_indexer_stats_download ON indexer_stats_attempts(client_id, download_id);

-- +goose Down
DROP TABLE indexer_stats_results;
DROP TABLE indexer_stats_searches;
DROP TABLE indexer_stats_attempts;
DROP TABLE indexer_stats_meta;
