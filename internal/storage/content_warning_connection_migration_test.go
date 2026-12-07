package storage

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ebenderooock/loom/internal/kernel/config"
)

func TestContentWarningKeyMigratesToConnectConnection(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := openSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "warnings.db")}, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	migrations, dialect, err := migrationsFor(EngineSQLite)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(
		goose.Dialect(dialect),
		db.DB(),
		migrations,
		goose.WithLogger(gooseSlogLogger{logger: logger}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 108); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().ExecContext(ctx,
		`INSERT INTO content_warning_settings (id, api_key) VALUES (1, ?)`,
		`key"with\json`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 110); err != nil {
		t.Fatal(err)
	}

	var id, name, providerType, settings string
	var enabled, notifyOnImport bool
	if err := db.DB().QueryRowContext(ctx, `SELECT id, name, provider, settings, enabled, notify_on_import
		FROM connections WHERE provider = 'doesthedogdie'`).Scan(
		&id, &name, &providerType, &settings, &enabled, &notifyOnImport); err != nil {
		t.Fatal(err)
	}
	if id != "does-the-dog-die-migrated" ||
		name != "DoesTheDogDie" ||
		providerType != "doesthedogdie" ||
		settings != `{"api_key":"key\"with\\json"}` ||
		!enabled ||
		notifyOnImport {
		t.Fatalf("migrated connection = %q %q %q %q enabled=%v notify=%v",
			id, name, providerType, settings, enabled, notifyOnImport)
	}
	var oldSettingsTable int
	if err := db.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'content_warning_settings'`,
	).Scan(&oldSettingsTable); err != nil {
		t.Fatal(err)
	}
	if oldSettingsTable != 0 {
		t.Fatalf("legacy settings table still exists")
	}
}
