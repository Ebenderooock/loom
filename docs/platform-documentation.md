# Loom — Platform Documentation

> **Single binary, modular-monolith replacement for Radarr + Sonarr + Prowlarr.**
> Alpha — not production-ready. For reviewed capability status and the
> distinction between published releases and `main`, see the
> [roadmap](../ROADMAP.md#what-can-be-tested). This reference contains older
> design descriptions; it is not a release manifest.

**Usenet/NNTP has not been tested at all.** References below to Newznab/NZB
and external SABnzbd/NZBGet describe implementations, not verified workflows.
There is no built-in Usenet/NNTP downloader.

---

## Table of Contents

1. [Platform Vision & Goals](#1-platform-vision--goals)
2. [Architecture Overview](#2-architecture-overview)
3. [Capabilities Reference](#3-capabilities-reference)
   - 3.1 [Libraries](#31-libraries)
   - 3.2 [Movies](#32-movies)
   - 3.3 [TV Series](#33-tv-series)
   - 3.4 [Indexers](#34-indexers)
   - 3.5 [Download Clients](#35-download-clients)
   - 3.6 [Automated Search & Grab (AutoSearch)](#36-automated-search--grab-autosearch)
   - 3.7 [Workflows (Search → Download → Import Pipeline)](#37-workflows-search--download--import-pipeline)
   - 3.8 [Download Monitor](#38-download-monitor)
   - 3.9 [Quality Profiles](#39-quality-profiles)
   - 3.10 [Custom Formats](#310-custom-formats)
   - 3.11 [Import Lists](#311-import-lists)
   - 3.12 [Connect (Plex / Emby / Jellyfin / Trakt)](#312-connect-plex--emby--jellyfin--trakt)
   - 3.13 [Notifications](#313-notifications)
   - 3.14 [Proxies](#314-proxies)
   - 3.15 [Sources (RSS)](#315-sources-rss)
   - 3.16 [Rolling Search](#316-rolling-search)
   - 3.17 [Calendar](#317-calendar)
   - 3.18 [Sync Profiles](#318-sync-profiles)
   - 3.19 [Download Safety / Manual Review](#319-download-safety--manual-review)
   - 3.20 [Blocklist](#320-blocklist)
   - 3.21 [Remote Path Mappings](#321-remote-path-mappings)
   - 3.22 [Language Profiles](#322-language-profiles)
   - 3.23 [Anime Handling](#323-anime-handling)
   - 3.24 [Alternate Titles](#324-alternate-titles)
   - 3.25 [Season Packs](#325-season-packs)
   - 3.26 [Media Info & Naming](#326-media-info--naming)
   - 3.27 [Events & Audit Log](#327-events--audit-log)
   - 3.28 [Dashboard](#328-dashboard)
   - 3.29 [System / Health / Diagnostics](#329-system--health--diagnostics)
   - 3.30 [Compatibility Shims (arr-compat)](#330-compatibility-shims-arr-compat)
   - 3.31 [System Logs](#331-system-logs)
   - 3.32 [Media Requests](#332-media-requests)
4. [Process Flows](#4-process-flows)
   - 4.1 [Manual Search & Grab Flow](#41-manual-search--grab-flow)
   - 4.2 [Automated Search & Grab Flow](#42-automated-search--grab-flow)
   - 4.3 [Download Lifecycle Flow](#43-download-lifecycle-flow)
   - 4.4 [Import / Post-Download Flow](#44-import--post-download-flow)
   - 4.5 [Import List Sync Flow](#45-import-list-sync-flow)
   - 4.6 [Trakt OAuth & Sync Flow](#46-trakt-oauth--sync-flow)
   - 4.7 [Library Scan Flow](#47-library-scan-flow)
5. [User Journeys](#5-user-journeys)
   - 5.1 [First-Time Setup](#51-first-time-setup)
   - 5.2 [Adding a Movie and Getting It Downloaded](#52-adding-a-movie-and-getting-it-downloaded)
   - 5.3 [Adding a TV Series](#53-adding-a-tv-series)
   - 5.4 [Setting Up Import Lists for Hands-Free Library Building](#54-setting-up-import-lists-for-hands-free-library-building)
   - 5.5 [Connecting Plex / Trakt for Watched-Status Archiving](#55-connecting-plex--trakt-for-watched-status-archiving)
   - 5.6 [Monitoring and Troubleshooting Downloads](#56-monitoring-and-troubleshooting-downloads)
   - 5.7 [Quality Upgrades Over Time](#57-quality-upgrades-over-time)
6. [Known Limitations & Incomplete Features](#6-known-limitations--incomplete-features)

---

## 1. Platform Vision & Goals

Loom aims to be a **single Go binary** that replaces the trio of Radarr (movies), Sonarr (TV), and Prowlarr (indexer management). Key design goals:

- **Unified experience** — one UI, one config, one database for movies + TV + indexers.
- **Container-native** — distroless image, `/config` for state, `/media` for libraries.
- **Observable** — Prometheus metrics at `/metrics`, structured logging, OpenTelemetry support.
- **Ecosystem-compatible** — wire-compatible Radarr/Sonarr/Prowlarr API shims so existing tools (Overseerr, Ombi, Tautulli) can integrate.
- **Modular monolith** — internal packages are cleanly separated so the app could theoretically be split into microservices later (Phase 11 goal).

**Current state:** Movie/TV automation, authenticated requests, collections,
music infrastructure and opt-in analytics/scripts exist. Several import and
music fixes postdate `v0.4.1`. The [reviewed roadmap](../ROADMAP.md) records
implemented, partial and planned work without implying production readiness.

---

## 2. Architecture Overview

```
┌─────────────────────────────────────────────────────┐
│                    Loom Binary                       │
│                                                     │
│  ┌──────────┐  ┌──────────┐  ┌───────────────────┐ │
│  │ React UI │  │ REST API │  │ Compat Shims      │ │
│  │ (embedded)│  │ /api/v1  │  │ /compat/radarr/.. │ │
│  └────┬─────┘  └────┬─────┘  └───────┬───────────┘ │
│       │              │                │             │
│  ┌────▼──────────────▼────────────────▼───────────┐ │
│  │              HTTP Router (chi)                  │ │
│  └────────────────────┬───────────────────────────┘ │
│                       │                             │
│  ┌────────────────────▼───────────────────────────┐ │
│  │           Service Layer (per-domain)            │ │
│  │  indexers · downloads · autosearch · workflows  │ │
│  │  movies · series · libraries · importlists      │ │
│  │  connect · notifications · qualityprofiles      │ │
│  │  customformats · scheduler · scanner · organizer│ │
│  └────────────────────┬───────────────────────────┘ │
│                       │                             │
│  ┌────────────────────▼───────────────────────────┐ │
│  │         Storage (SQLite or Postgres)            │ │
│  │         sqlc-generated query packages           │ │
│  └────────────────────────────────────────────────┘ │
└─────────────────────────────────────────────────────┘
          │                           │
          ▼                           ▼
   Download Clients            External APIs
   (qBit, Transmission,       (TMDB, Trakt, Plex,
    Deluge, SABnzbd,           Newznab/Torznab
    NZBGet)                    indexers)
```

**Key infrastructure:**
- **Scheduler** — cron-based jobs stored in `scheduled_jobs` table.
- **Event system** — internal pub/sub for download events, notifications, workflow transitions.
- **Health monitor** — tracks indexer and download client health with circuit-breaker patterns.
- **Download monitor** — periodic sweep of all download clients to detect completions, stalls, and failures.

---

## 3. Capabilities Reference

### 3.1 Libraries

**What it does:** Organises media into root folders on disk. Each library has a name, path, media type (movie/series), and default settings for items added to it.

**API:** `GET/POST/PUT/DELETE /api/v1/libraries`, `POST /{id}/scan`

**Key fields:**
- `name` — human-readable label for the library
- `path` — root filesystem path (e.g. `/media/movies`), must be unique
- `media_type` — `movie` or `series`
- `monitor_on_add` — whether new items are auto-monitored (default: true)
- `quality_profile_id` — default quality profile for new items (default: `"default"`)
- `unmonitor_on_delete` — unmonitor media when library is deleted
- `auto_archive_watched` — archive items after they're marked watched (via Trakt)
- `auto_archive_days_after_watch` — delay in days before archiving

**Computed fields (returned in API responses):**
- `accessible` — whether the path is reachable on disk
- `disk_space` — `{ total_bytes, used_bytes, free_bytes }` for the library volume
- `file_count` — number of indexed media files in `library_files`

**Related table — `library_files`:**
Each scanned media file is tracked with: `id`, `library_id`, `path` (unique), `size_bytes`, `media_id` (nullable — set when matched to a movie/series), `last_scanned`, `created_at`.

**Expected outcomes:**
- Library appears in dashboard storage stats with disk usage.
- Scanning populates and refreshes `library_files`.
- Movies/series can be assigned to libraries.

**Possible failures:**
- Path doesn't exist or isn't readable → scan fails.
- Permissions issues on `/media` mount.

---

### 3.2 Movies

**What it does:** Core movie entity management — add, search TMDB, monitor, track quality status, organise files, view credits and history.

**API:** `/api/v1/movies`

| Method | Path | Description |
|--------|------|-------------|
| GET | `/` | List movies (paginated: `limit`, `offset`; in-memory filters: `search`, `status`, `quality`, `monitored`; sort: `sort`, `order`) |
| POST | `/` | Add movie (TMDB lookup → create record → optionally trigger search via `search_on_add`) |
| GET | `/search?q=` | Search local movie records |
| GET | `/lookup?term=` | Search TMDB for movies (metadata provider) |
| POST | `/bulk` | Bulk update: set `monitoring_status`, `quality_profile_id`, or `delete` for multiple IDs |
| POST | `/bulk-archive` | Bulk set monitoring to `archived` |
| POST | `/bulk-unarchive` | Bulk set monitoring to `monitored` |
| GET | `/files/{movieID}` | List media files for a movie |
| GET | `/{id}` | Get single movie |
| PUT | `/{id}` | Update movie fields |
| DELETE | `/{id}` | Soft-delete movie |
| PUT | `/{id}/monitoring` | Change monitoring status |
| POST | `/{id}/refresh` | Re-fetch metadata from TMDB |
| POST | `/{id}/archive` | Set monitoring to `archived` |
| POST | `/{id}/unarchive` | Set monitoring to `monitored` |
| GET | `/{id}/credits` | Fetch cast/crew from TMDB |
| GET | `/{id}/history` | View history of grabs/imports for this movie |

**Movie model fields:**
| Field | Description |
|-------|-------------|
| `id` | UUID |
| `title` | Display title |
| `year` | Release year |
| `imdb_id` | IMDB identifier |
| `tmdb_id` | TMDB identifier (primary metadata key) |
| `tvdb_id` | TVDB identifier |
| `overview` | Plot summary |
| `genres` | Genre list |
| `runtime` | Runtime in minutes |
| `rating` | TMDB rating |
| `backdrop_path` / `poster_path` | Image URLs |
| `metadata_provider` | Source of metadata (currently TMDB only) |
| `quality_profile_id` | Assigned quality profile |
| `library_id` | Which library this movie belongs to |
| `status` | Current status (see below) |
| `release_date` | General release date |
| `theatrical_date` / `digital_date` | Specific release dates |
| `last_search_at` | When the last automated search ran |
| `monitoring_status` | Monitoring state (see below) |
| `created_at` / `updated_at` / `deleted_at` | Timestamps |

**Status values:**
| Status | Meaning |
|--------|---------|
| `missing` | No file on disk |
| `unreleased` | Movie not yet released |
| `downloading` | Active download in progress |
| `storing` | File being processed/imported |
| `available_wrong_quality` | File exists but below quality cutoff |
| `available_right_quality` | File meets quality cutoff |
| `available_higher_quality` | File exceeds quality cutoff |

**Monitoring status values:** `monitored`, `unmonitored`, `deleted`, `archived`

**Key behaviours:**
- Add movie performs TMDB lookup by title/year, creating a local record with metadata.
- `search_on_add` option triggers an immediate automated search after adding.
- Refresh re-fetches metadata from TMDB (title, overview, images, release dates).
- Quality profile determines what releases are acceptable and when upgrades are sought.
- Bulk operations allow managing multiple movies at once from the UI.

**Expected outcomes:**
- Movie appears in library with status: missing → downloading → available.
- Monitored movies are eligible for automated search.
- Quality upgrades happen when a better release is found (within profile rules).

**Possible failures:**
- TMDB lookup fails (network, rate limit).
- Movie added but no indexer has results → stays "missing."
- Duplicate detection if movie already exists (checked by TMDB ID and IMDB ID).

---

### 3.3 TV Series

**What it does:** Series entity management with season/episode granularity — seasons, episodes, episode files, credits, and episode stats.

**API:** `/api/v1/series`

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/series/` | List series with filters (`search`, `status`, `monitored`, `sort`, `order`). Returns `episodeStats` per series. |
| `POST` | `/api/v1/series/` | Add series from TMDB — creates seasons/episodes. Optional `search: true` triggers immediate indexer search. |
| `GET` | `/api/v1/series/search?q=` | Search TMDB for TV series. |
| `GET` | `/api/v1/series/lookup?tmdbId=` | Lookup specific TMDB series details. |
| `POST` | `/api/v1/series/bulk` | Bulk update (monitoring status, quality profile) or delete multiple series. |
| `POST` | `/api/v1/series/bulk-archive` | Archive multiple series by IDs. |
| `POST` | `/api/v1/series/bulk-unarchive` | Unarchive multiple series by IDs. |
| `GET` | `/api/v1/series/{id}` | Get series with seasons, episodes, and episodeStats. |
| `PUT` | `/api/v1/series/{id}` | Update series fields (title, year, overview, genres, monitoring, quality profile, etc.). |
| `DELETE` | `/api/v1/series/{id}` | Delete series. May auto-unmonitor if library has unmonitor-on-delete enabled. |
| `PUT` | `/api/v1/series/{id}/monitoring` | Set monitoring status (validated against enum). |
| `POST` | `/api/v1/series/{id}/refresh` | Re-fetch metadata from TMDB — recreates seasons/episodes/credits. |
| `POST` | `/api/v1/series/{id}/archive` | Set monitoring to `archived`. |
| `POST` | `/api/v1/series/{id}/unarchive` | Set monitoring to `monitored`. |
| `GET` | `/api/v1/series/{id}/credits` | Get cast and crew (split by role). |
| `GET` | `/api/v1/series/{id}/seasons` | List seasons with per-season episode stats. |
| `GET` | `/api/v1/series/{id}/seasons/{seasonNum}/episodes` | List episodes for a season. Includes grab status when workflow store is available. |
| `POST` | `/api/v1/series/scan/` | Start a library scan for series. |
| `GET` | `/api/v1/series/scan/unmatched` | List unmatched files from last scan. |
| `GET` | `/api/v1/series/scan/{scanId}` | Get scan status. |
| `POST` | `/api/v1/series/{id}/rescan` | Rescan a single series folder. |

**Series model fields:**

| Field | Description |
|-------|-------------|
| `id` | UUID |
| `title` | Display title |
| `year` | First air year |
| `imdb_id` | IMDB identifier |
| `tmdb_id` | TMDB identifier (primary metadata key) |
| `tvdb_id` | TVDB identifier |
| `overview` | Plot summary |
| `genres` | Genre list (JSON array) |
| `runtime` | Episode runtime in minutes |
| `rating` | TMDB rating |
| `backdrop_path` / `poster_path` | Image URLs |
| `network` | Primary network (e.g. "HBO", "Netflix") |
| `status` | Airing status (see below) |
| `series_type` | Type classification (see below) |
| `metadata_provider` | Source of metadata (currently TMDB only) |
| `quality_profile_id` | Assigned quality profile |
| `library_id` | Which library this series belongs to |
| `monitoring_status` | Monitoring state (see below) |
| `season_folder` | Whether to use season subfolders for organisation |
| `release_date` | First air date |
| `created_at` / `updated_at` | Timestamps |
| `seasons` | Populated on read — list of Season objects |
| `episodes` | Populated on read — list of Episode objects |

**Season model:** `id`, `series_id`, `season_number`, `title`, `overview`, `poster_path`, `monitored`, `episode_count`, `created_at`, `updated_at`

**Episode model:** `id`, `series_id`, `season_id`, `episode_number`, `title`, `overview`, `air_date`, `runtime`, `still_path`, `monitored`, `has_file`, `created_at`, `updated_at`

**EpisodeFile model:** `id`, `episode_id`, `series_id`, `file_path`, `file_size`, `quality`, `source`, `resolution`, `codec`, `media_info` (JSON), `created_at`, `updated_at`

**SeriesCredit model:** `id`, `series_id`, `person_name`, `character_name`, `role`, `profile_path`, `tmdb_person_id`, `display_order`

**EpisodeStats:** `totalEpisodes`, `downloadedEpisodes`, `monitoredEpisodes`, `missingEpisodes` (monitored but not downloaded), `airedEpisodes` (air_date ≤ today)

**Series status values:**

| Status | Description |
|--------|-------------|
| `continuing` | Currently airing |
| `ended` | Finished airing |
| `upcoming` | Not yet aired |
| `cancelled` | Cancelled |

**Series type values:** `standard`, `daily`, `anime`. When omitted (or `auto`), Loom detects Japanese animation on TMDB as `anime`. Anime seasons follow release numbering: TVDB aired order when TVDB is configured, otherwise TMDB's "Seasons" episode group when it splits a multi-cour show TMDB lists as one season. Changing a series' type rebuilds its seasons.

**Monitoring status values:**

| Status | Description |
|--------|-------------|
| `all` | Monitor all episodes |
| `future` | Only future episodes |
| `missing` | Only missing episodes |
| `existing` | Only existing episodes |
| `pilot` | Only pilot episode |
| `firstSeason` | First season only |
| `lastSeason` | Latest season only |
| `none` | No monitoring |
| `monitored` | General monitored state |
| `unmonitored` | Explicitly unmonitored |
| `archived` | Archived — excluded from searches |

**Key behaviours:**
- Adding a series fetches full metadata from TMDB including all seasons and episodes.
- If `monitoringStatus` is omitted on add, defaults to `all`.
- `SetMonitoringStatus` validates against the enum — invalid values are rejected.
- Refresh re-fetches from TMDB and **recreates** seasons/episodes/credits — local edits are lost.
- List endpoint supports in-memory filtering by `search`, `status`, `monitored` and sorting by `title`, `year`, `added`, `network`, `rating`.
- Bulk operations (`bulk`, `bulk-archive`, `bulk-unarchive`) process items independently — individual failures do not abort the batch.
- Delete may auto-set to `unmonitored` first if the library has `unmonitor_on_delete` enabled.

**Expected outcomes:**
- Series shows season/episode grid with per-episode status and download state.
- Missing episodes (monitored + not downloaded + aired) are eligible for automated search.
- Season packs can satisfy multiple episode needs at once.
- Episode stats show progress at series level and per-season level.

**Possible failures:**
- Episode numbering mismatches (especially anime — see §3.23).
- Season pack handling edge cases.
- Partial season availability.
- Refresh overwrites any local metadata edits.

---

### 3.4 Indexers

**What it does:** Manages Newznab/Torznab indexer connections used to search for releases.

**API:** `/api/v1/indexers` — CRUD, search, test, caps, definitions, health, rules, query log.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/indexers/` | List all indexers with health and rate-limit info. |
| `POST` | `/api/v1/indexers/` | Create indexer from definition or manual config. |
| `POST` | `/api/v1/indexers/search` | Fan-out search across selected/all healthy indexers. |
| `POST` | `/api/v1/indexers/search/stream` | SSE streaming fan-out search with per-indexer results. |
| `POST` | `/api/v1/indexers/test` | Test an ephemeral indexer config without saving. |
| `GET` | `/api/v1/indexers/definitions` | List Cardigann catalogue (bundled tracker definitions). |
| `GET` | `/api/v1/indexers/{id}` | Get single indexer with health info. |
| `PUT` | `/api/v1/indexers/{id}` | Replace indexer definition entirely. |
| `PATCH` | `/api/v1/indexers/{id}` | Partial update of indexer fields. |
| `DELETE` | `/api/v1/indexers/{id}` | Delete indexer. |
| `GET` | `/api/v1/indexers/{id}/caps` | Fetch live capabilities from indexer. |
| `POST` | `/api/v1/indexers/{id}/test` | Test a saved indexer's connectivity. |
| `GET` | `/api/v1/indexers/health/` | Search health summary for all indexers. |
| `GET` | `/api/v1/indexers/health/{id}` | Search health for one indexer. |
| `POST` | `/api/v1/indexers/health/reset` | Reset all search-health metrics. |
| `POST` | `/api/v1/indexers/health/{id}/reset` | Reset one indexer's search-health metrics. |
| `GET` | `/api/v1/search/log/` | List query log entries (paginated with `limit`, `offset`). |
| `GET` | `/api/v1/search/log/{id}` | Get single query with per-indexer breakdown. |
| `DELETE` | `/api/v1/search/log/` | Prune query log entries older than `days` (default 30). |
| `GET` | `/api/v1/indexers/rules/` | List indexer rules. |
| `POST` | `/api/v1/indexers/rules/` | Create indexer rule. |
| `DELETE` | `/api/v1/indexers/rules/{ruleID}` | Delete indexer rule. |
| `POST` | `/api/v1/indexers/import-jackett` | Import indexers from Jackett instance. |

**Indexer definition fields:**

| Field | Description |
|-------|-------------|
| `id` | Unique ID (auto-generated or `jackett-{name}` for imports) |
| `kind` | Protocol — `newznab` or `torznab` |
| `name` | Display name |
| `enabled` | Whether indexer participates in searches |
| `priority` | Search priority (lower = higher priority) |
| `config` | JSON — URL, API key, and indexer-specific settings |
| `categories` | JSON — supported categories |
| `tags` | JSON — tags for rule filtering |
| `proxy_id` | Optional proxy to route traffic through |
| `rate_limit_per_min` | Per-indexer rate limit (requests per minute) |
| `rate_limit_burst` | Burst allowance for rate limiter |
| `retry_max_attempts` | Max retry attempts on failure |
| `created_at` / `updated_at` | Timestamps |

**Health tracking (two layers):**

1. **Persisted DB health** (`indexer_health` table): `indexer_id`, `status` (unknown/ok/degraded/failed), `last_checked_at`, `last_success_at`, `latency_ms`, `last_error`, `last_caps_json`. Updated on `TestOne()` and search result processing.

2. **In-memory search health** (`SearchHealthTracker`): Rolling metrics — total/success/fail counts, last search/error timestamps, rolling response times (100 samples), API call timestamps (24h window). Status derived from success rate: >90% → healthy, >70% → degraded, else failing.

**Query logging:**
- Every search operation is logged to `search_query_log` with per-indexer breakdown in `search_query_indexer_log`.
- Fields: query text, type, media type/ID, timing, total results, status, and per-indexer latency/result count/errors.

**Rate limiting:**
- Per-indexer configurable `rate_limit_per_min`, `rate_limit_burst`, `retry_max_attempts`.
- Implemented as HTTP transport wrapper — throttles requests before they reach the indexer.
- `RequestDelay` on definition caps RPM.

**Circuit breaker / availability:**
- **IndexerAvailability** (in-memory): Failure-based cooldown with escalating backoff — 5min → 15min → 30min → 1h.
- Methods: `RecordSuccess`, `RecordFailure`, `IsAvailable`, `FilterAvailable`.
- Unavailable indexers are skipped during fan-out search.

**Rules system:**
- Rules filter which indexers are eligible for a given media type.
- Fields: `indexer_id`, `media_type`, `category_filter`, `tag_filter`, `priority`, `enabled`.
- Fail-open: if no rules exist for a media type, all indexers are used.

**Catalogue:**
- Bundled Cardigann definitions for 100+ trackers.
- `GET /definitions` returns summaries: ID, name, description, type, language, links, settings, categories.

**Jackett import:**
- `POST /import-jackett` with `jackettUrl` + `apiKey`.
- Fetches configured indexers from Jackett API, creates Loom definitions prefixed `jackett-`.
- Auto-detects `newznab` vs `torznab` from Jackett type.

**Key features:**
- **Proxy support:** route indexer traffic through configured proxies.
- **Fan-out search:** parallel search across all healthy/available indexers with per-indexer timeouts.
- **SSE streaming search:** results stream in real-time as each indexer responds.

**Expected outcomes:**
- Indexer shows "healthy" with recent success metrics.
- Searches return results from all healthy indexers in parallel.

**Possible failures:**
- Invalid API key → test fails, health marked unhealthy.
- Indexer down → circuit breaker opens after escalating backoff, indexer skipped in searches.
- Rate limit hit → temporary failure, auto-retry later.
- Caps fetch fails → search categories may be wrong.

**Known limitations:**
- `resolveIndexerID` maps by name (not ID) in search diagnostics — fragile if names are duplicated or renamed.

---

### 3.5 Download Clients

**What it does:** Manages connections to torrent/usenet download clients.

**API:** `/api/v1/download-clients` — CRUD, test, categories, free-space, items, pause/resume/remove/priority/speed-limit/force-start/recheck/reannounce.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/download-clients/` | List all clients with health info. |
| `POST` | `/api/v1/download-clients/` | Create download client. |
| `POST` | `/api/v1/download-clients/test` | Test unsaved client config. |
| `GET` | `/api/v1/download-clients/{id}/` | Get single client with health. |
| `PUT` | `/api/v1/download-clients/{id}/` | Replace client definition. |
| `PATCH` | `/api/v1/download-clients/{id}/` | Partial update of client fields. |
| `DELETE` | `/api/v1/download-clients/{id}/` | Delete client (returns 404 if not found). |
| `POST` | `/api/v1/download-clients/{id}/test` | Test saved client connectivity. |
| `GET` | `/api/v1/download-clients/{id}/categories` | List categories from client. |
| `GET` | `/api/v1/download-clients/{id}/free-space` | Get free space from client. |
| `GET` | `/api/v1/download-clients/{id}/items` | Get status of items (filter by `ids` query param). |
| `POST` | `/api/v1/download-clients/{id}/items` | Add/grab a release to client. |
| `POST` | `/api/v1/download-clients/{id}/pause` | Pause item(s). |
| `POST` | `/api/v1/download-clients/{id}/resume` | Resume item(s). |
| `POST` | `/api/v1/download-clients/{id}/remove` | Remove item(s). |
| `POST` | `/api/v1/download-clients/{id}/set-priority` | Set item priority. |
| `POST` | `/api/v1/download-clients/{id}/set-speed-limit` | Set speed limit. |
| `POST` | `/api/v1/download-clients/{id}/force-start` | Force start item. |
| `POST` | `/api/v1/download-clients/{id}/recheck` | Recheck item. |
| `POST` | `/api/v1/download-clients/{id}/reannounce` | Reannounce to tracker. |
| `GET` | `/api/v1/activity` | Activity queue across all clients. |
| `POST` | `/api/v1/activity/pause` | Pause activity items. |
| `POST` | `/api/v1/activity/resume` | Resume activity items. |
| `POST` | `/api/v1/activity/remove` | Remove activity items. |
| `GET` | `/api/v1/activity/detail` | Get detailed item info (tracker/peer/file details). |
| `GET` | `/api/v1/downloads/history` | Download history. |

**Supported client types:**

| Kind | Protocol | Description |
|------|----------|-------------|
| `qbittorrent` | torrent | qBittorrent WebUI API |
| `transmission` | torrent | Transmission RPC |
| `deluge` | torrent | Deluge JSON-RPC |
| `sabnzbd` | usenet | SABnzbd API |
| `nzbget` | usenet | NZBGet JSON-RPC |
| `builtin/torrent` | torrent | Rain sidecar via internal JSON-RPC |
| `builtin/null` | — | No-op null client for testing |

**Download client model fields:**

| Field | Description |
|-------|-------------|
| `id` | UUID |
| `name` | Display name |
| `kind` | Client type (see above) |
| `protocol` | `torrent` or `usenet` |
| `enabled` | Whether client is active |
| `priority` | Selection priority (default 25, lower = higher priority) |
| `host` / `port` / `tls` | Connection details |
| `username` / `password` | Auth credentials |
| `config` | JSON — client-specific settings |
| `category_default` | Default category for new downloads |
| `save_path_default` | Default save path |
| `remove_completed` | Auto-remove completed downloads |
| `remove_failed` | Auto-remove failed downloads |
| `created_at` / `updated_at` | Timestamps |

**Health tracking:**

| Field | Description |
|-------|-------------|
| `client_id` | Client UUID |
| `status` | `unknown`, `ok`, `degraded`, `failed` |
| `last_checked_at` | Last health check time |
| `last_success_at` / `last_failure_at` | Last success/failure time |
| `last_error` | Last error message |
| `consecutive_failures` | Failure counter |
| `last_free_space_bytes` | Last known free space |
| `last_categories` | Last known categories (JSON) |

**Test connectivity:**
- Saved client: calls `client.Test(ctx)` with timeout, persists health, records categories and free space on success.
- Unsaved config: builds ephemeral client from request body, runs `Test()`, returns `{ok, error}`.

**Key behaviours:**
- Clients are hydrated into a live registry at startup.
- Free space and categories are captured during health checks.
- Per-item control endpoints support pause, resume, remove, priority, speed limit, force start, recheck, reannounce.
- Activity endpoints aggregate items across all registered clients.
- `DetailProvider` interface provides rich item info (tracker details, peer lists, file trees) for supported clients.

**Expected outcomes:**
- Client shows healthy with free space stats.
- Items can be sent to client and tracked.
- Activity page shows queue with real-time progress.

**Possible failures:**
- Connection refused → health marked unhealthy.
- Authentication failure.
- Insufficient disk space → download may stall.
- Client-specific API incompatibilities.

**Known limitations:**
- Priority-based client selection (`sortClientsByPriority`) is stubbed — clients are used in registry insertion order. TODO: Add `Priority()` to `DownloadClient` interface.

---

### 3.6 Automated Search & Grab (AutoSearch)

**What it does:** The core engine that searches indexers, evaluates results against quality profiles, and grabs the best match.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/autosearch` | Trigger automated search + grab for a media item. |
| `POST` | `/api/v1/autosearch/evaluate` | Dry-run evaluate indexer results against quality profile (no grab). Used by manual search UI for quality badges. |

**Process (Engine.SearchAndGrab):**
1. Load the media item's quality profile.
2. Load quality definitions (resolution/codec tiers).
3. Build allowed quality tiers + custom format scores from profile.
4. Reject if media already has an active workflow (duplicate prevention).
5. Inspect existing file quality (for upgrade comparison).
6. Resolve cutoff tier from profile.
7. Build tiered query chain:
   - **Tier 0:** ID-based query (IMDb/TMDB/TVDB) if IDs present.
   - **Tier 1:** Title/alternate title text queries.
8. For each tier, search all queries via indexer fan-out.
9. Parse + evaluate each result; stop at first tier with accepted results.
10. If no results: return reason `"no results from indexers"`.
11. If all rejected: return reason `"all results rejected"` with top reject counts.
12. Sort accepted results by composite score descending.
13. Grab best candidate; fall back to next-best if add fails.
14. Record workflow linkage (if orchestrator present).

**Evaluate filters (in order):**
1. Parse release name → extract quality, codec, source, group, etc.
2. Identity check (title/year/IMDB match).
3. Quality mapping against definitions.
4. Allowed-quality check from profile.
5. Upgrade logic: `quality_cutoff_met`, `upgrade_not_allowed`, `not_an_upgrade`, `existing_quality_unknown`.
6. Zero-seeder reject.
7. Min/max size from quality definition (scaled by runtime).
8. Custom format scoring.
9. Min format score reject.
10. Tiebreaker computation.

**Scoring formula (ScoredRelease.CompositeScore):**
- `CompositeScore` is a display value; selection is lexicographic so configured scores cannot override quality tiers:
  1. Lower quality-tier index (better quality).
  2. Higher custom format score.
  3. Higher tiebreaker score.
- `qualityWeight = (20 - qualityTier) × 1000` — nominal quality weight
- `formatWeight = formatScore` — custom format score
- `tiebreakerScore = seeders + age + size + freeleech`
- `compositeScore = qualityWeight + formatWeight + tiebreakerScore` (informational; not the sole selection key)

**Integration points:**
- **Indexers:** `indexerSvc.Search()` for fan-out search across healthy indexers.
- **Download clients:** `downloads.Registry` for grabbing best result.
- **Workflows:** `orchestrator.StartSearch()` + `Send(CmdGrabbed)` for pipeline tracking.
- **Quality profiles:** Profile items, cutoff, format items, min format score, upgrade allowed.
- **Custom formats:** `customformats.Engine.ScoreRelease()` for bonus/penalty scoring.
- **Movie/series services:** Existing file quality checks for upgrade decisions.
- **Parser:** `internal/parser/` — release name parsing (title, year, resolution, source, codec, season/episode, etc.).

**Expected outcomes:**
- Best available release is grabbed and sent to download client.
- Workflow created to track progress through pipeline.
- If no results pass quality filters → no grab, media stays "missing."

**Possible failures:**
- No indexers healthy → search returns empty.
- All results rejected by quality profile → no grab.
- Download client unreachable → grab fails.
- Timeout during indexer search.
- Duplicate workflow prevention blocks search if one is already active.

---

### 3.7 Workflows (Search → Download → Import Pipeline)

**What it does:** State machine tracking the full lifecycle of a search-to-import operation.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/workflows` | List recent workflows (last 50). |
| `GET` | `/api/v1/workflows/{id}` | Get single workflow with items and history. |
| `GET` | `/api/v1/workflows/{id}/events` | List audit events for a workflow. |
| `POST` | `/api/v1/workflows/{id}/cancel` | Cancel an active workflow. Routes through orchestrator if available. |
| `POST` | `/api/v1/workflows/{id}/retry` | Retry a failed workflow. Routes through orchestrator if available. |
| `DELETE` | `/api/v1/workflows/{id}` | Delete workflow and all associated items/history. |

**Workflow model fields:**

| Field | Description |
|-------|-------------|
| `id` | UUID |
| `type` | Workflow type |
| `state` | Current state (see state machine below) |
| `media_type` | `movie` or `episode` |
| `grab_title` | Release title that was grabbed |
| `download_client_id` | Download client handling this workflow |
| `download_id` | ID within the download client |
| `quality_profile_id` | Quality profile used for search |
| `retry_count` | Number of retry attempts |
| `max_retries` | Maximum allowed retries |
| `last_error` | Last error message |
| `metadata` | JSON metadata (indexer, quality, size, etc.) |
| `created_at` / `updated_at` | Timestamps |
| `completed_at` | When workflow completed (nullable) |
| `items` | Populated on read — associated workflow items |
| `history` | Populated on read — state transition history |

**WorkflowEvent fields:** `id`, `workflow_id`, `from_state`, `to_state`, `message`, `created_at`

**State machine:**
```
searching → grabbed → downloading → post_download → importing → completed
    │           │          │              │              │
    └───────────┴──────────┴──────────────┴──────────────┘
                           │
                           ▼
                     failed / cancelled
```

**States explained:**

| State | Meaning |
|-------|---------|
| `searching` | Indexers are being queried for this media item |
| `grabbed` | A release was selected and sent to the download client |
| `downloading` | Download client is actively downloading the item |
| `post_download` | Download complete, awaiting processing (seeding ratio/time checks) |
| `importing` | File is being moved/renamed into the library |
| `completed` | Successfully imported into library |
| `failed` | An error occurred at any stage |
| `cancelled` | User cancelled the workflow |

**Valid transitions:**

| From | To |
|------|----|
| `searching` | `grabbed`, `failed`, `cancelled` |
| `grabbed` | `downloading`, `failed`, `cancelled` |
| `downloading` | `post_download`, `failed`, `cancelled` |
| `post_download` | `importing`, `failed`, `cancelled` |
| `importing` | `completed`, `failed`, `cancelled` |
| `failed` | `searching`, `downloading`, `post_download`, `importing`, `completed` (via retry/recovery) |

**Orchestrator commands:**
- `CmdSearchStarted` — new search initiated
- `CmdGrabbed` — release grabbed, sent to download client
- `CmdDownloadProgress` — progress update from download monitor
- `CmdDownloadComplete` — download finished
- `CmdImportResult` — import succeeded or failed
- `CmdCancel` — user cancellation
- `CmdRetry` — user retry (with smart retry logic)
- `CmdDownloadRemoved` — download removed externally
- `CmdTick` — periodic maintenance (stale detection, pruning, post-download checks)

**Key behaviours:**
- **Duplicate prevention:** only one active workflow per media item at a time.
- **Retry:** failed workflows can be retried with smart retry (targets appropriate state based on failure point).
- **Recovery:** `RecoverToImporting`, `RecoverToPostDownload`, `RecoverToDownloading` for manual recovery.
- **Cancel:** cancels the workflow and resets media status.
- **Media status:** workflow transitions update the media item's status (missing → downloading → available).
- **Post-download policy:** seeding ratio/time gating before import.
- **Boot reconciliation:** on startup, reconciles workflow state with actual download client state.
- **Progress buffering:** download progress updates are coalesced to reduce DB writes.
- **Stale detection:** workflows stuck beyond state timeouts are detected and handled.
- **Pruning:** completed workflows are pruned periodically.

**Integration points:**
- **AutoSearch:** `orchestrator.StartSearch()` + `Send(CmdGrabbed)` to create and advance workflows.
- **Download monitor:** `NotifyDownloadComplete`, `NotifyDownloadProgress`, `NotifyDownloadRemoved`.
- **Import pipeline:** `importFn` callback triggered on transition to `importing`.
- **Media services:** status updates on workflow transitions.

**Expected outcomes:**
- User can see real-time pipeline progress on the Workflows page.
- Completed workflows result in media files in the library.
- Failed workflows show error details and can be retried.
- **Workflow Logs tab** shows all application-level log entries correlated to this workflow (via `workflow_id` context propagation), enabling deep diagnosis of failures.

**Possible failures:**
- Search yields no results → workflow fails at `searching`.
- Grab fails (client down) → workflow fails at `grabbed`.
- Download stalls, fails or vanishes from the client → workflow fails at `downloading`, the release is blocklisted, media status is reset and a replacement is searched for. Downloads on unreachable clients are never abandoned.
- Import fails (permissions, disk full, file parsing error) → fails at `importing`.
- **Current known issue:** the full end-to-end pipeline has reliability issues; the import/post-download stages may not complete successfully.

---

### 3.8 Download Monitor

**What it does:** Periodic background sweep of all download clients to detect state changes.

**Scheduling:** Polls every 30 seconds (configurable `CheckInterval`). Runs an immediate sweep on startup, then continues on a ticker loop. Started as a goroutine in `cmd/loom/wire_downloads.go`.

**Process (Monitor.Run — single sweep):**
1. Fan out `Status()` across all registered download clients.
2. Log per-client errors but continue (partial failure tolerance).
3. `emitCompletions()` — detect newly completed/seeding items.
4. Forward progress updates to workflow orchestrator for downloading/paused/seeding/completed items.
5. `detectStalled()` — detect stalled and failed downloads (if enabled).

**Completion detection (`emitCompletions`):**
1. Check each item for `StatusItemCompleted` or `StatusItemSeeding`.
2. Deduplicate against `lastCompleted` in-memory map (key: `clientID:itemID`).
3. Cross-restart idempotency via `HistoryStore.WasCompleted()` (persisted DB check).
4. Publish `DownloadCompletedEvent` on event bus.
5. Notify workflow orchestrator via `NotifyDownloadComplete()`.
6. Persist completion in `HistoryStore.RecordCompletion()`.
7. Update `lastCompleted` set for next sweep.

**Stall detection (`detectStalled`):**
1. Track `StatusItemDownloading` items with progress bytes/rate. Queued, paused and seeding items accrue no stall time.
2. Progress (bytes, percentage or a non-zero download rate) resets the stall timer.
3. Stall time accrues only while the network is healthy: some item is transferring, or the connectivity probe (TCP dial to well-known hosts) succeeds. Network outages are not counted. A single sweep adds at most `max(5×CheckInterval, 5m)` so host sleep doesn't count either.
4. Downloads that have received data stall after `StallTimeout` (`downloads.stall_timeout`, default 30 minutes). Downloads that never started (dead magnets, no seeders) stall after `NoStartTimeout` (2× `StallTimeout`).
5. `StatusItemFailed` items are immediately handled via `StallHandler` (once per item).
6. Prune tracking state for items no longer present — except on clients that failed to respond this sweep.

**Stall actions (`downloads.stall_action`):** `remove` (default), `remove_and_blocklist` and `retry` all remove the download from its client, blocklist the release (by infohash for torrents, title hash otherwise) and notify the orchestrator, which fails the workflow and searches for a replacement. `pause` only pauses the download; the workflow stays active. `downloads.check_for_stalled` disables detection.

**Events published:**

| Event | Description |
|-------|-------------|
| `downloads.completed` | Download finished — triggers import workflow |
| `downloads.stalled` | Download stalled (no progress for timeout period) |
| `downloads.retry` | Stalled download being retried |
| `downloads.failed` | Download failed |
| `downloads.queued` | New download queued (published elsewhere) |

**Workflow orchestrator integration:**
- `NotifyDownloadComplete()` → sends `CmdDownloadComplete` to orchestrator
- `NotifyDownloadProgress()` → sends `CmdDownloadProgress` with rate/ratio/status
- `NotifyDownloadRemoved()` → sends `CmdDownloadRemoved`
- `NotifyDownloadFailed()` → sends `CmdDownloadFailed` (stalled/failed download abandoned)
- Progress is forwarded for `Downloading`, `Paused`, `Seeding`, `Completed` states

**State tracking (in-memory):**
- `lastCompleted` — set of `clientID:itemID` seen as completed in previous sweep
- `lastProgress` — per-item progress bytes, download rate, and timestamp for stall detection
- `stalledEmitted` — per-item flag to avoid duplicate stall notifications

**Expected outcomes:**
- Completed downloads are detected and trigger import workflows.
- Stalled downloads are removed, blocklisted and replaced by a new search.
- Activity page reflects real-time download state.

**Possible failures:**
- Client unreachable → monitor skips client, logs error.
- Active grab record missing in DB → completion not matched.
- Race condition between monitor sweep and manual user actions.

**Known limitations:**
- `HistoryStore.WasCompleted()` uses only `(client_id, download_id)` — if a client reuses IDs, deduplication may misfire.
- `lastCompleted` is in-memory only; cross-restart idempotency relies entirely on the history table.
- Event bus publish errors are silently ignored.

---

### 3.9 Quality Profiles

**What it does:** Defines quality preferences that control what releases are acceptable and when upgrades should happen.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/quality-profiles` | List all profiles (with format items) |
| `POST` | `/api/v1/quality-profiles` | Create profile (name required) |
| `GET` | `/api/v1/quality-profiles/{id}` | Get single profile (v2 with v1 fallback) |
| `PUT` | `/api/v1/quality-profiles/{id}` | Update profile |
| `DELETE` | `/api/v1/quality-profiles/{id}` | Delete profile |
| `GET` | `/api/v1/quality-profiles/{id}/format-scores` | Get custom format scores for profile |
| `PUT` | `/api/v1/quality-profiles/{id}/format-scores` | Replace all format scores for profile |

**Data model:**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | Auto-generated hex ID (32 chars) |
| `name` | string | Display name (required on create) |
| `cutoff` | string | Quality item ID at which upgrades stop |
| `minFormatScore` | int | Minimum combined custom format score to accept a release |
| `cutoffFormatScore` | int | Format score threshold for upgrade cutoff |
| `upgradeAllowed` | bool | Whether automatic upgrades are enabled |
| `items` | string | JSON array of `QualityItem` objects (ordered quality tiers) |
| `formatItems` | []FormatItem | Custom format score overrides for this profile |

**QualityItem (within Items JSON):**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | Quality definition ID |
| `name` | string | Display name (e.g., `bluray-1080p`) |
| `preferred` | bool | Whether this is the preferred quality |
| `allowed` | bool | Whether releases of this quality are acceptable |

**Quality name derivation (from releases):**
Recognised source markers include `bluray`, `webdl`, `webrip`, `hdtv`, `dvd`, `cam`, and `screener`. Ambiguous bare `web` is not treated as a source. Known sources without a matching quality definition are rejected rather than being relabelled as another source.
Resolution is normalised to: `2160p`, `1080p`, `720p`, `480p`.
Combined as `{source}-{resolution}`, with `-remux` appended when applicable.

**Available quality tiers (from the `Any` seed profile, best-to-worst):**
`bluray-2160p-remux`, `bluray-2160p`, `webrip-2160p`, `webdl-2160p`, `hdtv-2160p`, `bluray-1080p-remux`, `bluray-1080p`, `webrip-1080p`, `webdl-1080p`, `hdtv-1080p`, `bluray-720p`, `webrip-720p`, `webdl-720p`, `hdtv-720p`, `dvd`, `webdl-480p`, `sdtv`.

**Ranking logic:**
- `Rank(qualityName)` — case-insensitive lookup against allowed items; returns 0-based index or -1 if not found/not allowed.
- `IsAllowed(qualityName)` — returns `Rank() >= 0`.
- `CutoffRank()` — returns the rank of the cutoff quality item.
- Lower rank = better quality. Upgrades require a lower item index than the current file, and stop once the existing quality reaches the cutoff.

**Default profiles (seeded on first run):**
`Any`, `HD-720p/1080p`, `HD-1080p`, `Ultra-HD`, `Ultra-HD Remux`, `HD-720p`.
Defaults are seeded when no profiles exist. On startup, only built-in profiles whose fields and item order still match the previous defaults are migrated; customized profiles are preserved.

**V1 fallback:** `Get()` falls back to the legacy `quality_profiles` table if the ID is not found in `quality_profiles_v2`, converting to the v2 shape transparently.

**Expected outcomes:**
- Only releases matching allowed qualities are grabbed.
- Upgrades happen automatically when a better-scoring release is found.
- Upgrades stop once the cutoff quality is reached.
- Custom format scores provide fine-grained preference control.

**Possible failures:**
- Profile too restrictive → nothing ever matches.
- Custom format scores misconfigured → wrong release preferred.
- V1 profile referenced by movie/series that has no v2 equivalent → transparent fallback.

---

### 3.10 Custom Formats

**What it does:** Rule-based release matching engine that identifies releases with specific attributes. Format scores are assigned per quality profile, not per format — the engine only determines which formats match.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/custom-formats` | List all custom formats |
| `POST` | `/api/v1/custom-formats` | Create format (id + name required) |
| `POST` | `/api/v1/custom-formats/test` | Test a release title against all formats |
| `GET` | `/api/v1/custom-formats/{id}` | Get single format |
| `PUT` | `/api/v1/custom-formats/{id}` | Update format |
| `DELETE` | `/api/v1/custom-formats/{id}` | Delete format |

**Data model:**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | User-provided or auto-generated ID |
| `name` | string | Display name |
| `includeWhenRenaming` | bool | Include format tag in file rename |
| `specifications` | []Specification | Array of matching conditions |

**Specification fields:**

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | Condition display name |
| `implementation` | string | Condition type (see below) |
| `negate` | bool | Invert the match result |
| `required` | bool | Must match for group to pass (AND within group) |
| `fields` | map | Condition-specific parameters |

**Condition types (Implementation):**

| Type | Fields | Matches against |
|------|--------|-----------------|
| `ReleaseTitleSpec` | `value` (regex) | Release title (case-insensitive) |
| `QualitySpec` | `value` | Parsed quality string |
| `SourceSpec` | `value` | Source (BluRay, WEB-DL, etc.) |
| `ResolutionSpec` | `value` | Resolution (2160p, 1080p, etc.) |
| `CodecSpec` | `value` | Codec (x265, x264, AV1, etc.) |
| `AudioSpec` | `value` | Audio format (Atmos, TrueHD, etc.) |
| `ReleaseGroupSpec` | `value` | Release group name |
| `LanguageSpec` | `value` | Language name |
| `SizeSpec` | `min`, `max` | File size in GB |
| `IndexerFlagSpec` | `value` | Indexer flag |
| `FileInfoSpec` | codec, resolution, audio, size | Post-download file properties only |

**Matching logic (same as Radarr/Sonarr):**
1. Specifications are grouped by `Implementation` type.
2. Within a group: **OR** logic — at least one spec must match.
3. `Required=true` specs act as **AND** within their group — if any required spec fails, the group fails.
4. Across groups: **AND** logic — every group must pass.
5. `Negate=true` inverts the raw spec result before group evaluation.
6. `FileInfoSpec` conditions are vacuously true during release matching (they only apply to `ScoreFile`/`EvalFile`).

**Release name parser extracts:**
- Resolution: `2160p`, `1080p`, `720p`, `480p`
- Source: `BluRay`, `WEB-DL`, `WEBRip`, `HDTV`, `DVDRip`, `CAM`, `TS`, `TC`
- Codec: `x265`, `x264`, `AV1`, `VP9`, `XviD`, `DivX`
- Audio: `DTS-HD MA`, `DTS-HD`, `TrueHD`, `Atmos`, `FLAC`, `AAC`, `DD5.1`, `DTS`, `EAC3`, `Opus`
- Group: trailing `-GROUP` token
- Languages: multi/dual audio detection + language word list

**Built-in presets:**

| ID | Name | Description |
|----|------|-------------|
| `prefer-hevc` | Prefer x265/HEVC | Matches HEVC/x265 releases |
| `prefer-atmos-truehd` | Prefer Atmos/TrueHD | Matches Atmos and TrueHD audio |
| `avoid-lq-groups` | Avoid LQ Groups | Matches known low-quality release groups |
| `prefer-bluray` | Prefer BluRay | Matches BluRay source releases |
| `avoid-cam-ts` | Avoid CAM/TS | Matches CAM and TS sources |

**Scoring integration:** `FormatMatch.Score` is always 0 from the engine — actual scores come from the quality profile's format items (`quality_profile_format_items` table). The autosearch engine looks up `formatScores[match.CustomFormatID]` to get the effective score per match.

**File-based matching (`ScoreFile`/`EvalFile`):** Post-download evaluation against real file properties (size, codec, resolution, audio extracted from filename + stat). Used for import quality warnings (a score below the profile minimum never blocks an import) and file organisation.

**Expected outcomes:**
- Releases are ranked considering both quality tier and format scores.
- Users can fine-tune preferences without changing quality profiles.
- Test endpoint shows which formats match a given release title.

**Possible failures:**
- Invalid regex in `ReleaseTitleSpec` → condition silently returns false.
- `matchSize` with both min/max at 0 → vacuously true (matches everything).
- Custom format scores misconfigured in quality profile → wrong release preferred.

---

### 3.11 Import Lists

**What it does:** Automatically adds movies/series from external list sources.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/import-lists` | List all import lists (with item counts) |
| `POST` | `/api/v1/import-lists` | Create import list (name + list_type required) |
| `GET` | `/api/v1/import-lists/{id}` | Get list with all items |
| `PUT` | `/api/v1/import-lists/{id}` | Update list (merge semantics — omitted fields preserved) |
| `DELETE` | `/api/v1/import-lists/{id}` | Delete list |
| `POST` | `/api/v1/import-lists/{id}/sync` | Trigger manual sync |
| `GET` | `/api/v1/import-lists/exclusions` | List all exclusions |
| `POST` | `/api/v1/import-lists/exclusions` | Create exclusion (title required) |
| `DELETE` | `/api/v1/import-lists/exclusions/{id}` | Delete exclusion |
| `GET` | `/api/v1/import-lists/trakt/lists` | Fetch authenticated user's Trakt lists |
| `GET` | `/api/v1/import-lists/discover?media_type=movie` | Discover feed from discover-mode lists (`movie` or `series`) |
| `POST` | `/api/v1/import-lists/discover/add` | Add a discover item by `item_id`, using its parent list's settings |
| `GET` | `/api/v1/discover/movie/{id}` | Movie metadata by TMDB ID |
| `GET` | `/api/v1/discover/series/{id}` | Show metadata by TMDB ID |

**Discover UI:** Each card has separate quick-add and details controls. Details open a full-height side drawer with an overview, genres, release date, rating, runtime or season count, and external links where available. Users can add from the drawer using the same library, quality profile, monitoring, and search-on-add settings as quick add. Details remain accessible for items already in the library.

**Data model (ImportList):**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | Auto-generated |
| `name` | string | Display name |
| `listType` | ListType | Provider type (see below) |
| `enabled` | bool | Whether background sync is active |
| `url` | string | Provider-specific URL or list slug |
| `apiKey` | string | API key for provider |
| `accessToken` | string | OAuth token (Trakt, Plex) |
| `syncIntervalMinutes` | int | Sync frequency (default: 360) |
| `libraryPath` | string | Target library ID for added items |
| `qualityProfileID` | string | Quality profile for added items (default: "default") |
| `mediaType` | MediaType | `movie` or `series` (default: movie) |
| `monitorType` | MonitorType | `all`, `future`, `missing`, `none` (default: all) |
| `searchOnAdd` | bool | Auto-search when items are added |
| `settings` | string | Provider-specific JSON settings |
| `lastSync` | *time.Time | Last successful sync timestamp |

**Supported list types:**

IMDb lists, watchlists, and charts supply artwork directly from IMDb, without
requiring a TMDb ID or API key. Existing entries missing posters are backfilled
on their next list sync; already cached artwork is preserved.

For movie library membership and duplicate checks, IMDb-only entries are
resolved to TMDb IDs using TMDb's exact external-ID lookup. Resolved IDs are
cached on list items and retained across syncs, so movies added through TMDb
are recognized even when their library records lack IMDb IDs. This requires
the configured TMDb metadata client; lookup failures are logged and retried on
a later read or sync. Matching does not guess from titles.

| ListType | Provider | Description |
|----------|----------|-------------|
| `trakt_list` | Trakt | User's custom list (slug in URL) |
| `trakt_watchlist` | Trakt | User's watchlist (auth required) |
| `trakt_popular` | Trakt | Popular movies or shows (media type aware) |
| `trakt_trending` | Trakt | Trending movies or shows (media type aware) |
| `trakt_anticipated` | Trakt | Anticipated movies or shows (media type aware) |
| `imdb_list` | IMDb | Public user list (URL or `ls...` ID), or chart URL |
| `imdb_watchlist` | IMDb | Public watchlist (URL or `ur...` / `p....` profile ID) |
| `tmdb_list` | TMDb | User list (URL + API key) |
| `tmdb_popular` | TMDb | Popular items |
| `plex_watchlist` | Plex | Plex account watchlist (enabled Plex connection) |
| `rss` | RSS | Custom RSS feed (URL) |
| `sonarr` | — | Defined but not yet implemented |
| `radarr` | — | Defined but not yet implemented |

**Item statuses:** `pending` → `added` | `excluded` | `failed`

**Sync process (SyncManager.SyncList):**
1. Lock global mutex (one sync at a time).
2. Resolve provider by `ListType` and `MediaType`.
3. Build `ProviderConfig` from list fields.
4. For Trakt types: fill missing API key/access token from Connect service.
5. For TMDb types: fill missing API key from config.
6. Call `provider.Fetch()` to get items from external API.
7. For each fetched item:
   - Check exclusion list by IMDb/TMDb/TVDb ID → mark `excluded` if matched.
   - Check for existing item by ExternalID.
   - Upsert item with `pending` or `excluded` status.
8. Update `last_sync` timestamp.
9. Process pending items → create movie/series records in library.

**Background sync:** Ticker runs every 60 seconds. Immediate initial tick on startup. Only syncs lists where `enabled=true` and sync interval has elapsed.

**Exclusion matching:** Matches by any known external ID (IMDb, TMDb, TVDb). Excluded items are stored but never added to the library.

**Duplicate detection:** Movies use UNIQUE constraint + error string matching. Series check for existing TMDb ID before adding.

**Expected outcomes:**
- New items appear in library automatically.
- Exclusions prevent unwanted re-adds.
- Sync status visible on Import Lists page.

**Possible failures:**
- Provider API down or rate-limited.
- Trakt OAuth token expired → needs refresh via Connect service.
- TMDb API key missing → TMDb lists fail.
- Items not found in TMDB metadata → skipped.

**Known limitations:**
- `sonarr` and `radarr` list types are defined but have no provider implementation.
- Global mutex means only one list syncs at a time.
- Duplicate detection for movies relies on error string matching (`UNIQUE constraint` / `already exists`).

---

### 3.12 Connect (Plex / Emby / Jellyfin / Trakt)

**What it does:** Integrates with media servers and tracking services for library refresh and watch status sync.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/connect` | List all connections |
| `POST` | `/api/v1/connect` | Create connection |
| `POST` | `/api/v1/connect/test` | Test connection config (without saving) |
| `GET` | `/api/v1/connect/{id}` | Get connection |
| `PUT` | `/api/v1/connect/{id}` | Update connection (pointer fields for partial update) |
| `DELETE` | `/api/v1/connect/{id}` | Delete connection |
| `POST` | `/api/v1/connect/{id}/test` | Test saved connection |
| `POST` | `/api/v1/connect/trakt/oauth/authorize` | Get Trakt authorize URL |
| `POST` | `/api/v1/connect/trakt/oauth/callback` | Exchange code for token |
| `POST` | `/api/v1/connect/trakt/oauth/refresh/{id}` | Refresh Trakt access token |
| `POST` | `/api/v1/connect/trakt/sync/watched/{id}` | Sync watched status (+ auto-archive) |
| `POST` | `/api/v1/connect/trakt/sync/collection/{id}` | Sync collection |
| `POST` | `/api/v1/connect/trakt/sync/watchlist/{id}` | Sync watchlist |

**Data model (Connection):**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | UUID |
| `name` | string | Display name |
| `provider` | ProviderType | `plex`, `emby`, `jellyfin`, `trakt` |
| `enabled` | bool | Whether connection is active |
| `settings` | ProviderSettings | Provider-specific credentials (see below) |
| `notifyOnImport` | bool | Trigger library refresh on media import |

**ProviderSettings fields:**

| Field | Used by | Description |
|-------|---------|-------------|
| `host` | Plex, Emby, Jellyfin | Server URL |
| `apiKey` | Plex, Emby, Jellyfin | API key / token |
| `clientID` | Trakt | Trakt OAuth client ID |
| `clientSecret` | Trakt | Trakt OAuth client secret |
| `accessToken` | Trakt | OAuth access token |
| `refreshToken` | Trakt | OAuth refresh token |
| `tokenExpiry` | Trakt | Token expiry timestamp |

**Providers:**

| Provider | Test | Library Refresh |
|----------|------|-----------------|
| Plex | `GET /identity` with `X-Plex-Token` | Iterates all library sections, refreshes each |
| Emby | `GET /System/Info` with `X-Emby-Token` | `POST /Library/Refresh` |
| Jellyfin | `GET /System/Info` with MediaBrowser token | `POST /Library/Refresh` |
| Trakt | `GET /users/me` with Trakt headers | No-op |

**Trakt OAuth flow:**
1. `POST /trakt/oauth/authorize` — client provides `client_id` + `redirect_uri`, receives Trakt authorize URL.
2. User approves in browser → redirected back with `code`.
3. `POST /trakt/oauth/callback` — exchanges `code` for access/refresh tokens, stores in connection settings.
4. `POST /trakt/oauth/refresh/{id}` — refreshes expired access token using stored refresh token.

**Trakt sync:**
- **Watched:** Fetches `/sync/watched/movies` + `/sync/watched/shows`. Optional `MediaArchiver` auto-archives watched items in libraries.
- **Collection:** Fetches `/sync/collection/movies` + `/sync/collection/shows`. Returns counts.
- **Watchlist:** Fetches `/users/me/watchlist/movies` + `/users/me/watchlist/shows`. Returns counts.

**Library refresh (NotifyAll):** On import events, iterates all enabled connections with `notifyOnImport=true`, calls provider's `NotifyLibraryUpdate` in parallel goroutines.

Connect subscribes only to `imports.completed`, not download completion or failed
imports. This is a media-server library refresh, not a user-facing push
notification; Discord and other notification connections are separate.
For Plex, configure `provider: "plex"`, `enabled: true`,
`notify_on_import: true`, `settings.host` (an absolute HTTP(S) server URL, without
embedded credentials, query, or fragment), and `settings.api_key` (the Plex token).
Loom requests `GET /library/sections` as XML and then
`GET /library/sections/{id}/refresh`, authenticating each request with the
`X-Plex-Token` header. All returned sections are refreshed once; there is no
configured section selection or import-path mapping, and no `path` query is sent.
Missing/invalid configuration, absent or invalid section IDs, network failures,
and unsuccessful HTTP statuses are reported as errors. Redirects are rejected to
avoid forwarding the token. The connection test checks `/identity` only; passing
it does not prove the token can list or refresh libraries.

**Expected outcomes:**
- Plex/Emby/Jellyfin: library auto-refreshes when new media is imported.
- Trakt: watched status syncs, watched items auto-archive, watchlist syncs.

**Possible failures:**
- Media server unreachable → refresh logged as warning, does not block import.
- Trakt OAuth expired → needs manual re-auth or refresh.
- Trakt API rate limits.

---

### 3.13 Notifications

**What it does:** Sends notifications on system events to various channels via a dispatcher with worker pool and retry.

**API endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/notifications` | List all notification connections |
| `POST` | `/api/v1/notifications` | Create connection |
| `GET` | `/api/v1/notifications/history` | List notification history |
| `POST` | `/api/v1/notifications/test` | Test config without saving |
| `GET` | `/api/v1/notifications/{id}` | Get connection |
| `PUT` | `/api/v1/notifications/{id}` | Update connection (pointer fields for partial update) |
| `DELETE` | `/api/v1/notifications/{id}` | Delete connection |
| `POST` | `/api/v1/notifications/{id}/test` | Test saved connection |

**Supported services:**

| Type | Transport | Key settings |
|------|-----------|-------------|
| `discord` | Webhook embed POST | `webhookURL` |
| `slack` | Webhook blocks POST | `webhookURL` |
| `telegram` | Bot API sendMessage | `botToken`, `chatID` |
| `email` | SMTP | `host`, `port` (default 587), `from`, `to`, `username`, `password`, `tls` |
| `webhook` | Generic JSON POST | `webhookURL` |
| `gotify` | REST API | `serverURL`, `apiKey` |
| `pushover` | REST API | `apiKey`, `userKey` |
| `apprise` | REST API | `serverURL` |
| `ntfy` | REST API | `serverURL`, `topic` (appended to URL path) |

**Event types and triggers:**

| EventType | Bus topic | Trigger |
|-----------|-----------|---------|
| `on_grab` | `downloads.queued` | Release sent to download client |
| `on_download` | `downloads.completed`, `imports.completed` | Download or import completed |
| `on_upgrade` | — | Quality upgrade imported |
| `on_rename` | — | Media file renamed/moved |
| `on_delete` | — | Media deleted |
| `on_health_issue` | `downloads.stalled`, `downloads.failed`, `imports.failed` | Health problem detected |
| `on_application_update` | — | New Loom version available |
| `on_test` | — | Manual test send |

**Connection data model:**

| Field | Type | Description |
|-------|------|-------------|
| `id` | string | Auto-generated |
| `name` | string | Display name |
| `type` | ConnectionType | Service type (see above) |
| `enabled` | bool | Whether connection is active |
| `settings` | ConnectionSettings | Service-specific credentials |
| `onGrab`…`onApplicationUpdate` | bool | Per-event subscription flags |
| `tags` | []string | Tag-based filtering |

**Dispatcher flow:**
1. `Start()` subscribes to 6 event bus topics, launches 4 worker goroutines.
2. Bus event → `handleEvent()` maps topic to `EventType` via `topicEventMap`.
3. `formatEvent()` renders `Notification{Title, Message, Data}` from event payload.
4. Loads all connections, filters to enabled + subscribed for the event type.
5. Enqueues `dispatchJob` per matching connection to buffered channel (cap 64).
6. Worker picks job, applies template override if configured, picks sender by type.
7. Sends with 15-second timeout context.
8. On failure: retries up to 3 times with exponential backoff (2s, 4s, 8s).
9. Logs history entry (success or failure) via `LogHistory`.

Discord sends are serialized per webhook across notifications and connection
tests. On HTTP 429, the sender retries up to three times using the JSON
`retry_after` value in seconds (including fractional seconds), falling back
to `Retry-After`, then `X-RateLimit-Reset-After`, or one second if none is
usable. When a response reports `X-RateLimit-Remaining: 0`, subsequent sends
wait for `X-RateLimit-Reset-After`. These waits respect the send context's
deadline; dispatcher sends still have the 15-second timeout described above.

**Template system:**
- Default templates per event type (e.g., `Grabbed: {{.Title}} ({{.Year}}) — {{.Quality}} from {{.Indexer}}`).
- Per-connection `TemplateOverride` field for custom Go `text/template` messages.
- Available variables: `Title`, `Year`, `Quality`, `Indexer`, `Size`, `EventType`, `MediaType`.

**Expected outcomes:**
- Notifications sent in parallel via worker pool to all matching connections.
- History log shows past notifications with success/failure status.
- Test send verifies configuration.

**Possible failures:**
- Service unreachable → retried 3 times, then logged as permanent failure in history.
- Invalid webhook URL or API token → sender returns error.
- Rate limiting by notification service → retry may succeed on backoff.

---

### 3.14 Proxies

**What it does:** Manages proxy servers (HTTP, HTTPS, SOCKS5, FlareSolverr) that indexers can route traffic through. Provides a `TransportProvider` abstraction that indexer HTTP clients use to transparently route requests via configured proxies.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/proxies` | List all proxies |
| POST | `/api/v1/proxies` | Create proxy |
| GET | `/api/v1/proxies/{id}` | Get proxy by ID |
| PUT | `/api/v1/proxies/{id}` | Replace proxy |
| PATCH | `/api/v1/proxies/{id}` | Partial update proxy |
| DELETE | `/api/v1/proxies/{id}` | Delete proxy (fails if in use) |
| POST | `/api/v1/proxies/{id}/test` | Test proxy connectivity |

**Data Model:**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Auto-generated from kind + name |
| name | string | Display name (required) |
| kind | enum | `http`, `https`, `socks5`, `flaresolverr` |
| config | object | Kind-specific configuration |
| enabled | bool | Whether proxy is active |
| created_at | datetime | Creation timestamp |
| updated_at | datetime | Last update timestamp |

**Proxy Kinds & Config:**

- **http/https:** `host` (required), `port` (required), `username`, `password`
- **socks5:** `host` (required), `port` (required), `username`, `password`
- **flaresolverr:** `url` (required), `max_timeout` (seconds, default 60)

**Error Handling:**

- Validation errors (missing kind/name, invalid config) → 400 `invalid_config`
- Proxy not found → 404 `not_found`
- Delete when in use by indexers → 409 `in_use` (response includes indexer IDs)
- Database/internal errors → 500 `internal`

**Transport Integration:**

The `TransportProvider` caches `http.Transport` instances per proxy ID. When an indexer is configured with a proxy ID, all HTTP requests for that indexer are routed through the corresponding proxy. The provider invalidates cached transports on proxy create/replace/patch to pick up configuration changes.

**Expected outcomes:**
- Indexer traffic transparently routed through configured proxy.
- FlareSolverr proxies handle Cloudflare-protected sites.
- Proxy deletion blocked when indexers reference it (referential integrity).
- Transport cache invalidated on proxy config changes.

**Possible failures:**
- Proxy unreachable → indexer searches fail with transport error.
- Authentication failure → 407 from upstream proxy.
- FlareSolverr timeout → falls back to error after `max_timeout` seconds.
- Attempting to delete a proxy in use → 409 with list of dependent indexers.

---

### 3.15 Sources (RSS & Scraper)

**What it does:** Manages user-configured content sources — both RSS feeds and web scrapers. Sources are periodically synced to discover new releases, with items stored in the `rss_items` table for deduplication and downstream processing.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/rss/sources` | List all sources |
| POST | `/api/v1/rss/sources` | Create source |
| GET | `/api/v1/rss/sources/{id}` | Get source by ID |
| PUT | `/api/v1/rss/sources/{id}` | Replace source |
| PATCH | `/api/v1/rss/sources/{id}` | Partial update |
| DELETE | `/api/v1/rss/sources/{id}` | Delete source |
| POST | `/api/v1/rss/sources/{id}/test` | Test source (returns preview items) |

**Data Model (UserSource):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Auto-generated from type + name |
| name | string | Display name (required) |
| type | enum | `rss` or `scraper` |
| enabled | bool | Whether source is active for sync |
| config | object | Type-specific configuration |
| last_sync_at | datetime | Last successful sync timestamp |
| created_at | datetime | Creation timestamp |
| updated_at | datetime | Last update timestamp |

**Source Types & Config:**

- **rss:** `url` (required), `auth_type` (none/basic/apikey), `username`, `password`, `api_key`
- **scraper:** `url` (required), `selector_type` (css/xpath, required), `item_selector` (required), `title_selector` (required), `link_selector`, `published_selector`, `pagination` object (type: none/page_number/offset, page_param, offset_param, page_size), `auth_type`, credentials

**Sync Architecture:**

- `SyncManager` registers enabled sources and periodically calls `Fetch()` on each
- Items are deduplicated by GUID + source_id combination (INSERT OR IGNORE)
- Failed individual source syncs are logged but don't block other sources
- Stats tracked: total syncs, successful/failed syncs, items stored/deduped, last sync time
- Cleanup job removes items older than configured retention

**Error Handling:**

- Source not found → 404 `not_found`
- Validation errors (missing name/type/config, invalid config) → 400 `invalid_request` / `invalid_config`
- Name conflict → 409 `name_exists`
- Internal/DB errors → 500 `server_error`

**Test Endpoint:**
Returns `{ success: true/false, items: [...], count: N }` with up to 5 preview items from a live fetch, allowing users to validate their source configuration before enabling sync.

---

### 3.16 Rolling Search

**What it does:** Background scheduler that periodically searches indexers for missing library items (movies and episodes) in small, quota-aware batches. Ensures media is eventually found without manual intervention.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/rolling-search/status` | Get scheduler status |
| POST | `/api/v1/rolling-search/trigger` | Trigger immediate search run |
| GET | `/api/v1/rolling-search/config` | Get configuration |
| PUT | `/api/v1/rolling-search/config` | Update configuration |

**Configuration (RollingSearchConfig):**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| enabled | bool | true | Whether scheduler is active |
| intervalHours | int | 12 | Hours between search cycles |
| batchSize | int | 5 | Items to search per cycle |
| minResearchDays | int | 7 | Min days before re-searching an item |
| maxSearchesPerDay | int | 100 | Per-indexer daily quota limit |

**Status Response (RollingSearchStatus):**

| Field | Type | Description |
|-------|------|-------------|
| running | bool | Whether scheduler is currently active |
| lastRunAt | datetime | Last completed run timestamp |
| nextRunAt | datetime | Next scheduled run timestamp |
| itemsSearched | int | Total items searched since boot |
| itemsInQueue | int | Items eligible for search |
| quotaUsage | map | Per-indexer search attempts in the last 24 hours |

**Search Logic:**
1. Each cycle splits batch 50/50 between movies and episodes
2. `GetCandidates` returns items not searched within `minResearchDays`
3. For each candidate, runs the full search-and-grab engine against eligible
   indexers. Every admitted indexer query consumes quota, including ID/title
   fallbacks and alternate-title queries; failed provider attempts still count.
4. Records a timestamp in `search_state` only after a successful search outcome,
   including a successful search with no acceptable results. Failed, cancelled,
   or quota-blocked candidates stay eligible for retry.
5. Quota admission is atomic per indexer over a rolling 24-hour window. Usage is
   in memory and resets on restart. This rolling-search budget does not limit
   manual searches or share a budget across definitions of the same provider.

**Expected outcomes:**
- Missing media eventually discovered without manual intervention.
- Indexers protected from overload via per-indexer daily quotas.
- Upgrades happen as better releases appear on indexers.

**Possible failures:**
- All indexers quota-exhausted → searches skipped (logged at debug level).
- Indexer errors → individual candidate search fails, others continue.

---

### 3.17 Calendar

**What it does:** Provides a unified calendar view of media release dates — movie releases (theatrical, digital, general) and episode air dates within a specified date range.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/calendar` | List calendar events in date range |

**Query Parameters:**

| Param | Type | Default | Description |
|-------|------|---------|-------------|
| start | string (YYYY-MM-DD) | First of current month | Range start |
| end | string (YYYY-MM-DD) | Last of current month | Range end |
| timezone | string (IANA timezone) | UTC | Browser timezone used to place timestamped episodes on local calendar days |

**Response Model (Event):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Media item ID |
| title | string | Display title (for episodes: "Series - S01E02 - Title") |
| type | enum | `movie`, `episode`, or `album` |
| releaseType | string | `release`, `theatrical`, or `digital` (movies only) |
| date | string | Event date (YYYY-MM-DD) |
| airDateUtc | string | Actual episode airing instant, when known |
| status | enum | `missing`, `downloaded`, `unaired`, `unreleased`, `searching`, `grabbed`, `downloading`, or `importing` |
| monitored | bool | Whether the movie, episode, or album is monitored |
| year | int | Release year (movies only) |
| seriesTitle | string | Parent series title (episodes only) |
| seriesId | string | Parent series ID for opening its detail drawer (episodes only) |
| season | int | Season number (episodes only) |
| episode | int | Episode number (episodes only) |
| episodeTitle | string | Individual episode title (episodes only) |

**Logic:**
- Movies: queries `movies` table for rows where `release_date`, `theatrical_date`, or `digital_date` falls within range. A single movie can produce up to 3 events (one per release type, only for dates within range).
- Episodes: queries `episodes` joined with `series` and `seasons` for rows where `air_date` is within range.
- Available movie statuses and episode files map to `downloaded` (displayed as **Available**). Downloading and importing are not treated as available. Active workflow states enrich movie and episode events; files already available take precedence. Monitoring is reported independently.
- Episode availability respects the actual airing instant when known, falling back to the date-only airing day.
- Selecting a movie or episode opens its existing full detail drawer without leaving the calendar, including search and download actions. Busy days can expand to show all entries. Status labels refresh every 30 seconds.

**Expected outcomes:**
- Month/range view showing all release dates for monitored content.
- Missing items visible for manual triggering of searches.

---

### 3.18 Sync Profiles

**What it does:** Controls which indexers and categories a connected app (Radarr/Sonarr compatibility layer) can see. Allows filtering the indexer set per connected application.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/sync-profiles` | List all sync profiles |
| POST | `/api/v1/sync-profiles` | Create sync profile |
| GET | `/api/v1/sync-profiles/{id}` | Get profile by ID |
| PUT | `/api/v1/sync-profiles/{id}` | Update profile (partial) |
| DELETE | `/api/v1/sync-profiles/{id}` | Delete profile |

**Data Model (SyncProfile):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Auto-generated UUID |
| name | string | Display name (required) |
| app_type | string | Target app type (e.g. "radarr", "sonarr") |
| enabled | bool | Whether profile is active (default: true) |
| indexers | array | List of `{ indexer_id, enabled }` mappings |
| categories | array | List of `{ category, mapped_to }` mappings |
| created_at | datetime | Creation timestamp |
| updated_at | datetime | Last update timestamp |

**Database:** `sync_profiles`, `sync_profile_indexers`, `sync_profile_categories`

---

### 3.19 Download Safety / Manual Review

**What it does:** Two-layer protection system: (1) automated pre-download validation that checks releases for dangerous extensions, suspicious patterns, and size anomalies, and (2) a manual review queue for releases that pass validation with warnings. The same queue holds quality downgrades: imports that would replace a better existing file (kind `quality_downgrade`). Approving one retries its workflow and import jobs; rejecting it fails the import for that file.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/reviews` | List pending reviews |
| GET | `/api/v1/reviews/count` | Count pending reviews |
| POST | `/api/v1/reviews/{id}/approve` | Approve a review |
| POST | `/api/v1/reviews/{id}/reject` | Reject a review |

**Data Model (Review):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | UUID |
| kind | string | Empty for safety reviews, `quality_downgrade` for downgrade approvals |
| workflow_id | string | Workflow to retry after a downgrade approval |
| media_type | string | "movie" or "episode" |
| media_id | string | Associated media item ID |
| download_path | string | Path of the release |
| reason | string | Why manual review was triggered |
| status | enum | `pending`, `approved`, `rejected` |
| created_at | datetime | When review was created |
| resolved_at | datetime | When review was approved/rejected |

**Pre-Download Validation (ReleaseValidator):**

Checks performed before any download grab:
- **Dangerous extensions** — blocks .exe, .bat, .cmd, .msi, .scr, .pif, .vbs, .js, .ps1, etc.
- **Suspicious patterns** — flags releases containing "password", "virus", "crack", "keygen", "patch"
- **Size anomalies** — blocks movies outside 50MB–100GB range

Severity levels:
- `block` → release rejected outright, never grabbed
- `warning` → release flagged, creates manual review entry

**Post-Import Validation (PostValidator):**
Runs after import to verify file integrity and flag issues.

**Error Handling:**
- Review not found or already resolved → 404
- Database errors → 500

**Audit Integration:**
All review create/approve/reject actions logged to audit log with full context.

**Database:** `manual_review`

---

### 3.20 Blocklist

**What it does:** Prevents specific releases from being grabbed again. Releases are blocklisted by their content hash, so even if they appear on a different indexer they'll be skipped.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/blocklist` | List all blocklisted releases |
| DELETE | `/api/v1/blocklist` | Clear entire blocklist |
| DELETE | `/api/v1/blocklist/{id}` | Remove single entry |
| POST | `/api/v1/blocklist/check` | Check releases (`{releases:[{title, infohash, magnet}]}`) → `{blocked:[bool]}` |

**Data Model (BlocklistEntry):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Entry ID |
| title | string | Release title |
| indexer_id | string | Indexer where release was found |
| release_hash | string | Content hash for matching |
| reason | string | Why it was blocklisted |
| created_at | datetime | When blocklisted |

**Integration:**
- `IsReleaseBlocked(title, infohash)` is checked during automatic and interactive search evaluation; matches are rejected with reason `blocklisted` (by infohash, title hash or case-insensitive title)
- Entries created automatically when a download stalls or fails
- Interactive search hides blocklisted releases. Enabling **Ignore blocklist** in the search dialog shows them with a *Blocklisted* badge and allows grabbing them
- Grabs via `POST /api/v1/download-clients/{id}/items` are rejected with `409 blocklisted` unless the body sets `"ignore_blocklist": true`; `POST /api/v1/autosearch/evaluate` accepts the same flag
- Uses `INSERT OR REPLACE` for idempotent additions

**Database:** `blocklist`

---

### 3.21 Remote Path Mappings

**What it does:** Maps paths between the download client's filesystem and Loom's filesystem, enabling setups where the download client runs on a different machine or in a different container.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/download-clients/remote-path-mappings` | List all mappings |
| POST | `/api/v1/download-clients/remote-path-mappings` | Create mapping |
| DELETE | `/api/v1/download-clients/remote-path-mappings/{id}` | Delete mapping |

**Data Model (RemotePathMapping):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | UUID |
| client_id | string | Associated download client ID (required) |
| remote_path | string | Path prefix as seen by download client (required) |
| local_path | string | Equivalent path on Loom's filesystem (required) |
| created_at | datetime | Creation timestamp |

**Usage:** During import, if a download's reported path starts with `remote_path`, it's rewritten to start with `local_path` before file operations. Applied automatically based on the download client's ID.

**Database:** `remote_path_mappings`

---

### 3.22 Language Profiles

**What it does:** Configures preferred audio/subtitle language priority for media search and quality evaluation.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/languages` | List all known languages |
| GET | `/api/v1/language-profiles` | List all profiles |
| POST | `/api/v1/language-profiles` | Create profile |
| GET | `/api/v1/language-profiles/{id}` | Get profile |
| PUT | `/api/v1/language-profiles/{id}` | Update profile |
| DELETE | `/api/v1/language-profiles/{id}` | Delete profile |

**Data Model (LanguageProfile):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | Slugified from name |
| name | string | Display name (required) |
| languages | array | Ordered list of language preferences |
| cutoff_language | string | Minimum acceptable language |
| upgrade_allowed | bool | Whether to upgrade for better language match |

**Database:** `language_profiles`

---

### 3.23 Anime Handling

**What it does:** Manages anime-specific episode numbering (absolute vs season-based vs AniDB) and provides release name parsing for anime groups/fansub conventions.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/anime/preferences/{seriesId}` | Get anime preferences for series |
| PUT | `/api/v1/anime/preferences/{seriesId}` | Set anime preferences |
| GET | `/api/v1/anime/mappings/{seriesId}` | Get episode number mappings |
| PUT | `/api/v1/anime/mappings/{seriesId}` | Replace episode mappings |
| POST | `/api/v1/anime/parse` | Parse anime release name |
| GET | `/api/v1/anime/groups` | List known fansub groups |

**Numbering Schemes:** `absolute`, `season`, `anidb`

**Episode Mappings:** Explicit mapping between absolute episode numbers and season/episode pairs. Validated before persistence.

**Database:** `anime_preferences`, `anime_mappings`

---

### 3.24 Alternate Titles

**What it does:** Associates alternate/foreign titles with movies and series for improved search matching. During import, the AltTitleMatcher compares parsed release titles against stored alternate titles to identify media that wouldn't match on primary title alone.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/alt-titles?media_id=X&media_type=Y` | List alt titles for media |
| POST | `/api/v1/alt-titles` | Create alt title |
| DELETE | `/api/v1/alt-titles/{id}` | Delete alt title |

**Data Model (AltTitle):**

| Field | Type | Description |
|-------|------|-------------|
| id | string | UUID |
| media_id | string | Associated movie/series ID (required) |
| media_type | string | "movie" or "series" (required) |
| title | string | The alternate title (required) |
| language | string | Language code (optional) |
| source | string | Where the title came from (e.g. "tmdb", "manual") |

**Database:** `alternate_titles`

---

### 3.25 Season Packs

**What it does:** Handles season pack downloads that contain multiple episodes. During import, the unpacking spec identifies season packs and extracts individual episodes for proper file organization.

**Database:** `season_pack_history`

**Integration:** Works with the import pipeline (`spec_unpacking.go`) to detect season packs and match contained episodes to the correct series/season.

---

### 3.26 Media Info & Naming

**What it does:** Parses release names to extract structured metadata and manages user preferences for file naming/import behavior.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/media-info/preferences` | Get media preferences |
| PUT | `/api/v1/media-info/preferences` | Update media preferences |
| POST | `/api/v1/media-info/parse` | Parse a release name |

**Parse Result:**
Extracts from release names: quality, codec, source, resolution, group name, audio info, edition, year, proper/repack flags, and more.

**Media Preferences:**
- Import mode (copy, move, hardlink)
- Preferred audio codecs (ordered list)
- Preferred subtitle languages
- Naming templates for movies and episodes

**Database:** `naming_config`

---

### 3.27 Events & Audit Log

**What it does:** Structured event trail recording all significant system actions for debugging, compliance, and user visibility.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/system/audit-log` | Paginated list with filters |

**Query Parameters:**

| Param | Type | Description |
|-------|------|-------------|
| category | string | Filter by category (e.g. "safety", "download", "library") |
| event_type | string | Filter by event type (e.g. "review.created", "download.grabbed") |
| level | string | Filter by level (info, warn, error) |
| entity_type | string | Filter by entity type (e.g. "movie", "review") |
| entity_id | string | Filter by entity ID |
| since | string | Start timestamp |
| until | string | End timestamp |
| limit | int | Page size |
| offset | int | Pagination offset |

**Entry Fields:**
- `id`, `category`, `event_type`, `message`, `detail` (JSON), `entity_type`, `entity_id`, `level`, `source`, `created_at`

**Events logged:**
- Configuration changes, media additions/deletions
- Download events (grab, complete, fail)
- Safety/review state transitions
- System health changes

**Database:** `audit_log`

---

### 3.28 Dashboard

**What it does:** Home page with system overview and quick actions.

**Displays:**
- Media counts (movies, TV shows)
- Indexer count and health summary
- Download client count
- Active downloads with progress
- Storage usage per library
- System health issues
- Onboarding cards for fresh installs

**Quick actions:**
- Add Movie
- Add Series
- Search All (trigger search for all missing)
- RSS Sync

---

### 3.29 System / Health / Diagnostics

**What it does:** Provides health checks, readiness probes, metrics, and system status for operational monitoring.

**API Endpoints:**

| Method | Path | Description |
|--------|------|-------------|
| GET | `/healthz` | Basic health check (always 200 if process is alive) |
| GET | `/livez` | Liveness probe (same as healthz) |
| GET | `/readyz` | Readiness probe (checks DB connectivity) |
| GET | `/metrics` | Prometheus metrics endpoint |
| GET | `/api/v1/system/status` | Version, commit hash, uptime, build info |
| GET | `/api/v1/system/health/*` | Component-level health details (indexers, clients, storage) |
| GET | `/debug/pprof/*` | Go profiling endpoints (when debug mode enabled) |

**Health Monitor:**
- Tracks per-component health (indexers, download clients, storage)
- Surfaces issues via the dashboard and API

---

### 3.30 Compatibility Shims (arr-compat)

**What it does:** Wire-compatible API endpoints that mimic Radarr v3, Sonarr v3, and Prowlarr v1 APIs.

**Routes:**
- `/compat/radarr/api/v3/*`
- `/compat/sonarr/api/v3/*`
- `/compat/prowlarr/api/v1/*`

**Purpose:** Allows tools like Overseerr, Ombi, and Tautulli to interact with Loom as if it were the original *arr apps.

---

### 3.31 System Logs

**What it does:** Captures application-level `slog` output (info, warn, error messages from every subsystem) into an in-memory ring buffer and a persistent database table. Provides a real-time streaming endpoint (SSE) and a paginated history API, surfaced in the UI under **Settings → System**.

**Why it exists:** The existing Events / Audit Log (§3.27) records domain-level actions (e.g. "download grabbed", "library scanned"). System Logs capture the underlying application log stream — startup messages, HTTP request errors, internal state transitions, background-job output — giving users without OTLP infrastructure visibility into what Loom is doing.

**Architecture:**
```
slog.Logger
  └─ CaptureHandler (wraps redactingHandler)
       ├─ Console output (unchanged — stdout, JSON/text)
       ├─ RingBuffer (in-memory, 5,000 entries, SSE fan-out)
       └─ BatchWriter → system_logs DB table (async, non-blocking)
```

**Capture level:** Independent of the console log level. Defaults to `warn` but can be changed at runtime via the API or UI (debug / info / warn / error). Lowering it to `debug` captures everything; raising it to `error` captures only errors.

**Workflow correlation:** Every log entry can carry an optional `workflow_id`. The `CaptureHandler` extracts this from `context.Context` (set by the workflow engine at each entry point) or falls back to scanning slog attributes for `"workflow_id"` / `"id"` keys. This enables "show me all logs for workflow X" queries.

**API:** `/api/v1/system/logs`

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/system/logs` | Paginated list with filters: `level`, `search`, `workflow_id`, `since`, `until`, `limit`, `offset` |
| GET | `/api/v1/system/logs/stream` | SSE real-time stream. Optional `workflow_id` query param to filter. |
| GET | `/api/v1/system/logs/config` | Get current capture level |
| PUT | `/api/v1/system/logs/config` | Update capture level at runtime (`{"capture_level":"info"}`) |
| DELETE | `/api/v1/system/logs` | Clear all persisted log entries |

**Storage:**
- **Ring buffer:** Fixed-size circular buffer (default 5,000 entries). SSE clients subscribe here for low-latency streaming. Drop-on-full semantics for slow consumers.
- **Database:** `system_logs` table with indexes on `timestamp`, `level`, `workflow_id`. Batch-inserted asynchronously (flush every 500ms or 100 entries). Pruned daily (default retention: 7 days).

**UI locations:**
- **Settings → System** tab: full log viewer with live/history modes, level filter, text search, capture level config, and clear button.
- **Workflow Detail → Logs** tab: shows only logs for that specific workflow, with real-time streaming for active workflows.

**Expected outcomes:**
- Users can view real-time application activity without SSH or OTLP.
- Workflow failures can be diagnosed by switching to the Logs tab on the workflow detail page.
- Capture level can be temporarily lowered to `debug` for troubleshooting, then raised back.

**Possible failures:**
- Ring buffer overflow: oldest entries silently dropped (by design).
- DB write failure: logged to console but does not block the application.
- SSE disconnection: browser EventSource auto-reconnects.

---

### 3.32 Media Requests

Authenticated users can request movies, series, and artists; admins approve or
reject them. Approval adds or links a monitored library entry and starts
acquisition for newly added media. Merely adding a catalog entry does not mean
its files are available.

Requests progress through `pending`, `approving`, and `approved`, or terminate
as `rejected` or `failed`. Approved requests become `available` after imported
file records demonstrate fulfillment. Reconciliation runs at startup, after
approval, and once per minute, covering automatic imports, manual imports,
library scans, and missed transitions across restarts.

- Movies need a non-deleted movie and file record.
- Series need an episode file and no missing currently aired monitored episodes
  in monitored seasons. Future airing timestamps do not block completion;
  unknown dates are treated as due.
- Artists need imported monitored tracks on selected releases and no incomplete
  currently released monitored albums. Missing selected-release track metadata
  prevents completion; future albums do not block it.

`available` records fulfillment; it does not promise continued availability
after file removal, quality cutoff, or visibility on an external media server.
Global per-user movie, series, and music limits must all be non-negative;
zero means unlimited. Admins bypass request quotas.

See [the request roadmap](./roadmap/phase-2-media-requests.md) for the distinction
between implemented behavior and expanded request-management proposals.

---

## 4. Process Flows

### 4.1 Manual Search & Grab Flow

```
User clicks "Search" on a movie/series
        │
        ▼
POST /api/v1/indexers/search
        │
        ▼
┌───────────────────────────────┐
│  For each healthy indexer:    │
│  - Apply rate limits          │
│  - Query via Newznab/Torznab  │
│  - Timeout after configured   │
│    duration                   │
│  - Log query in search_query_log
└───────────┬───────────────────┘
            │
            ▼
   Aggregate results
   Parse release names
   Score each result
            │
            ▼
   Display results to user
   (sorted by score)
            │
            ▼
   User selects a release
            │
            ▼
POST /api/v1/download-clients/{id}/items
   (grab release → send to client)
            │
            ▼
   Workflow created: state = "grabbed"
   Active grab record created
   Notification: "Grab" event fired
```

### 4.2 Automated Search & Grab Flow

```
Trigger: Rolling search scheduler
         OR "Search All" button
         OR import list adds new media
         OR RSS sync finds match
                │
                ▼
POST /api/v1/autosearch
                │
                ▼
┌─────────────────────────────────────────┐
│  AutoSearch Engine.SearchAndGrab:       │
│  1. Check no active workflow exists     │
│  2. Load quality profile               │
│  3. Load quality definitions           │
│  4. Build allowed tiers + format scores│
│  5. Parse existing file quality        │
│  6. Search all healthy indexers        │
│  7. Evaluate each result:              │
│     - Parse release name              │
│     - Check quality tier allowed      │
│     - Check if upgrade over existing  │
│     - Calculate composite score       │
│     - Apply custom format scores      │
│  8. Sort by score, pick best          │
│  9. Grab via download client          │
│  10. Create workflow record           │
└─────────────────────────────────────────┘
                │
        ┌───────┴────────┐
        ▼                ▼
   Results found    No results
   Best grabbed     Media stays
   Workflow created "missing"
```

### 4.3 Download Lifecycle Flow

```
Release grabbed → sent to download client
        │
        ▼
   Download client starts download
   Workflow state: "downloading"
        │
        ▼
┌──────────────────────────────────┐
│  Download Monitor (periodic):    │
│  - Sweep all clients            │
│  - Compare items vs active_grabs│
│  - Detect state changes         │
└──────────┬───────────────────────┘
           │
     ┌─────┴──────────┬──────────────┐
     ▼                ▼              ▼
  Completed        Stalled        Failed
     │                │              │
     ▼                ▼              ▼
  Emit            Emit           Emit
  "completed"     "stalled"      "failed"
  event           event          event
     │                │              │
     ▼                ▼              ▼
  Trigger         Flag for       Retry or
  import          retry/manual   blocklist
  workflow        intervention
```

### 4.4 Import / Post-Download Flow

```
Download completed event received
        │
        ▼
   Workflow transitions to "post_download"
        │
        ▼
┌──────────────────────────────────────┐
│  Post-download processing:           │
│  1. Apply remote path mappings      │
│  2. Locate completed files          │
│  3. Parse file info (mediainfo)     │
│  4. Match to media item             │
│  5. Apply naming conventions        │
│  6. Move/copy/hardlink to library   │
│     (based on import mode setting)  │
│  7. Update media status → available │
│  8. Record in import_history        │
│  9. Clean up grab records           │
│  10. Notify Connect (Plex refresh)  │
│  11. Fire "Download" notification   │
└──────────────────────────────────────┘
        │
   ┌────┴────┐
   ▼         ▼
Success    Failure
   │         │
   ▼         ▼
Workflow   Workflow
→ completed → failed
             │
             ▼
          Can retry
```

**⚠️ Known issue:** This flow is the area with the most reported problems. The post-download → import transition may not complete reliably. See §6.

### 4.5 Import List Sync Flow

```
Background sync (every 60 seconds)
   OR manual "Sync Now"
        │
        ▼
┌───────────────────────────────────┐
│  SyncManager.SyncList:            │
│  1. Fetch items from provider     │
│     (Trakt/IMDb/TMDb/Plex/RSS)   │
│  2. Resolve Trakt creds from      │
│     Connect service               │
│  3. Auto-fill TMDb API key        │
│  4. For each item:                │
│     a. Check exclusion list       │
│     b. Skip if excluded           │
│     c. Upsert into import items   │
│  5. Update last_sync timestamp    │
│  6. Process pending items:        │
│     a. Lookup in TMDB metadata    │
│     b. Create movie/series record │
│     c. Assign to library          │
│     d. Optionally trigger search  │
└───────────────────────────────────┘
```

### 4.6 Trakt OAuth & Sync Flow

```
User configures Trakt connection
        │
        ▼
Enter Client ID + Client Secret
Click "Save & Authorize"
        │
        ▼
POST /api/v1/connect/trakt/oauth/authorize
   → returns authorize_url
        │
        ▼
Browser opens Trakt authorization page
User approves application
        │
        ▼
Trakt redirects to /settings/trakt/callback?code=...
        │
        ▼
Callback page extracts code
Redirects to /settings?trakt_code=...
        │
        ▼
Settings page auto-populates code field
User clicks "Complete Authorization"
        │
        ▼
POST /api/v1/connect/trakt/oauth/callback
   → exchanges code for access_token + refresh_token
   → stores tokens in connection settings
        │
        ▼
Connection status: "connected"
Sync endpoints now available:
   POST /trakt/sync/watched/{id}
   POST /trakt/sync/collection/{id}
   POST /trakt/sync/watchlist/{id}
```

### 4.7 Library Scan Flow

```
User clicks "Scan Library"
        │
        ▼
POST /api/v1/libraries/{id}/scan
  → returns 202 Accepted immediately
  → scan runs in background goroutine
        │
        ▼
┌────────────────────────────────────┐
│  libraries.Scanner.ScanLibrary:    │
│  1. Walk filesystem under library  │
│     path recursively               │
│  2. Skip hidden directories        │
│  3. Index video files (.mkv, .mp4, │
│     .avi, etc.) into library_files │
│     via UpsertFile (ON CONFLICT    │
│     updates size + last_scanned)   │
│  4. Delete stale files not seen    │
│     since scan start               │
│  5. Compute disk space stats       │
└────────────────────────────────────┘
        │
        ▼
Library shows updated file counts
Dashboard shows updated storage stats

Note: The libraries scanner only indexes
files. Matching files to movie/series
records and parsing media info is handled
separately by the media scanner
(internal/scanner/).
```

---

## 5. User Journeys

### 5.1 First-Time Setup

1. **Deploy Loom** — run Docker container or binary.
2. **Setup wizard** — browser redirects to `/setup` on first visit.
3. **Create account** — set username and password.
4. **Add a library** — Settings → Libraries → Add → browse filesystem → set path and media type.
5. **Add a download client** — Settings → Download Clients → Add → configure qBittorrent/Transmission/etc → test connection.
6. **Add indexers** — Indexers page → Add from catalogue → enter API key → test.
7. **Create a quality profile** — Quality Profiles page → create profile → set allowed qualities and cutoff.
8. **Add media** — Movies or Series page → search TMDB → add to library.
9. **Verify** — Dashboard should show counts; trigger a manual search to verify the pipeline works.

### 5.2 Adding a Movie and Getting It Downloaded

1. Navigate to **Movies** page.
2. Click **Add Movie**.
3. Search by title → select from TMDB results.
4. Choose library, quality profile, and whether to monitor.
5. Optionally check "Search on add" to immediately trigger search.
6. Movie appears in list as "Missing" (yellow) or "Searching" if auto-search triggered.
7. **If auto-search:** workflow created → searches indexers → grabs best result → sends to download client → monitor detects completion → import moves file to library → status becomes "Available" (green).
8. **If manual search:** click movie → click Search → view results → click Grab on preferred release → same flow from step 7.
9. Check **Workflows** page to monitor pipeline progress.
10. Check **Activity** page to see download progress in client.

### 5.3 Adding a TV Series

1. Navigate to **Series** page.
2. Click **Add Series**.
3. Search by title → select from TMDB results.
4. Choose library, quality profile, monitoring level (all, future, missing, none).
5. Series created with all seasons/episodes.
6. Monitored episodes eligible for automated search.
7. Same download pipeline as movies, but per-episode.
8. Season packs may satisfy multiple episodes at once.

### 5.4 Setting Up Import Lists for Hands-Free Library Building

1. Navigate to **Import Lists** page.
2. Click **Add Import List**.
3. Choose provider (e.g., Trakt Watchlist).
4. Configure credentials:
   - Trakt: uses OAuth from Connect integration (must be set up first).
   - IMDb: public list URL (`https://www.imdb.com/list/ls.../`) or watchlist URL (`https://www.imdb.com/user/ur.../watchlist/`; `p....` profile URLs also work). Lists must be public; no login or API key is needed. Loom fetches all pages through IMDb's GraphQL endpoint rather than the retired RSS service. Previously saved `rss.imdb.com/list/ls...` URLs are handled automatically. Choose **IMDb List / Chart** for chart URLs such as `https://www.imdb.com/chart/moviemeter/` (Most Popular Movies). Also supported: `/chart/tvmeter/` (Most Popular TV), `/chart/top/` (Top 250 Movies), `/chart/toptv/` (Top 250 TV), and `/chart/bottom/` (Bottom 100 Movies). URL tracking parameters can be left in place. Chart entries refresh on each sync; existing imported items are retained when they leave the chart, as with other import lists.
   - Plex: configure an enabled Plex connection in Settings → Connections with the account's Plex token, then select **Plex Watchlist**. The first enabled Plex connection is used. Create separate movie and series lists to select the appropriate library and quality profile for each. Existing Plex RSS list URLs continue to work. Sync imports items from Plex into Loom; removing an item from Plex does not remove it from Loom.
     External IMDb, TMDB, and TVDB IDs are preserved when supplied by Plex, including IDs in RSS GUID fields. Account-based sync requests external IDs explicitly and reports an error if Plex returns none, rather than importing an unidentified title.
     When Plex supplies a TMDB ID without an IMDb ID, Loom fills missing external IDs from TMDB metadata. Resync also repairs previously cached Import Lists entries without changing their imported status or artwork. IDs remain empty if neither provider has them or metadata retrieval fails.
   - TMDb: API key auto-filled from config.
5. Set target library and quality profile.
6. Enable/disable auto-search on add.
7. Save → list syncs automatically every 60 seconds.
8. New items appear in library.
9. Use **Exclusions** tab to prevent specific items from being re-added.

### 5.5 Connecting Plex / Trakt for Watched-Status Archiving

**Plex:**
1. Settings → Connect → Add → Plex.
2. Enter Plex host URL and API token.
3. Test connection.
4. When media is imported, Loom sends a library refresh to Plex.

**Trakt:**
1. Settings → Connect → Add → Trakt.
2. Enter Trakt API application Client ID and Client Secret.
3. Click "Save & Authorize" → new tab opens to Trakt.
4. Approve on Trakt → redirected back to Loom.
5. Code auto-populates → click "Complete Authorization."
6. Use sync buttons: Sync Watched, Sync Collection, Sync Watchlist.
7. Enable "Auto-archive watched" on libraries → watched movies/shows are automatically unmonitored/archived after configurable delay.

### 5.6 Monitoring and Troubleshooting Downloads

1. **Activity** page shows all active downloads across all clients.
   - Progress bars, speeds, ETA.
   - **Downloads → Active** defaults to download-client queue order (lowest position first).
     Use **Sort by** to choose Queue, Download speed (fastest first), Time to completion
     (shortest first), or Status. The arrow button reverses the order.
     Queue positions are local to each client; equal positions use client and item IDs
     for a stable order across refreshes. Clients without queue-position support
     (including the built-in torrent client) appear last in stable ID order.
     Unavailable ETAs always appear last.
   - Actions: pause, resume, remove, set priority, speed limit.
2. **Workflows** page shows pipeline state for each search operation.
   - States: searching → grabbed → downloading → importing → completed.
   - Actions: cancel, retry, delete.
3. **Workflow detail** page shows timeline of events for a single workflow.
   - **Logs tab** shows all application-level log entries correlated to this workflow.
   - For active workflows, logs stream in real-time via SSE.
4. **Settings → System** page shows the full application log stream.
   - Live mode: real-time SSE streaming with pause/resume.
   - History mode: paginated search with level and text filters.
   - Capture level can be temporarily lowered to `debug` for deep troubleshooting.
5. **Indexer Health** page shows per-indexer success rates and latency.
6. **Search Query Log** shows every search sent to indexers with timing.
7. **Download History** shows past completed/failed downloads.
8. **Blocklist** shows releases that have been blocked from future grabs.

**Common troubleshooting steps:**
- Workflow stuck at "grabbed" → download client may not be receiving the item. Check client connectivity. Check workflow Logs tab for error details.
- Workflow stuck at "downloading" → check Activity page for download progress. May be stalled.
- Workflow fails at "importing" → check remote path mappings, file permissions, disk space. Workflow Logs tab will show the import error.
- No search results → check indexer health, verify indexer has the content category.
- Unexpected behaviour → open **Settings → System**, lower capture level to `debug`, reproduce the issue, and review the log stream.

### 5.7 Quality Upgrades Over Time

1. Set up a quality profile with cutoff at e.g., Bluray-1080p.
2. Add media — initial grab may be HDTV-720p (best available).
3. Rolling search periodically re-checks monitored media.
4. When a Bluray-1080p release appears, autosearch evaluates it as an upgrade.
5. New release grabbed → downloaded → imported (replacing old file).
6. "Upgrade" notification sent.
7. Once cutoff quality reached, no more searches for that item.
8. Custom format scores can further refine: prefer DV/HDR, avoid certain groups, etc.

---

## 6. Known Limitations & Incomplete Features

| Area | Status | Notes |
|------|--------|-------|
| **End-to-end download→import pipeline** | ⚠️ Alpha | Wired through the workflow engine. Persistent file jobs, asynchronous scans, quality-profile wiring and collision/replacement fixes on `main` postdate `v0.4.1`; use copied media for testing. |
| **Grab cleanup on import** | ✅ Implemented | Post-import cleanup is wired; client outages and recovery still need real-world testing. |
| **Remote path mappings** | ✅ Implemented | The import pipeline receives the remote-path store. Mappings translate paths; they do not transfer remote files. |
| **Blocklist on failure** | ✅ Done | Stalled/failed downloads are blocklisted and skipped by search. Import failures are not blocklisted. |
| **Season pack import** | ⚠️ Partial | Per-file episode matching exists. Automated search rejects ambiguous multi-season/complete-series packs. |
| **Anime and alternate ordering** | ⚠️ Partial | Parsing/mapping helpers exist, but complete external-catalog mapping and alternate-order acquisition/import are not wired end-to-end. |
| **Wire-compat parity** | 🔴 Incomplete | Compatibility shims exist but don't cover all Radarr/Sonarr/Prowlarr endpoints. |
| **Migration tooling** | ⚠️ Partial | SQLite importers exist for selected records, not all settings/history; see the [migration guide](migration.md). |
| **Backup/restore** | ✅ Limited CLI | SQLite/config backup and restore exist. Check path/layout limits and stop the server for offline copies/restores. |
| **Kubernetes deployment** | ✅ Implemented | Helm and Flux examples exist; remote Postgres does not make the scheduler distributed. |
| **Music imports** | ⚠️ Version-dependent | Core music exists in `v0.4.1`, but download/manual audio imports and profile/track acquisition improvements require newer source. |
| **Secrets encryption at rest** | 🔴 Not started | API keys and tokens stored as plaintext in DB. |
| **Advanced RSS sync** | ⚠️ Partial | Basic RSS intake exists but full automated grab-on-match may have gaps. |

---

*Capability summary and limitations refreshed 2026-11-17. Detailed sections
have mixed ages; consult the reviewed roadmap and source before treating a
design description as a current or released guarantee.*
