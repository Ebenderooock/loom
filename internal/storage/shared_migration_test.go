package storage

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"

	"github.com/ebenderooock/loom/internal/kernel/config"
)

func TestSharedMigrationsAvailableForBothEngines(t *testing.T) {
	for _, engine := range []Engine{EngineSQLite, EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			migrations, _, err := migrationsFor(engine)
			if err != nil {
				t.Fatal(err)
			}
			matches, err := fs.Glob(migrations, "*.sql")
			if err != nil {
				t.Fatal(err)
			}
			var shared, specific int
			for _, name := range matches {
				switch name {
				case "0109_indexer_statistics.sql":
					shared++
				case "0001_init.sql":
					specific++
				}
			}
			if shared != 1 {
				t.Fatalf("shared migration appears %d times", shared)
			}
			// Check an engine-specific file as well as the shared migration.
			if specific != 1 {
				t.Fatalf("engine-specific migration appears %d times", specific)
			}
			if _, err := fs.ReadFile(migrations, "0109_indexer_statistics.sql"); err != nil {
				t.Fatal(err)
			}
			if _, err := fs.ReadFile(migrations, "0001_init.sql"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSharedMigrationRejectsDuplicateNames(t *testing.T) {
	files := fstest.MapFS{"0109_test.sql": &fstest.MapFile{Data: []byte("-- +goose Up")}}
	_, err := fs.Glob(migrationFS{engine: files, common: files}, "*.sql")
	if err == nil || !strings.Contains(err.Error(), "duplicate migration file") {
		t.Fatalf("duplicate file error = %v", err)
	}
}

func TestSharedIndexerMigrationUpgradeAndRollback(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := openSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "migration.db")}, logger)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })
	migrations, dialect, err := migrationsFor(EngineSQLite)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.Dialect(dialect), db.DB(), migrations)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 108); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := provider.UpTo(ctx, 109); err != nil {
			t.Fatalf("apply migration: %v", err)
		}
		if _, err := db.DB().ExecContext(ctx, `INSERT INTO indexer_stats_meta (id, started_at) VALUES (1, 123)`); err != nil {
			t.Fatalf("insert statistics: %v", err)
		}
		if _, err := provider.Down(ctx); err != nil {
			t.Fatalf("rollback migration: %v", err)
		}
		var count int
		if err := db.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name LIKE 'indexer_stats_%'`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("statistics tables after rollback: count=%d err=%v", count, err)
		}
	}
}

func TestPlaylistMigrationRejectsIncompatibleRestoredSchema(t *testing.T) {
	for _, schema := range []string{
		`CREATE TABLE playlist_import_credentials (provider TEXT PRIMARY KEY)`,
		`CREATE TABLE playlist_import_credentials (provider TEXT, ciphertext TEXT NOT NULL, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	} {
		t.Run(schema, func(t *testing.T) {
			ctx := context.Background()
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			db, err := openSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "incompatible.db")}, logger)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if _, err := db.DB().ExecContext(ctx, schema); err != nil {
				t.Fatal(err)
			}
			if err := runMigrations(ctx, db.DB(), EngineSQLite, logger); err == nil || !strings.Contains(err.Error(), "version:110") {
				t.Fatalf("incompatible restored credentials were accepted: %v", err)
			}
			var version int
			if err := db.DB().QueryRowContext(ctx, `SELECT MAX(version_id) FROM goose_db_version WHERE is_applied = 1`).Scan(&version); err != nil || version != 109 {
				t.Fatalf("failed migration advanced the database: %d, %v", version, err)
			}
		})
	}
}

func TestPlaylistMigrationHistoryRecovery(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		name := "current indexer statistics at 109"
		if legacy {
			name = "restored playlist credentials at 109"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			db, err := openSQLite(ctx, config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "restore.db")}, logger)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			migrations, dialect, err := migrationsFor(EngineSQLite)
			if err != nil {
				t.Fatal(err)
			}
			provider, err := goose.NewProvider(goose.Dialect(dialect), db.DB(), migrations)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := provider.UpTo(ctx, 108); err != nil {
				t.Fatal(err)
			}
			if legacy {
				old := fstest.MapFS{
					"0109_playlist_import_credentials.sql": &fstest.MapFile{Data: []byte(
						"-- +goose Up\nCREATE TABLE playlist_import_credentials (\n" +
							"provider TEXT PRIMARY KEY,\nciphertext TEXT NOT NULL,\n" +
							"updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP\n);\n" +
							"-- +goose Down\nDROP TABLE playlist_import_credentials;\n")},
				}
				oldProvider, err := goose.NewProvider(goose.Dialect(dialect), db.DB(), old)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := oldProvider.Up(ctx); err != nil {
					t.Fatal(err)
				}
				if _, err := db.DB().ExecContext(ctx, `INSERT INTO playlist_import_credentials
						(provider, ciphertext) VALUES ('spotify', 'retained-encrypted-payload')`); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := provider.UpTo(ctx, 109); err != nil {
					t.Fatal(err)
				}
				if _, err := db.DB().ExecContext(ctx, `INSERT INTO indexer_stats_meta (id, started_at) VALUES (1, 42)`); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				if err := runMigrations(ctx, db.DB(), EngineSQLite, logger); err != nil {
					t.Fatalf("recover migration history: %v", err)
				}
				if legacy {
					var ciphertext string
					if err := db.DB().QueryRowContext(ctx, `SELECT ciphertext FROM playlist_import_credentials WHERE provider = 'spotify'`).Scan(&ciphertext); err != nil || ciphertext != "retained-encrypted-payload" {
						t.Fatalf("restored credentials changed: %q, %v", ciphertext, err)
					}
				} else {
					var startedAt int
					if err := db.DB().QueryRowContext(ctx, `SELECT started_at FROM indexer_stats_meta WHERE id = 1`).Scan(&startedAt); err != nil || startedAt != 42 {
						t.Fatalf("existing statistics changed: %d, %v", startedAt, err)
					}
				}
				for _, table := range []string{"indexer_stats_meta", "indexer_stats_searches", "indexer_stats_results", "indexer_stats_attempts"} {
					var count int
					if err := db.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil || count != 1 {
						t.Fatalf("missing recovered table %s: %d, %v", table, count, err)
					}
				}
			}
		})
	}
}
