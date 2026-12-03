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
