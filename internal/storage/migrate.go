package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"sort"

	"github.com/pressly/goose/v3"
)

//go:embed migrations/sqlite/*.sql migrations/postgres/*.sql migrations/common/*.sql
var embeddedMigrations embed.FS

// migrationFS exposes an engine's migrations and the shared migrations to goose.
type migrationFS struct {
	engine fs.FS
	common fs.FS
}

func (m migrationFS) Open(name string) (fs.File, error) {
	file, err := m.common.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return m.engine.Open(name)
	}
	return file, err
}

func (m migrationFS) Glob(pattern string) ([]string, error) {
	var matches []string
	seen := make(map[string]bool)
	for _, source := range []fs.FS{m.engine, m.common} {
		found, err := fs.Glob(source, pattern)
		if err != nil {
			return nil, err
		}
		for _, name := range found {
			if seen[name] {
				return nil, fmt.Errorf("storage: duplicate migration file %q", name)
			}
			seen[name] = true
			matches = append(matches, name)
		}
	}
	sort.Strings(matches)
	return matches, nil
}

// migrationsFor returns the engine-specific and shared embedded migrations.
func migrationsFor(engine Engine) (fs.FS, string, error) {
	common, err := fs.Sub(embeddedMigrations, "migrations/common")
	if err != nil {
		return nil, "", err
	}
	var dir, dialect string
	switch engine {
	case EngineSQLite:
		dir, dialect = "sqlite", "sqlite3"
	case EnginePostgres:
		dir, dialect = "postgres", "postgres"
	default:
		return nil, "", fmt.Errorf("storage: unknown engine %q", engine)
	}
	specific, err := fs.Sub(embeddedMigrations, path.Join("migrations", dir))
	if err != nil {
		return nil, "", err
	}
	return migrationFS{engine: specific, common: common}, dialect, nil
}

// runMigrations applies every pending migration for engine against db. It
// is idempotent: re-running with no pending migrations is a no-op.
func runMigrations(ctx context.Context, db *sql.DB, engine Engine, logger *slog.Logger) error {
	sub, dialect, err := migrationsFor(engine)
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(
		goose.Dialect(dialect),
		db,
		sub,
		goose.WithLogger(gooseSlogLogger{logger: logger}),
	)
	if err != nil {
		return fmt.Errorf("storage: goose provider: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("storage: migrate up: %w", err)
	}
	logger.Info("migrations applied", "engine", string(engine), "count", len(results))
	return nil
}

// gooseSlogLogger adapts *slog.Logger to goose.Logger.
type gooseSlogLogger struct {
	logger *slog.Logger
}

func (g gooseSlogLogger) Printf(format string, v ...interface{}) {
	g.logger.Info(fmt.Sprintf(format, v...))
}

func (g gooseSlogLogger) Fatalf(format string, v ...interface{}) {
	g.logger.Error(fmt.Sprintf(format, v...))
}
