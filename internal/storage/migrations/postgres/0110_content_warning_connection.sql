-- +goose Up
CREATE TABLE IF NOT EXISTS connections (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    enabled BOOLEAN DEFAULT TRUE,
    settings TEXT DEFAULT '{}',
    notify_on_import BOOLEAN DEFAULT TRUE,
    created_at TEXT NOT NULL DEFAULT (to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')),
    updated_at TEXT NOT NULL DEFAULT (to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'))
);

INSERT INTO connections
    (id, name, provider, enabled, settings, notify_on_import, created_at, updated_at)
SELECT
    'does-the-dog-die-migrated',
    'DoesTheDogDie',
    'doesthedogdie',
    TRUE,
    json_build_object('api_key', api_key)::text,
    FALSE,
    to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
    to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
FROM content_warning_settings
WHERE id = 1 AND api_key <> ''
ON CONFLICT (id) DO NOTHING;

DROP TABLE content_warning_settings;

-- +goose Down
CREATE TABLE content_warning_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    api_key TEXT NOT NULL DEFAULT ''
);

INSERT INTO content_warning_settings (id, api_key)
SELECT 1, settings::jsonb ->> 'api_key'
FROM connections
WHERE id = 'does-the-dog-die-migrated'
  AND provider = 'doesthedogdie'
  AND COALESCE(settings::jsonb ->> 'api_key', '') <> '';

DELETE FROM connections WHERE id = 'does-the-dog-die-migrated';
