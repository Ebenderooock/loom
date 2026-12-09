-- +goose Up
-- Spotify credentials are stored as an authenticated-encryption payload. The
-- application refuses to save them unless an externally configured key exists.
CREATE TABLE playlist_import_credentials (
    provider TEXT PRIMARY KEY,
    ciphertext TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- +goose Down
DROP TABLE playlist_import_credentials;
