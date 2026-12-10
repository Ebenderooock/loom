-- +goose Up
-- Spotify credentials are stored as an authenticated-encryption payload. The
-- application refuses to save them unless an externally configured key exists.
-- Earlier prerelease builds created this table as migration 109.
CREATE TABLE IF NOT EXISTS playlist_import_credentials (
    provider TEXT PRIMARY KEY,
    ciphertext TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- Validate the required columns and conflict key without changing restored rows.
INSERT INTO playlist_import_credentials (provider, ciphertext, updated_at)
SELECT 'spotify', '', CURRENT_TIMESTAMP WHERE 1 = 0
ON CONFLICT(provider) DO NOTHING;

-- +goose Down
DROP TABLE playlist_import_credentials;
