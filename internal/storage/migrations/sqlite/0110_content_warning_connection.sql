-- +goose Up
INSERT INTO connections
    (id, name, provider, enabled, settings, notify_on_import, created_at, updated_at)
SELECT
    'does-the-dog-die-migrated',
    'DoesTheDogDie',
    'doesthedogdie',
    TRUE,
    json_object('api_key', api_key),
    FALSE,
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now'),
    strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
FROM content_warning_settings
WHERE id = 1 AND api_key <> ''
ON CONFLICT(id) DO NOTHING;

DROP TABLE content_warning_settings;

-- +goose Down
CREATE TABLE content_warning_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    api_key TEXT NOT NULL DEFAULT ''
);

INSERT INTO content_warning_settings (id, api_key)
SELECT 1, json_extract(settings, '$.api_key')
FROM connections
WHERE id = 'does-the-dog-die-migrated'
  AND provider = 'doesthedogdie'
  AND json_extract(settings, '$.api_key') <> '';

DELETE FROM connections WHERE id = 'does-the-dog-die-migrated';
