# Storage

## Dashboard library storage

The dashboard counts each storage volume once, even when Movies, TV and Anime
share a drive. Each volume lists its libraries, free space and total capacity.
The stacked bar shows scanned library file sizes and other disk usage, with a
text legend. Volumes with less than 10% free space show a warning.

Loom identifies volumes using the root path's filesystem device on Unix and
volume identity on Windows. The dashboard also estimates shared storage when
capacity matches exactly and all free-space readings differ by at most 64 MiB,
for example when one NAS share is mounted at two paths. Estimated groups and
totals are labelled: separate drives with similar readings can also match.
Free space uses the lowest reading in each group rather than adding readings.

Libraries with unavailable or invalid disk readings are named but excluded from
totals. File sizes come from library scans and can lag filesystem usage.
Hardlinks, compression or overlapping library roots can make logical file sizes
exceed physical usage; in that case bar segments are scaled proportionally and
the dashboard explains the discrepancy. Unreported sizes appear as unavailable,
not as an empty library.

## Database storage

Loom uses a single schema across two database engines. SQLite is the
default — zero-config, single-file, pure-Go driver — and Postgres is a
drop-in replacement for HA / shared / split-mode deployments.

See ADR-0002 for the rationale.

## Engine selection

| Engine | When to pick it | DSN |
|---|---|---|
| **SQLite** (default) | Single-instance home use. | `storage.sqlite.path: /config/loom.db` |
| **Postgres 14+** | HA, shared deployments, split-mode, large libraries. | `storage.postgres.dsn: postgres://user:pass@host:5432/loom?sslmode=disable` |

The selector is `storage.engine` (`sqlite` | `postgres`). The legacy
`LOOM_DATABASE_URL` environment variable is also honoured: a value
starting with `postgres://` switches to Postgres.

### DSN cookbook

SQLite — the path is a plain filesystem path; Loom creates parent dirs:

```yaml
# Container default — single file under the persistent volume.
storage:
  engine: sqlite
  sqlite:
    path: /config/loom.db

# System-package install on Linux.
storage:
  engine: sqlite
  sqlite:
    path: /var/lib/loom/loom.db

# In-memory DB, useful for tests only — wiped at exit.
storage:
  engine: sqlite
  sqlite:
    path: ":memory:"
```

Postgres — Loom passes the DSN straight to `pgx`. Use any
`pgx`-supported form (URL or key=value):

```yaml
# Local dev, plaintext.
storage:
  engine: postgres
  postgres:
    dsn: "postgres://loom:loom@localhost:5432/loom?sslmode=disable"

# Production over TLS, verifying the server cert.
storage:
  engine: postgres
  postgres:
    dsn: "postgres://loom:s3cret@db.internal:5432/loom?sslmode=verify-full&sslrootcert=/etc/ssl/ca.pem"

# Managed Postgres with SNI (RDS, Cloud SQL, etc.).
storage:
  engine: postgres
  postgres:
    dsn: "postgres://loom@loom.cluster-xxx.eu-west-2.rds.amazonaws.com:5432/loom?sslmode=require"

# Legacy — set LOOM_DATABASE_URL only; engine auto-selects from scheme.
# LOOM_DATABASE_URL=postgres://loom:loom@localhost:5432/loom?sslmode=disable
```

### SQLite specifics

- Driver: `modernc.org/sqlite` (pure Go — no CGO required).
- Pragmas applied on open: WAL journal, foreign keys on, busy-timeout 5 s.
- The on-disk path is created with `0o755` if the parent directory does
  not exist.

### Postgres specifics

- Driver: `jackc/pgx` via `database/sql`.
- Connection pool defaults follow `database/sql` (tunable knobs land
  alongside HA work in Phase 11).
- TLS is whatever the DSN says — `sslmode=require` for production.
- Native automatic updates remain disabled for PostgreSQL, including dedicated
  local databases. Shared, HA, split-mode and remote databases must remain
  manual-only. A production-disabled candidate is described in
  [ADR-0036](adr/0036-postgresql-update-candidate.md).

## Schema migrations

Migrations live under `internal/storage/migrations/<engine>/` or
`internal/storage/migrations/common/` and are embedded into the binary
via `//go:embed`. The runner is
[goose](https://github.com/pressly/goose) v3.

- Migrations are SQL files named `NNN_summary.sql` containing
  `-- +goose Up` / `-- +goose Down` blocks.
- Each engine has its own subdirectory because of dialect differences
  (e.g. `BLOB` vs `BYTEA`, `INTEGER PRIMARY KEY AUTOINCREMENT` vs
  `BIGSERIAL`). Engine-independent migrations can be shared.
- `sqlc` reads schema paths in the order listed in `sqlc.yaml`, not in
  migration-version order across directories. Update that ordering if a
  later engine-specific migration depends on a shared migration.
- The current schema version is tracked in goose's `goose_db_version`
  table plus a Loom-specific `schema_meta` row for human-readable
  metadata.
- `loom serve` and `loom migrate` both apply pending migrations on
  startup.

### Adding a migration

1. Add `internal/storage/migrations/sqlite/NNN_<summary>.sql` with both
   `Up` and `Down` blocks.
2. Mirror the change in `internal/storage/migrations/postgres/NNN_<summary>.sql`,
   adapting types where necessary. If both engines use identical SQL, put
   one migration in `internal/storage/migrations/common/` instead.
3. Add the corresponding query SQL under
   `internal/storage/queries/<engine>/<table>.sql` and run `sqlc generate`.
4. Run `make test` — the migration is exercised against both engines.
5. Update [docs/configuration.md](configuration.md) if the change exposes
   a new config key, and add a CHANGELOG entry.

## Typed queries with sqlc

`sqlc.yaml` at the repo root declares two configurations — one per
engine. Generated Go lives in `internal/storage/db/sqlite/` and
`internal/storage/db/postgres/`. The shared `Querier` interface is
fulfilled by both packages so callers depend on the interface, not the
engine.

```bash
go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
sqlc generate
```

The generated files are checked in so contributors without `sqlc`
installed can still build.

## Backup & restore

A first-class `loom backup` / `loom restore` CLI lands in Phase 11.
Until then:

- **SQLite.** Stop Loom, copy `<data_dir>/loom.db` (and `*.db-wal` /
  `*.db-shm` if present) to the backup destination. Or use SQLite's
  `.backup` command via `sqlite3` against a running Loom (WAL mode makes
  this safe).
- **Postgres.** Standard `pg_dump` / `pg_restore`. The schema is
  Postgres-vanilla; no extensions required.

## Storage testing

The storage layer is exercised by the suite under `internal/storage/`.
SQLite tests run inline; Postgres tests use a containerised instance
when `LOOM_TEST_PG_DSN` is set in the CI environment.
