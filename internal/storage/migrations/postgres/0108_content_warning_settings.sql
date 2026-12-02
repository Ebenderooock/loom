-- +goose Up
CREATE TABLE content_warning_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    api_key TEXT NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE content_warning_settings;
