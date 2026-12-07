# Configuration

Provider/account search allowances are configured through the administrator
API, not credentials or hostname inference. See
[provider API budgets](indexers-provider-budgets.md) for `allowance`,
`window_seconds`, explicit `indexer_ids` membership, persistence, supported
signals, and manual-search/override semantics.

Loom reads configuration in layered order; each layer overrides the previous:

1. Built-in defaults (in `internal/kernel/config/config.go`).
2. YAML file at `$LOOM_CONFIG_DIR/loom.yaml` (or the explicit `--config <path>`).
3. Environment variables (`LOOM_*`).
4. Command-line flags on `loom serve`.

Hot-reload is opt-in via `hot_reload: true`. Only **safe** keys are honoured
when a reload event fires (currently `log.level` and `log.format`); changing
a non-safe key in the YAML file at runtime is logged and ignored until the
next restart.

> **Auth keys.** The full `auth.*` block landed with Phase 1c (commit
> `3f28c1c`); see [auth.md](auth.md) for the auth-specific reference.
> Core kernel/transport/storage keys live below.

## Environment variable mapping

### Content warnings

Administrators can configure a DoesTheDogDie.com API key by choosing
**Add Connection > DoesTheDogDie** in **Settings > Integrations > Connect**.
The key is stored with that connection and takes precedence over the optional
`LOOM_DOESTHEDOGDIE_API_KEY` environment variable while the connection is
enabled. Disabling or deleting it restores the environment fallback; changes
apply without restarting. Environment changes require a restart. Protect the
database and backups, and review the provider's [API terms](https://www.doesthedogdie.com/api/terms)
before use. See [API documentation](api.md#content-warnings).

### Update preferences

Administrators manage **Settings > General > Updates** through
`/api/v1/updates`. Preferences live in the database, not YAML or environment
variables. Defaults are `channel: "stable"`, `preleaseOptIn: false`,
`autoInstall: false`. Selecting Prelease requires separate consent.
`autoInstall: true` requires the enrolled Linux/systemd or macOS/launchd helper, canonical SQLite
configuration and a compiled publisher public key. It is rejected for unsupported
or unprovisioned installs; PostgreSQL is always manual-only.
There is no runtime signing-key, helper-command, or destination-path setting.
See [native updates](native-updates.md).

### Instance appearance

Admins manage **Settings > Appearance** globally through the UI or
`PUT /api/v1/appearance`. These settings live in the database, not YAML or
environment variables, and require no restart or migration.

The main and settings navigation highlights slide to the selected item. Enable
reduced motion in your device's accessibility settings to move them immediately.

| API field | Allowed values | Default |
|---|---|---|
| `theme` | `system`, `light`, `dark`, `amoled` | `system` |
| `accent` | `default`, `teal`, `blue`, `rose`, `amber` | `default` |
| `backgroundUrl` | Empty, absolute HTTP(S) image URL without credentials, or an uploaded image (`/api/v1/appearance/background?v=<sha256>`), up to 2048 bytes | `""` |
| `backgroundDim` | Integer 0–100 | `70` |
| `palette` | Optional `{primary, secondary, accent, background}`, each `#RRGGBB`; omit or `null` for the accent preset | unset |

System follows each device's OS preference. Browsers load images directly;
use a trusted URL accessible from every device, and HTTPS when Loom uses HTTPS.
Higher dimming hides more of the image; 100 hides it entirely. Saving a blank
URL removes it. Reset to defaults prepares the defaults above; save to apply.
Uploaded images (PNG, JPEG or WebP, up to 5 MiB) are stored in the database,
so they survive restarts without extra volumes; Loom keeps at most the saved
image plus one pending upload. Uploading alone changes nothing until Save.
Open browsers refresh settings within a minute or when the tab regains focus.
Items per page and default view remain browser-local.

Example (authenticated administrator session cookie):

```bash
curl -b cookies.txt -X PUT http://localhost:1925/api/v1/appearance \
  -H 'Content-Type: application/json' \
  -d '{"theme":"dark","accent":"blue","backgroundUrl":"","backgroundDim":70}'

# Upload an image, then save settings referencing the returned URL.
url=$(curl -s -b cookies.txt -F image=@background.jpg \
  http://localhost:1925/api/v1/appearance/background | jq -r .url)
curl -b cookies.txt -X PUT http://localhost:1925/api/v1/appearance \
  -H 'Content-Type: application/json' \
  -d "{\"theme\":\"dark\",\"accent\":\"default\",\"backgroundUrl\":\"$url\",\"backgroundDim\":60,
       \"palette\":{\"primary\":\"#6d28d9\",\"secondary\":\"#0f766e\",\"accent\":\"#f59e0b\",\"background\":\"#111827\"}}"
```

### YAML and environment variables

The viper binding maps a YAML path `a.b.c` to env var `LOOM_A_B_C`. A few
keys also accept legacy un-prefixed names for backwards compatibility with
pre-Viper deployments; these are noted in the Env column.

## Reference (Phase 1a)

The table is the at-a-glance view; the per-key examples below show what
real values look like. Every key gets an `example:` line.

| YAML path | Env var | Type | Default | Hot-reload | Description |
|---|---|---|---|---|---|
| `config_dir` | `LOOM_CONFIG_DIR` | string | `$PWD/config` | no | Where the YAML file is read from. |
| `data_dir` | `LOOM_DATA_DIR` | string | `$PWD/config` | no | Persistent state root (DB file, caches, logs). |
| `hot_reload` | `LOOM_HOT_RELOAD` | bool | `false` | no | Enable file-watcher hot-reload for safe keys. |
| `http.addr` | `LOOM_HTTP_ADDR` | string | `:1925` | no | HTTP listen address. |
| `http.read_timeout` | `LOOM_HTTP_READ_TIMEOUT` | int (s) | `30` | no | HTTP read header timeout. |
| `http.write_timeout` | `LOOM_HTTP_WRITE_TIMEOUT` | int (s) | `60` | no | HTTP write timeout. |
| `http.shutdown_timeout` | `LOOM_HTTP_SHUTDOWN_TIMEOUT` | int (s) | `30` | no | Graceful shutdown deadline. |
| `http.url_base` | `LOOM_HTTP_URL_BASE` | string | `""` | no | URL prefix when reverse-proxied (e.g. `/loom`). |
| `log.level` | `LOOM_LOG_LEVEL` | string | `info` | **yes** | One of `debug`, `info`, `warn`, `error`. |
| `log.format` | `LOOM_LOG_FORMAT` | string | `json` | **yes** | One of `json`, `text`. |
| `telemetry.prometheus` | `LOOM_TELEMETRY_PROMETHEUS` / `LOOM_PROMETHEUS` | bool | `true` | no | Expose `/metrics`. |
| `telemetry.profiling` | `LOOM_TELEMETRY_PROFILING` / `LOOM_PROFILING` | bool | `false` | no | Synonym kept for legacy callers; see also `debug.pprof`. |
| `telemetry.trace_ratio` | `LOOM_TELEMETRY_TRACE_RATIO` / `LOOM_TRACE_RATIO` | float [0,1] | `0.1` | no | Sampler ratio for OTel traces. Invalid/non-positive values fall back to `0.1`. |
| `telemetry.otlp_endpoint` | `LOOM_TELEMETRY_OTLP_ENDPOINT` / `LOOM_OTLP_ENDPOINT` | string | `""` | no | OTLP/HTTP collector endpoint. |
| `database.url` | `LOOM_DATABASE_URL` | string | `""` | no | Legacy-style DSN; if set and `postgres://…`, selects Postgres. |
| `storage.engine` | `LOOM_STORAGE_ENGINE` | string | `sqlite` | no | One of `sqlite`, `postgres`. |
| `storage.sqlite.path` | `LOOM_STORAGE_SQLITE_PATH` | string | `$LOOM_CONFIG_DIR/data/loom.db` | no | Path to the SQLite file; relative paths resolve under `config_dir`. |
| `filesystem.allowed_browse_roots` | Configure in YAML | []string | `[]` | no | Folders the setup UI's filesystem browser may enumerate; an empty list disables browsing. |
| `storage.postgres.dsn` | `LOOM_STORAGE_POSTGRES_DSN` | string | `""` | no | `postgres://user:pass@host:5432/loom?sslmode=…` |
| `debug.pprof` | `LOOM_DEBUG_PPROF` | bool | `false` | no | Mount `/debug/pprof/*`. |
| `cors.allowed_origins` | `LOOM_CORS_ALLOWED_ORIGINS` | []string | `[]` | no | Allow-list for the chi-cors middleware. |
| `otel.enabled` | `LOOM_OTEL_ENABLED` | bool | `false` | no | Enable the OpenTelemetry SDK. |
| `otel.endpoint` | `LOOM_OTEL_ENDPOINT` | string | `""` | no | Same role as `telemetry.otlp_endpoint`; explicit OTel block. |
| `scheduler.enabled` | `LOOM_SCHEDULER_ENABLED` | bool | `true` | no | Master switch for the in-process job scheduler. |
| `scheduler.timezone` | `LOOM_SCHEDULER_TIMEZONE` | string | `Local` | no | IANA name (e.g. `UTC`, `Europe/Stockholm`) used to interpret cron expressions. |
| `scheduler.shutdown_grace` | `LOOM_SCHEDULER_SHUTDOWN_GRACE` | int (s) | `30` | no | Seconds in-flight handlers may keep running after `SIGTERM`. |
| `scheduler.audit_retention_days` | `LOOM_SCHEDULER_AUDIT_RETENTION_DAYS` | int (days) | `30` | no | Automatic retention for `audit_log` rows. |
| `scheduler.play_history_retention_days` | `LOOM_SCHEDULER_PLAY_HISTORY_RETENTION_DAYS` | int (days) | `90` | no | Automatic retention for analytics `play_history` rows. |
| `indexers.search_timeout` | `LOOM_INDEXERS_SEARCH_TIMEOUT` | int (s) | `15` | no | Per-indexer ceiling for fan-out search calls. |
| `indexers.max_parallel` | `LOOM_INDEXERS_MAX_PARALLEL` | int | `8` | no | Maximum number of concurrent indexer Search calls during fan-out. |
| `indexers.health_check_schedule` | `LOOM_INDEXERS_HEALTH_CHECK_SCHEDULE` | string (cron) | `*/10 * * * *` | no | 5-field cron expression (no seconds field) controlling the periodic health sweep. |
| `indexers.health_check_timeout` | `LOOM_INDEXERS_HEALTH_CHECK_TIMEOUT` | int (s) | `10` | no | Per-indexer ceiling for the periodic health check `Test()` call. |
| `indexers.proxies.flaresolverr_default_timeout` | `LOOM_INDEXERS_PROXIES_FLARESOLVERR_DEFAULT_TIMEOUT` | int (s) | `60` | no | Default `maxTimeout` (in seconds) sent on FlareSolverr `request.get` calls when the proxy row leaves it unset. |
| `indexers.proxies.test_probe_url` | `LOOM_INDEXERS_PROXIES_TEST_PROBE_URL` | string | `https://www.google.com/generate_204` | no | URL fetched by `POST /api/v1/proxies/{id}/test` for HTTP/HTTPS/SOCKS5 proxies. |
| `downloads.check_for_stalled` | `LOOM_DOWNLOADS_CHECK_FOR_STALLED` | bool | `true` | no | Enable stall detection for tracked downloads. Progress pauses caused by an unreachable client or a network outage do not count as a stall. |
| `downloads.stall_timeout` | `LOOM_DOWNLOADS_STALL_TIMEOUT` | int (min) | `30` | no | Minutes without progress (or without ever starting) before a download is declared stalled. Non-positive values fall back to `30`. |
| `downloads.stall_action` | `LOOM_DOWNLOADS_STALL_ACTION` | string | `remove` | no | One of `pause`, `remove`, `remove_and_blocklist`, `retry`. Every action except `pause` removes the item and blocklists the release; the workflow fails and a fresh search runs. |
| `downloads.max_retries` | `LOOM_DOWNLOADS_MAX_RETRIES` | int | `3` | no | Stall re-search attempts per title when `stall_action` is `retry`. |

> **Per-indexer rate limiting and retry/backoff** are configured on
> the indexer row itself (`rate_limit_per_min`, `rate_limit_burst`,
> `retry_max_attempts`) — there are no global config knobs. See
> [`indexers-rate-limits.md`](indexers-rate-limits.md) for defaults
> and the per-row API surface.

Service installers and container manifests set explicit paths so state does not
depend on the process working directory. Changing `data_dir` alone does not move
the default SQLite database out of `config_dir`. When upgrading an installation,
keep its existing database path or migrate the complete stopped database before
changing it. See [installation pathways](deployment.md#installation-pathways).

### Per-key examples

```yaml
config_dir: /config                     # example: where loom.yaml lives
data_dir: /config                       # example: writable state directory
hot_reload: true                        # example: watch loom.yaml for safe-key changes

http:
  addr: ":1925"                         # example: bind all interfaces, port 1925
  read_timeout: 30                      # example: 30s for slow uploaders
  write_timeout: 60                     # example: 60s ceiling for streaming responses
  shutdown_timeout: 30                  # example: 30s grace on SIGTERM
  url_base: "/loom"                     # example: behind a /loom path prefix

log:
  level: info                           # example: debug | info | warn | error
  format: json                          # example: json (prod) | text (dev)

telemetry:
  prometheus: true                      # example: keep /metrics on
  profiling: false                      # example: legacy alias; prefer debug.pprof
  trace_ratio: 0.05                     # example: sample 5% of traces
  otlp_endpoint: "http://otel:4318"     # example: OTLP/HTTP collector

database:
  url: "postgres://loom:loom@db:5432/loom?sslmode=disable"  # example: legacy alias for storage.postgres.dsn

storage:
  engine: sqlite                        # example: sqlite | postgres
  sqlite:
    path: /config/loom.db               # example: single-file, container-friendly
  postgres:
    dsn: "postgres://loom:loom@db:5432/loom?sslmode=require" # example: prod with TLS

debug:
  pprof: true                           # example: enable /debug/pprof/* (gate behind a private network)

cors:
  allowed_origins:                      # example: front-end on a different host
    - "https://media.example.com"

otel:
  enabled: true                         # example: turn the OTel SDK on
  endpoint: "http://otel:4318"          # example: same as telemetry.otlp_endpoint

scheduler:
  enabled: true                         # example: run the cron scheduler
  timezone: "Europe/Stockholm"          # example: IANA name; "Local" follows host TZ
  shutdown_grace: 30                    # example: seconds to let jobs finish on SIGTERM
  audit_retention_days: 30              # example: prune audit_log rows older than 30 days
  play_history_retention_days: 90       # example: prune play_history rows older than 90 days

indexers:
  search_timeout: 15                    # example: per-indexer fan-out ceiling, seconds
  max_parallel: 8                       # example: concurrent Search calls during a single fan-out
  health_check_schedule: "*/10 * * * *" # example: 5-field cron — every 10 minutes
  health_check_timeout: 10              # example: per-indexer Test() ceiling, seconds
  proxies:
    flaresolverr_default_timeout: 60    # example: 60-second default for FlareSolverr request.get
    test_probe_url: "https://www.google.com/generate_204"  # example: 204-no-content probe target
```

### Validation rules

The loader rejects configurations that fail any of the following at start-up:

- `log.level` ∈ {debug, info, warn, error}
- `log.format` ∈ {json, text}
- `http.addr` non-empty
- `telemetry.trace_ratio` ∈ [0, 1]
- `auth.mode` ∈ {forms, apikey, oidc, proxy, disabled}
- `storage.engine` ∈ {"", sqlite, postgres}
- `scheduler.timezone` is a valid IANA name or the literal `Local`
- `scheduler.shutdown_grace` ≥ 0
- `indexers.search_timeout` > 0
- `indexers.max_parallel` > 0
- `indexers.health_check_schedule` parses as a 5-field cron expression
- `indexers.health_check_timeout` > 0
- `indexers.proxies.flaresolverr_default_timeout` ≥ 0 (0 falls back to the package default 60s)

## YAML example

```yaml
# loom.yaml — minimal example
config_dir: /config
data_dir: /config
hot_reload: true

http:
  addr: ":1925"
  url_base: ""

log:
  level: info
  format: json

telemetry:
  prometheus: true
  trace_ratio: 0.1
  otlp_endpoint: ""

storage:
  engine: sqlite
  sqlite:
    path: /config/loom.db

cors:
  allowed_origins: []

debug:
  pprof: false
```

## Adding a new config key

See [contributing-style.md](contributing-style.md#documentation-requirements);
every new or changed key must land with an update to this page.
