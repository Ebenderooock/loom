# API

## Content warnings

`GET /api/v1/content-warnings/{movie|series}/{id}` retrieves community topic
vote totals for a local library title on demand. A successful response contains
`item` (`id`, `name`) and `topics` (`topic_id`, `topic_name`, `yes_sum`,
`no_sum`, `num_comments`). The endpoint returns 503 when not configured, 404
when the title or an unambiguous external-ID match is unavailable, and 502
when the provider request fails. Provider rate limits return 429. It never
returns the provider API key.

An administrator can configure the key by choosing **Add Connection >
DoesTheDogDie** in **Settings > Integrations > Connect**. The API key is stored
with that connection. Protect database access and backups accordingly.
Alternatively set `LOOM_DOESTHEDOGDIE_API_KEY` on the Loom server; an enabled
DoesTheDogDie connection takes precedence, and disabling or deleting it restores
the environment fallback without a restart.

The title warnings endpoint returns topic vote totals. Expanded topic details
are loaded on demand from
`GET /api/v1/content-warnings/{mediaType}/{id}/topics/{topicID}/comments`;
they may contain spoilers. The endpoint returns community trigger and cue
descriptions, not user identities.
Obtain your own key from your DoesTheDogDie.com profile and check
the [API terms](https://www.doesthedogdie.com/api/terms), including whether
your use of Loom is authorized, before enabling it. The free tier is
non-commercial and has request limits. Loom sends the title's TMDB or IMDb
identifier to the provider when warnings are requested; responses are not
stored by Loom. Community reports may be incomplete or contradictory.
Clients displaying this data must visibly link the exact attribution
**Powered by DoesTheDogDie.com** to https://www.doesthedogdie.com.
## Library storage readings

Library responses include `disk_space.total_bytes`, `free_bytes`, `used_bytes`
and optional `volume_id`. Treat the ID as opaque and local to the Loom host:
it is not a persistent global disk identifier. `size_bytes` is the sum of
scanned library file sizes, not the volume's used space. Radarr/Sonarr
compatibility responses retain their existing shape.

The dashboard groups these readings on the client; no aggregated storage route
is added. See [storage](storage.md#dashboard-library-storage) for the estimated
NAS grouping rule and limitations.

## Native update notices

All update routes require an authenticated administrator, including reads and
network checks. Missing auth wiring fails closed.

- `GET /api/v1/updates`: saved `settings` (`channel`, `preleaseOptIn`,
  `autoInstall`, `postgresDedicatedAck`), `isPostgres`, effective `canAutoInstall`, `installationNotice`, and
  `verificationConfigured`.
- `PUT /api/v1/updates`: replace preferences with the settings fields.
  Stable is the default. Prelease requires `preleaseOptIn: true`; returning
  to Stable requires clearing it. Invalid settings return 400.
  `autoInstall: true` requires an enrolled, eligible Linux/systemd or macOS/launchd SQLite helper
  and a compiled publisher key; otherwise it returns 409. Storage failures return 500.
  PostgreSQL administrators may separately acknowledge a dedicated database;
  this does not enable automatic installation. The database-local record can
  revive after switching away and back and cannot yet authorize an update.
- `POST /api/v1/updates/check`: demand-driven, cached signed release notice for
  the **saved** channel. Returns `currentVersion`, optional `version`, `tag`, `sourceSha`,
  `available`, `verified`, `url`, `checkedAt`, `nextCheck`, and optional
  `message`. Untrusted/unavailable metadata returns 200 with `verified: false`,
  no candidate version and manual-update guidance. No binary is downloaded.
  `?force=true` (the **Check for updates** button) bypasses the hourly cache,
  at most once per channel per minute and never while GitHub is rate limiting;
  forced responses add `manualCheckAfter` and `throttled`.

These are notice/settings endpoints, not an update executor; no apply endpoint
exists. See [native updates](native-updates.md) for signature and cache behavior,
the provisioned production public trust key, and the bounded Linux
snapshot/helper safety gates. Signed manifests are still pending.
The installed helper has a separate fixed, token-authenticated runtime/readiness
endpoint; it accepts no update commands, paths or URLs.

## Notification connection update events

Notification connections have separate boolean `on_application_update` and
`on_update_available` subscriptions. `on_update_available` defaults to false
and signals a verified new release; it does not report unsigned or unverified
release information. Set it in `POST /api/v1/notifications` or
`PUT /api/v1/notifications/{id}`; connection responses include it. Omitting it
from an update leaves the saved value unchanged. The existing
`on_application_update` subscription is independent.

## Provider/account budgets

`GET /api/v1/indexers/provider-budgets` returns `{ "budgets": [...] }` with
configured allowance, consumed calls, local/provider reset Unix timestamps,
nullable provider remaining calls, and explicit member IDs.
`PUT /api/v1/indexers/provider-budgets/{budgetID}` atomically configures
`allowance`, `window_seconds`, and the complete `indexer_ids` list; success is
204, invalid configuration is 400, accounting unavailable is 503.
Both routes require an administrator when authentication is enabled.
They never accept consumed/reset fields or clear provider exhaustion.
See [provider API budgets](indexers-provider-budgets.md) for curl examples,
signal handling and manual/privileged behavior.

Budget-denied search diagnostics and streaming events use `status: "skipped"`,
a reason containing the UTC resume time (or unknown reset), and optional
`resume_at` Unix seconds. A skipped provider is not a circuit-breaker failure.

The canonical machine-readable specification of Loom's HTTP API lives in
[`api/openapi/loom.yaml`](../api/openapi/loom.yaml) (OpenAPI 3.1). This
page is the human summary.
Music capability routes are available when the `music` feature is enabled.
See the [Music guide](music.md) for profile behavior and examples.

## Collection covers

`PATCH /api/v1/collections/{id}` accepts an optional `cover` alongside the
required `name`, `overview`, and current `revision`. Administrators can choose
`{"mode":"mosaic"}`, `{"mode":"source","source_key":"tmdb:collection:10"}`, or
`{"mode":"member","member_id":"<collection-member-id>"}`. Source and member
choices must reference attached, available artwork; member choices must be
active. Omitting `cover` preserves the current choice. Stale revisions return
409, invalid choices return 400, and non-admin writes return 403.

Collection reads include the saved cover and optional source `poster_path`
captured during import or refresh. Cover preferences survive refreshes; the UI
reports unavailable selected artwork and falls back to a mosaic. See
[Collections](collections.md#collection-covers).

## Default quality profiles

New movie and series additions, including Discovery, use the **Any** quality
profile when `quality_profile_id` (movie) or `qualityProfileId` (series) is omitted,
empty or whitespace. Explicit selections are preserved. The server resolves the
actual stored Any ID, preferring current profiles and falling back to an active
legacy profile; it does not select the first profile in the list. If Any is
unavailable, adding the title fails with an actionable error rather than saving
an unsearchable title. Existing titles are not silently reassigned: library cards,
rows and details identify missing profiles, which can be repaired using the
quality-profile editor.

Import lists no longer insert the literal `default` placeholder for an omitted
selection. Existing lists with that placeholder also resolve to Any when adding
a title, unless an active profile actually has the ID `default`. Movie and series
responses expose `qualityProfileMissing`, computed against both current and
active legacy profiles, so existing blank, deleted or dangling selections are
highlighted without incorrectly flagging valid legacy profiles.

## Quality-profile format scores

Quality-profile requests and responses use `format_items` entries shaped as
`{"format_id":"saved-format-id","score":100}`. `format_id` is required and must be
unique within the profile; `custom_format_id` is a tester match field, not a
profile score field. Scores are signed integers.

Creating or updating a profile, or replacing its `/format-scores`, rejects
missing, blank or duplicate format IDs with 400. Profile settings and score
assignments save atomically: a failed request leaves existing data unchanged
and does not leave a partially created profile.

## Custom-format testing

`POST /api/v1/custom-formats/test` accepts `title` and an optional saved
`quality_profile_id`. It returns parsed `release` metadata, matching formats
in `matches`, and their total `score`. With a profile, each match receives that
profile's signed points, and the response includes `quality_profile_id`,
`minimum_score`, and `meets_minimum`. Missing profiles return 404.

```json
{
  "title": "the.body.2026.s01e07.1080p.web.h264-cakes[EZTVx.to].mkv",
  "quality_profile_id": "your-saved-profile-id"
}
```

Without a profile, testing only answers which formats match; compatibility
`score: 0` is not a calculated profile score. Unassigned formats add zero points.
Passing the format minimum does not make an excluded base quality acceptable.
Post-download file conditions are evaluated against file metadata during import,
not inferred from a title-only test. See [release matching](release-matching.md#custom-format-points-and-imports).

## Manual media imports

`POST /api/v1/imports/scans` accepts `{path}` and returns **202 `{data: ImportScan}`**
before traversing the filesystem. Poll `GET /api/v1/imports/scans/{id}` with
`offset` (default 0) and `limit` (default/maximum 1000). Each response contains
progress, a page of `results`, and `next_offset`; append the page and continue
from that offset. A completed scan can still have unread pages: finish reading
when `next_offset >= processed_files`. While `status` is `running`, poll again
even when there are no new results. `phase` distinguishes discovery from matching;
`total_files` grows during discovery. `failed` scans expose `error` and may have
partial results. `DELETE /api/v1/imports/scans/{id}` cancels the preview, not any
imports already submitted.

Scans survive request disconnects but not server restarts. Two can run at once
(429 when full); submitting the same running folder reuses its scan ID.
Completed/failed/cancelled previews expire after ten minutes, with at most eight
sessions retained. Missing or expired IDs return 404; start a new scan explicitly.
Status/result requests never perform filesystem scanning or content verification.
Scan workers also avoid full-payload hashing: `previously_imported` means both
files still match the saved size/mtime snapshots, not freshly verified content.
`already_imported` is reserved for same-file identity (hardlinks). Legacy history
without destination snapshots cannot establish a historical copy match. Actual
import skipping and source deletion still require identity or fresh SHA-256;
the scan's historical hint cannot bypass those checks.

Legacy `POST /api/v1/imports/scan` and `/api/v1/imports/preview` accept `{path}` and
include audio as well as video files. Music scan results use `media_type:
"music"`, a **track ID** for `matched_media_id`, and optional
`detected_artist`, `detected_album`, `detected_track`, and `detected_disc` tags.
Scanning does not move files. Preview entries include `warnings` for quality
profile problems that do not block the import, and use `action: "review"` when
the file would replace a better one and needs approval first.

`POST /api/v1/imports/manual` accepts `{path}` for automatic matching.
`POST /api/v1/imports/manual-match` accepts `{path, media_type, media_id}`.
For Music, use `media_type: "music"` and the selected **track ID**, not an
artist or album ID; the path must identify one audio file.
`POST /api/v1/imports/reimport` accepts
`{source_path, media_type, media_id, conflict_policy?}` with the same Music
track ID contract. Music replacements only support `replace_if_better` and
preserve the existing file unless an audio-quality upgrade can be established.

All three submission endpoints return **202 `{status: "accepted"}`**,
not an import record or a completion guarantee. Import history uses the album
ID for Music records and reports the actual library destination. Transfer and
source cleanup follow the configured import mode; see
[Downloads / Imports](downloads.md#downloads--imports).

## Versioning policy

| Path prefix | Owner | Stability |
|---|---|---|
| `/api/v1/*` | Loom-native | Active. Breaking changes only at major version bumps. |
| `/api/v3/*` | Wire-compat: Radarr v3 / Sonarr v3 + v4 | Lands in Phase 7. We track upstream shape; we do not extend it. |
| `/api/v1/*` (Prowlarr namespace) | Wire-compat: Prowlarr v1 | Lands in Phase 7. Disambiguated by the routes Prowlarr clients call. |

Wire-compat surfaces are explicitly _shape-compatible_, not
_semantically-extended_: clients that work against the upstream apps
should work against Loom unchanged.

## Routes (current)

### Movie and series quick actions

These administrator-only routes use `movies` or `series` as the collection and
the Loom title ID as `{id}`:

| Method | Route suffix | Result |
|---|---|---|
| GET | `/api/v1/{collection}/{id}/actions` | Folder and action availability; no requests to media servers. |
| POST | `/api/v1/{collection}/{id}/rescan-library` | Discover eligible videos in the verified title folder and update registrations and availability. |
| POST | `/api/v1/{collection}/{id}/sync-plex` | Request library refreshes on enabled Plex connections. |
| POST | `/api/v1/{collection}/{id}/sync-jellyfin` | Request library refreshes on enabled Jellyfin connections. |

```bash
curl -H "X-Api-Key: $LOOM_API_KEY" \
  http://localhost:1925/api/v1/movies/MOVIE_ID/actions
curl -X POST -H "X-Api-Key: $LOOM_API_KEY" \
  http://localhost:1925/api/v1/movies/MOVIE_ID/rescan-library
curl -X POST -H "X-Api-Key: $LOOM_API_KEY" \
  http://localhost:1925/api/v1/movies/MOVIE_ID/sync-plex
curl -X POST -H "X-Api-Key: $LOOM_API_KEY" \
  http://localhost:1925/api/v1/movies/MOVIE_ID/sync-jellyfin
```

Availability includes nullable `folderPath`, `unavailableReason`,
`rescanUnavailableReason`, `plexUnavailableReason` and
`jellyfinUnavailableReason`, plus booleans `plexConfigured` and
`jellyfinConfigured`. Hide each sync action unless its corresponding boolean
is true; show it disabled when its unavailable reason is non-null.

Missing status or absent registrations do not block rescan. The request resolves
the folder again, discovers eligible new files, and returns a scan result with
`status`, `totalFiles`, `matched`, `imported`, `unmatched` and optional `errors`.
An HTTP 200 result can contain file-level errors with `status: "failed"`.
Missing, shared, ambiguous or out-of-library folders return 409; no broad
library scan or download is started. Scanning unavailable returns 503.

Sync still requires complete registered files and a configured, enabled
connection of the selected type. Success returns HTTP 200 with
`{"message":"Jellyfin library refresh requested","connections":1}` (or the Plex
equivalent). This confirms acceptance, not completed indexing. Refreshes are
library-wide, do not send Loom paths, and do not depend on Notify on Import.
Unavailable media or connections return 409; any failed server refresh returns
502, including partial success. These actions require authentication (401)
and administrator access (403).

### Appearance

`GET /api/v1/appearance` returns the instance-wide settings to any authenticated
role. `PUT /api/v1/appearance` requires an administrator and replaces the complete
object, returning the saved settings. Defaults:

```json
{"theme":"system","accent":"default","backgroundUrl":"","backgroundDim":70}
```

`theme`, `accent`, `backgroundUrl` and `backgroundDim` are required for PUT.
Themes: `system`, `light`, `dark`, `amoled`; accents: `default`, `teal`, `blue`,
`rose`, `amber`. Dimming is an integer 0–100.

An optional `palette` overrides the accent preset:

```json
{"palette":{"primary":"#6d28d9","secondary":"#0f766e","accent":"#f59e0b","background":"#111827"}}
```

All four colors are required strict `#RRGGBB` values. Omitting `palette` or
sending `null` clears it, so older clients keep working; GET omits it when unset.
Existing saved settings load unchanged.

The background URL must be empty, absolute HTTP(S) without credentials, or
exactly `/api/v1/appearance/background` with an optional `?v=<sha256>` query
(lowercase hex); other relative URLs are rejected. Max 2048 bytes. Loom does not
fetch external images server-side. Invalid, missing, null, unknown or trailing
JSON fields return 400; request bodies over 16 KiB return 413. Saving an
uploaded-image URL that is no longer stored returns 400 (`upload it again`).
Authentication failures return 401, non-admin writes 403, and storage failures
500. No migration or restart is required.

#### Background image upload

`POST /api/v1/appearance/background` (administrator) accepts `multipart/form-data`
with exactly one `image` field and returns
`{"url":"/api/v1/appearance/background?v=<sha256>"}`. The upload is stored in the
database as the pending image and does not change settings; PUT the returned URL
as `backgroundUrl` to apply it, which atomically promotes it to the saved image.
A new upload replaces the previous pending upload, so at most two images (saved
and pending) are kept. Saving a different background retires the saved upload.

The type is detected from content and the image is fully decoded: PNG, JPEG or
WebP only (415 otherwise, including SVG and GIF), at most 5 MiB (413), 8192 px
per side and 33,177,600 px total (400). Non-multipart, missing, duplicate or
extra fields, and corrupt images return 400.

`GET /api/v1/appearance/background` (any authenticated role) serves the saved
image; `?v=<sha256>` serves the saved or pending image with that hash. Missing
images return 404 and malformed `v` 400. Responses set the detected
`Content-Type`, `X-Content-Type-Options: nosniff` and an `ETag` (304 on
`If-None-Match`); `?v=` responses are `private, max-age=31536000, immutable`,
the bare path `private, no-cache`.
See [configuration](configuration.md#instance-appearance) for a curl example.

### Route reference

### Import jobs

Import submission is asynchronous: HTTP 202 means durably queued, not imported.
`POST /api/v1/imports/batch` accepts `{"paths":[...]}` (up to 1000 per request)
and optional paired `media_type`/`media_id` for manual matching. Its response is
`{"data":[ImportJob],"errors":[{"path":"...","error":"..."}]}`; partial acceptance
returns 202, while a completely rejected batch returns 422. Active paths are
deduplicated. `/manual`, `/manual-match`, and `/reimport` return
`{"status":"accepted","job_id":"...","data":ImportJob}`.

`GET /api/v1/imports/jobs?limit=100` returns every active job plus recent
finished jobs (default 100, maximum 500). `GET /api/v1/imports/jobs/{id}` also
includes individual file outcomes. `POST /api/v1/imports/jobs/{id}/retry` returns
202 with the requeued job, 404 for an unknown ID, or 409 when retry is not
allowed. Pending safety reviews must be approved first; successful files are
not reset. See [the download guide](downloads.md#importing-completed-files) for
queue states, recovery, and the UI workflow.

```bash
curl -H "X-Api-Key: $LOOM_API_KEY" -H "Content-Type: application/json" \
  -d '{"paths":["/downloads/Show.S01E01.mkv","/downloads/Show.S01E02.mkv"]}' \
  http://localhost:1925/api/v1/imports/batch
curl -H "X-Api-Key: $LOOM_API_KEY" \
  http://localhost:1925/api/v1/imports/jobs
curl -H "X-Api-Key: $LOOM_API_KEY" \
  "http://localhost:1925/api/v1/imports/jobs/$JOB_ID"
curl -X POST -H "X-Api-Key: $LOOM_API_KEY" \
  "http://localhost:1925/api/v1/imports/jobs/$JOB_ID/retry"
```

These are the routes implemented today. They are the routes documented
in `api/openapi/loom.yaml`.

| Method | Path | Auth | Response | Description |
|---|---|---|---|---|
| `POST` | `/api/v1/imports/batch` | apiKey/bearer/cookie | `202 {"data":[ImportJob],"errors":[...]}` | Independently queue selected paths; 422 if none are accepted. |
| `GET` | `/api/v1/imports/jobs` | apiKey/bearer/cookie | `200 {"data":[ImportJob]}` | All active jobs plus bounded recent outcomes. |
| `GET` | `/api/v1/imports/jobs/{id}` | apiKey/bearer/cookie | `200 {"data":ImportJob}` | Job detail including individual file outcomes. |
| `POST` | `/api/v1/imports/jobs/{id}/retry` | apiKey/bearer/cookie | `202 {"data":ImportJob}` | Retry unsuccessful files; active jobs and unapproved reviews return 409. |
| `POST` | `/api/v1/imports/manual` | apiKey/bearer/cookie | `202 {"status":"accepted","job_id":"...","data":ImportJob}` | Queue a file or folder supplied as `path`. |
| `POST` | `/api/v1/imports/manual-match` | apiKey/bearer/cookie | `202 {"status":"accepted","job_id":"...","data":ImportJob}` | Queue `path` with explicit `media_type` and `media_id`. |
| `POST` | `/api/v1/imports/reimport` | apiKey/bearer/cookie | `202 {"status":"accepted","job_id":"...","data":ImportJob}` | Queue `source_path` with explicit media identity and optional conflict policy. |
| `POST` | `/api/v1/imports/scans` | apiKey/bearer/cookie | `202 {"data":ImportScan}` | Start a background scan without waiting for filesystem work; reuse an active scan for the same path. |
| `GET` | `/api/v1/imports/scans/{id}` | apiKey/bearer/cookie | `200 {"data":ImportScan}` | Poll progress and cursor-paged results using `offset` and `limit`; 404 after expiry/restart. |
| `DELETE` | `/api/v1/imports/scans/{id}` | apiKey/bearer/cookie | `200 {"data":ImportScan}` | Cancel a preview while preserving its partial results and any queued imports. |
| `POST` | `/api/v1/imports/scan` | apiKey/bearer/cookie | `200 {"data":[ImportScanResult]}` | Preview matches and metadata-only historical import hints without importing. |
| `GET` | `/api/v1/media-files/{mediaType}/{id}` | admin | `200 {"files":[TitleFile],"deletionMode":"recycle"\|"permanent"}` | List every regular file in the server-resolved movie or series folder; optional `season` query scopes series files. |
| `POST` | `/api/v1/media-files/{mediaType}/{id}/delete` | admin | `200 {"deleted":["relative/file.mkv"]}` | Delete selected files with explicit mode and `X-Confirm-Delete: true`; optional `season` query restricts scope. |
| `POST` | `/api/v1/autosearch/evaluate` | apiKey/bearer/cookie | `200 application/json` | Production-engine dry run with decision evidence; optional unsaved policy preview. |
| `POST` | `/api/v1/blocklist/check` | apiKey/bearer/cookie | `200 {"blocked":[bool]}` | Positional blocklist flags for up to 2000 candidate releases (`title`, `infohash`, `magnet`). |
| `GET` | `/healthz` | none | `200 application/json` | Liveness probe. |
| `GET` | `/livez` | none | `200 application/json` | Same shape; conventional alias. |
| `GET` | `/readyz` | none | `200` or `503 application/json` | DB ping + ready-flag check. |
| `GET` | `/metrics` | none | `200 text/plain; version=0.0.4` | Prometheus exposition. |
| `GET` | `/api/v1/system/status` | none (today) | `200 application/json` (`SystemStatus`) | Build metadata. |
| `GET` | `/api/v1/discover/{media}/{id}` | apiKey/bearer/cookie | `200 application/json` | Read-only full video metadata + credits; `media=movie\|series`, optional `provider=tmdb\|imdb\|tvdb`. Exact identity resolution only. |
| `GET` | `/api/v1/discover/artist/{id}` | apiKey/bearer/cookie | `200 application/json` | MusicBrainz artist metadata and albums, without adding. |
| `GET` | `/api/v1/discover/album/{id}` | apiKey/bearer/cookie | `200 application/json` | MusicBrainz album metadata and candidate editions. |
| `GET` | `/api/v1/discover/release/{id}` | apiKey/bearer/cookie | `200 application/json` | MusicBrainz edition metadata and full tracks. |
| `GET` | `/api/v1/albums` | apiKey/bearer/cookie | `200 application/json` (`Album[]`) | List managed and standalone albums, including their complete artist credits. |
| `GET` | `/api/v1/albums/lookup` | apiKey/bearer/cookie | `200 application/json` (`AlbumLookupResult[]`) | Search MusicBrainz release groups using `q`; results include artist credits and whether the album has already been added. |
| `POST` | `/api/v1/albums` | apiKey/bearer/cookie | `201 application/json` (`Album`) | Add a release group with `{mbid, libraryId, qualityProfileId, metadataProfileId?, monitored?}` without adding contributor artists. Multi-artist albums use the Various Artists folder. |
| `PUT` | `/api/v1/albums/{id}/release` | apiKey/bearer/cookie | `200 application/json` (`Album`) | Select an edition using `{release_id}`; the edition must belong to this album, and selecting a different edition refreshes its tracks. |
| `GET` | `/api/v1/music/audio-quality-definitions` | apiKey/bearer/cookie | `200 application/json` (`AudioQualityDefinition[]`) | List built-in audio quality tiers. |
| `GET` | `/api/v1/music/audio-quality-profiles` | apiKey/bearer/cookie | `200 application/json` (`AudioQualityProfile[]`) | List audio quality profiles. |
| `POST` | `/api/v1/music/audio-quality-profiles` | apiKey/bearer/cookie | `201 application/json` (`AudioQualityProfile`) | Create a profile defining allowed tiers, cutoff, upgrades and custom-format scoring. |
| `PUT` | `/api/v1/music/audio-quality-profiles/{id}` | apiKey/bearer/cookie | `200 application/json` (`AudioQualityProfile`) | Update supplied audio profile fields. |
| `DELETE` | `/api/v1/music/audio-quality-profiles/{id}` | apiKey/bearer/cookie | `204` | Delete an unassigned audio profile; assigned profiles cannot be deleted. |
| `GET` | `/api/v1/music/metadata-profiles` | apiKey/bearer/cookie | `200 application/json` (`MetadataProfile[]`) | List metadata profiles that control monitored album and edition types. |
| `POST` | `/api/v1/music/metadata-profiles` | apiKey/bearer/cookie | `201 application/json` (`MetadataProfile`) | Create a metadata profile. |
| `PUT` | `/api/v1/music/metadata-profiles/{id}` | apiKey/bearer/cookie | `200 application/json` (`MetadataProfile`) | Update supplied metadata profile fields. |
| `DELETE` | `/api/v1/music/metadata-profiles/{id}` | apiKey/bearer/cookie | `204` | Delete an unassigned metadata profile; assigned profiles cannot be deleted. |
| `GET` | `/api/v1/music/metadata-source` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicMetadataSource`) | Read the MusicBrainz metadata source. The auth header value is never returned. |
| `PUT` | `/api/v1/music/metadata-source` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicMetadataSource`) | Save and apply the metadata source. An empty `auth_header_value` keeps the saved value unless `clear_auth_header` is true. |
| `GET` | `/api/v1/music/artwork-settings` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicArtworkSettings`) | Report whether fanart.tv and TheAudioDB keys are saved or come from the environment. Keys are never returned. |
| `PUT` | `/api/v1/music/artwork-settings` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicArtworkSettings`) | Save and apply artwork keys. An empty key keeps the saved value unless its `clear_*` flag is true. |
| `POST` | `/api/v1/music/artwork-settings/test` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicArtworkTestResult`) | Check artwork keys with a known artist lookup; empty keys use the saved or environment keys. |
| `GET` | `/api/v1/music/playlist-import/status` | apiKey/bearer/cookie (admin) | `200 application/json` | Read Spotify connection status without returning credentials. |
| `PUT` | `/api/v1/music/playlist-import/spotify/config` | apiKey/bearer/cookie (admin) | `200 application/json` | Save encrypted Spotify application credentials and redirect URI. |
| `POST` | `/api/v1/music/playlist-import/spotify/authorize` | apiKey/bearer/cookie (admin) | `200 application/json` | Start Spotify authorization. |
| `POST` | `/api/v1/music/playlist-import/spotify/callback` | apiKey/bearer/cookie (admin) | `200 application/json` | Complete Spotify authorization. |
| `GET` | `/api/v1/music/playlist-import/spotify/playlists` | apiKey/bearer/cookie (admin) | `200 application/json` | List accessible Spotify playlists. |
| `DELETE` | `/api/v1/music/playlist-import/spotify` | apiKey/bearer/cookie (admin) | `204` | Disconnect Spotify and delete stored credentials. |
| `POST` | `/api/v1/music/playlist-import/import` | apiKey/bearer/cookie (admin) | `202 application/json` | Start a one-time playlist import. |
| `GET` | `/api/v1/music/playlist-import/imports/{id}` | apiKey/bearer/cookie (admin) | `200 application/json` | Read import progress and paginated results. |
| `DELETE` | `/api/v1/music/playlist-import/imports/{id}` | apiKey/bearer/cookie (admin) | `200 application/json` | Cancel a running import. |
| `POST` | `/api/v1/artists/{id}/refresh` | apiKey/bearer/cookie | `200 application/json` (`MusicArtist`) | Re-fetch one artist's MusicBrainz details, artwork and album catalogue. |
| `GET` | `/api/v1/artists/{id}/files` | apiKey/bearer/cookie | `200 application/json` (`MusicArtistFile[]`) | List the artist's imported audio files with album and track titles. |
| `GET` | `/api/v1/artists/{id}/history` | apiKey/bearer/cookie | `200 application/json` (`MusicArtistHistoryEntry[]`) | List grabs and imports for the artist's albums, newest first. Optional `limit` (1-500, default 100). |
| `PUT` | `/api/v1/albums/{id}/tracks/{trackId}/monitoring` | apiKey/bearer/cookie | `200 application/json` (`Track`) | Set `{monitored}` for one track. Monitoring a track also monitors its album; album monitoring changes cascade to all its tracks. |
| `POST` | `/api/v1/music/metadata-source/test` | apiKey/bearer/cookie (admin) | `200 application/json` (`MusicMetadataSourceTestResult`) | Check an unsaved source with an artist lookup and, when it serves search, an artist search. |
| `POST` | `/api/v1/import-lists/discover/track` | apiKey/bearer/cookie | `200 application/json` | Mark `{item_id}` added only after verifying library membership; never creates media or changes list settings. |
| `GET` | `/api/v1/libraries/{id}/health` | apiKey/bearer/cookie | `200 application/json` (`LibraryHealthReport` or `null`) | Fetch latest read-only health report snapshot. |
| `POST` | `/api/v1/libraries/{id}/health` | apiKey/bearer/cookie | `200 application/json` (`LibraryHealthReport`) | Run a bounded, cancellable read-only health check for one library. |
| `POST` | `/api/v1/libraries/{id}/health/dismiss` | apiKey/bearer/cookie | `200 application/json` (`LibraryHealthReport`) | Dismiss or restore one finding in the latest report. |
| `GET` | `/api/v1/discover/recommendations` | identified user | `200 application/json` | TMDB-backed movie/series acquisition suggestions, reasons and cache/source warnings. |
| `POST` | `/api/v1/discover/dismissals` | identified user | `204` | Persist a movie/series suggestion dismissal for the current user. |
| `GET` | `/api/v1/discover/collections` | identified user | `200 application/json` | TMDB movie sets represented in the catalog, with coverage counts. |
| `GET` | `/api/v1/discover/collections/{id}` | identified user | `200 application/json` | Release-ordered members with catalog/file/monitoring status; `404` for a missing collection. |
| `GET` | `/api/v1/collections/` | apiKey/bearer/cookie | `200 {"items":[LoomCollection]}` | List persistent Loom-owned collections using existing library access. |
| `POST` | `/api/v1/collections/` | admin | `200 LoomCollection` | Create a local collection or import an exact TMDB/IMDb/TVDB source. |
| `POST` | `/api/v1/collections/discover` | admin | `200 CollectionScanStatus` | Queue an optional background rescan; never calls providers in the request. |
| `GET` | `/api/v1/collections/scan` | apiKey/bearer/cookie | `200 CollectionScanStatus` | Read durable progress, pending counts and retryable discovery issues. |
| `GET` | `/api/v1/collections/{id}` | apiKey/bearer/cookie | `200 LoomCollection` | Read members and live library status, monitoring state, series episode statistics and file state; merged IDs resolve to the retained collection. |
| `PATCH` | `/api/v1/collections/{id}` | admin | `200 LoomCollection` | Edit collection metadata with an optimistic revision. |
| `POST` | `/api/v1/collections/{id}/sources` | admin | `200 LoomCollection` | Attach and refresh another exact provider source. |
| `POST` | `/api/v1/collections/{id}/refresh` | admin | `200 LoomCollection` | Reconcile attached sources while preserving local additions and exclusions. |
| `POST` | `/api/v1/collections/{id}/merge` | admin | `200 LoomCollection` | Explicitly merge collections with exact-ID deduplication and provenance. |
| `DELETE` | `/api/v1/collections/{id}?revision=` | admin | `200 {"deleted","suppressed_sources"}` | Delete collection metadata, sources and membership only; suppresses its source refs from rediscovery. |
| `POST` | `/api/v1/collections/{id}/members` | admin | `200 LoomCollection` | Attach real library titles (`media_id`) or exact TMDB titles (`items[]`) without acquisition or monitoring. |
| `DELETE` | `/api/v1/collections/{id}/members/{member}` | admin | `200 LoomCollection` | Remove a locally added member; source members must be excluded instead. |
| `POST` | `/api/v1/collections/{id}/bulk/add` | admin | `200 BulkPlan` | Preview (`execute:false`) or start a background add of missing members, selected or `all`. |
| `POST` | `/api/v1/collections/{id}/bulk/search` | admin | `200 BulkPlan` | Preview or start a search of monitored, missing library members. Never adds titles. |
| `POST` | `/api/v1/collections/{id}/quality` | admin | `200 BulkPlan` | Preview or apply a quality profile to existing library members. |
| `GET` | `/api/v1/collections/{id}/jobs[/{job}]` | apiKey/bearer/cookie | `200 CollectionJob` | Read in-memory bulk job progress and per-title results. |
| `PATCH` | `/api/v1/collections/{id}/members/{member}` | admin | `200 LoomCollection` | Exclude/restore a member or override its local title. |
| `GET\|POST` | `/debug/pprof/*` | gated by `debug.pprof` | varies | Standard `net/http/pprof` handlers. |
| `GET` | `/api/v1/indexers/` | apiKey/bearer/cookie | `200 application/json` (`[]DefinitionWithHealth`) | List configured indexers with health; credential fields are omitted. |
| `GET` | `/api/v1/indexers/stats` | apiKey/bearer/cookie | `200 IndexerStatisticsReport` | Compare indexer effectiveness over 7, 30, or 90 days. |
| `GET` | `/api/v1/indexers/{id}/stats` | apiKey/bearer/cookie | `200 IndexerStatisticsReport` | View one configured or retained deleted indexer's statistics. |
| `POST` | `/api/v1/indexers/` | admin | `201 application/json` (`Definition`) | Create an indexer. |
| `GET` | `/api/v1/indexers/{id}` | apiKey/bearer/cookie | `200 application/json` (`DefinitionWithHealth`) | Fetch one indexer + health; credential fields are omitted. |
| `PUT` | `/api/v1/indexers/{id}` | admin | `200 application/json` (`Definition`) | Replace an existing indexer's full definition. |
| `PATCH` | `/api/v1/indexers/{id}` | admin | `200 application/json` (`Definition`) | Partially update an existing indexer. |
| `DELETE` | `/api/v1/indexers/{id}` | admin | `204` | Remove an indexer. |
| `GET` | `/api/v1/indexers/{id}/caps` | apiKey/bearer/cookie | `200 application/json` (`Caps`) | Per-indexer capability descriptor. |
| `POST` | `/api/v1/indexers/{id}/test` | admin | `200 application/json` (`Health`) | Run an immediate health check; persists the result. |
| `POST` | `/api/v1/indexers/test` | admin | `200 application/json` (`TestResult`) | Test an unsaved indexer configuration. |
| `POST` | `/api/v1/indexers/search` | apiKey/bearer/cookie | `200 application/json` (`AggregatedResults`) | Fan-out search across all (or a subset of) enabled indexers. |
| `GET` | `/api/v1/proxies/` | apiKey/bearer/cookie | `200 application/json` (`{"proxies":[Proxy]}`) | List configured outbound proxies. |
| `POST` | `/api/v1/proxies/` | admin | `201 application/json` (`Proxy`) | Create a proxy (HTTP/HTTPS/SOCKS5/FlareSolverr). |
| `GET` | `/api/v1/proxies/{id}` | apiKey/bearer/cookie | `200 application/json` (`Proxy`) | Fetch one proxy. |
| `PUT` | `/api/v1/proxies/{id}` | admin | `200 application/json` (`Proxy`) | Replace an existing proxy's full definition. |
| `PATCH` | `/api/v1/proxies/{id}` | admin | `200 application/json` (`Proxy`) | Partially update a proxy. |
| `DELETE` | `/api/v1/proxies/{id}` | admin | `204` or `409 application/json` | Remove a proxy. Returns 409 `proxy_in_use` (with `details.indexer_ids`) when any indexer still references it. |
| `POST` | `/api/v1/proxies/{id}/test` | admin | `200 application/json` (`ProxyTestResult`) | Probe the proxy: HTTP/SOCKS5 fetch the configured probe URL; FlareSolverr issues `sessions.list`. |
| `POST` | `/api/v1/requests` | authenticated | `201 MediaRequest` | New request, or explicit owner/admin re-request with `re_request_of`. Active duplicates and unverified absence return 409; quotas return 429. |
| `GET` | `/api/v1/requests` | admin | `200 {"data":[MediaRequest]}` | All request history; optional `status` filter. |
| `GET` | `/api/v1/requests/mine` | authenticated | `200 {"data":[MediaRequest]}` | Own history with independent current file presence and monitoring. |
| `POST` | `/api/v1/requests/reconcile` | admin | `200 RequestReconciliation` | Required `{"dry_run":true}` previews; `false` applies. Both are audited with per-item outcomes. |
| `GET` | `/api/v1/requests/reconciliation` | admin | `200 {"data":[RequestReconciliation]}` | Latest 50 batch audits, including previews. |

Request `status: "available"` means **historically fulfilled**, never a guarantee
of current availability. `fulfilled_at` is preserved across file/catalog
deletion and recovery. `availability` is independently `present`, `missing` or
`unknown`, with a reason and observation time; observations older than five
minutes are returned as `unknown`. `monitored` describes the linked catalog entry.
`media_server_availability` remains `unknown` until a server-observation source
is implemented; local file presence does not imply Plex/Jellyfin/Emby playback.

Re-requests create new pending rows linked to their history, require freshly
verified missing files and retain normal rolling quota accounting. Administrators
bypass quotas, not duplicate or storage checks. Reconciliation never deletes
media/import records. See [the request lifecycle guide](requests.md) for storage
markers, conservative unknown states, and operator recovery.

## TV monitoring and completeness

Show monitoring is the automatic-search master switch:
`PUT /api/v1/series/{id}/monitoring` accepts `{"status":"monitored"}` or
`{"status":"unmonitored"}`. Turning a show off pauses automatic acquisition
without changing its season selections; turning it on resumes those selections.

`PUT /api/v1/series/{id}/seasons/{seasonNum}/monitoring` accepts
`{"monitored":true}` or `{"monitored":false}` and atomically updates the season
and its episodes. It returns the updated season, `400` for an invalid season
number or missing/non-boolean `monitored`, and `404` for a missing season.
Season `0` is **Specials** and can be monitored independently. Newly added
specials default to unmonitored; regular seasons default to monitored.
Metadata refresh preserves existing season and episode choices, and new
episodes in an existing season inherit that season's monitoring setting.

Show-level episode statistics exclude season `0` from every count, including
downloaded and aired totals, regardless of whether specials are monitored.
The Specials row retains its own counts and completion progress. Show
completeness therefore reflects regular episodes only, not bonus content.

## Title file management

On movie and show detail pages, administrators can open **Manage files**; seasons
have their own file manager. The list includes videos, samples, subtitles, `.nfo`
files and other extras. Each row includes a title-relative `path`, byte `size`,
`tracked` marker, and `quality` / `format` when known. Select files, choose delete,
and review the confirmation listing every selected path. Nothing is deleted until
the confirmation is accepted.

`mediaType` is `movie` or `series`. A series can be scoped with `?season=1`
(including `0` for specials). Season scope includes files tracked for that season,
all extras in its `Season N` / `SN` folder (or a custom folder whose tracked files
belong to only that season), and flat episode-named files that parse
as that season. Unassigned show-level extras remain available in the whole-show
manager. Directories, symlinks and special files are never selectable.

For example, after listing `/api/v1/media-files/movie/movie-id`, send:

```http
POST /api/v1/media-files/movie/movie-id/delete
Content-Type: application/json
X-Confirm-Delete: true

{"paths":["sample.mp4","subs/movie.en.srt"],"deletionMode":"recycle"}
```

Use the listing's `deletionMode` without substituting a default. When
`recycle_bin.enabled` is true and `recycle_bin.path` is nonempty, files are copied
into the existing recycle bin layout, preserving their library-relative paths,
then removed from the title folder. A recycle failure never falls back to
permanent deletion. Otherwise the mode is `permanent`. If policy changes between
listing and confirmation, deletion returns `409` and requires a fresh confirmation.
Rooted source/destination operations prevent symlink escapes during removal.

The server resolves the title folder from library registration and tracked files,
or an unambiguous title/year folder if no file evidence remains. It retains the
resolved folder before deletion so extras remain manageable after removing the
last episode file (migration `0091`). Loose files at a shared library root,
ambiguous folders, symlink title folders, and folders shared with another tracked
title are rejected rather than widening the deletion scope. Clients cannot supply
an absolute root or folder. Paths must exactly match the current listing.

Between 1 and 1000 unique files may be deleted per call. Invalid selections fail
before any deletion (`400`); unknown titles/folders return `404`; unsafe or
ambiguous title folders return `409`. Authentication is required when enabled;
non-admins receive `403`. On runtime/storage failure, `500` includes
`{"deleted":[...],"error":{"message":"..."}}`: already removed files are not
rolled back. Refresh the list before retrying. Each successful disk removal is
audited as `file_deleted` with actor, path and mode (visible in **Events** under
the **Library** category); movie-file soft deletion,
episode-file deletion, library file inventory, movie status, episode `has_file`,
and request availability are reconciled. Fulfillment history is retained.

## Acquisition history routes

| Method | Path | Auth | Response | Description |
|---|---|---|---|---|
| `GET` | `/api/v1/downloads/history` | apiKey/bearer/cookie | `200 application/json` (`HistoryEntry[]`) | Completion and durable acquisition history, paginated with `limit`/`offset`. |
| `DELETE` | `/api/v1/downloads/history` | admin | `204` | Clear completion history; retain acquisition admission/retry records. |
| `POST` | `/api/v1/downloads/history/actions` | admin identity required | `200 application/json` | Enable retry or blocklist up to 100 latest failed/interrupted history items, with per-item outcomes. Successful admissions may be retried after checking that the original download is no longer active. |

Acquisition history extends existing history rows with `acquisition_key`,
`media_type`, `media_id`, `indexer_id`, `release_hash`, `stage`, `reason`,
`attempt`, `retry_count`, `retry_eligible` and `next_retry_at` (UTC RFC3339).
Failure reasons are sanitized stage summaries, never raw provider/client errors.
`retry_count` counts attempts in the current bounded budget; `attempt` is
monotonic even after explicit recovery.

For example, an administrator can send
`{"ids":["history-id","another-id"],"action":"retry"}` to the actions route.
The response is `{"results":[{"id":"history-id","ok":true},{"id":"another-id","ok":false,"error":"History item not found or superseded."}]}`.
An invalid top-level request returns `400`; missing/non-admin identity returns
`403`. `retry` re-arms the budget without replaying stale download URLs: search
again to acquire fresh release coordinates. It does not bypass the blocklist.
`blocklist` reuses the existing release blocklist.

### Blocklist overrides

`POST /api/v1/download-clients/{id}/items` rejects a release whose info hash
(explicit or parsed from the magnet) or normalized title is blocklisted with
`409 {"error":{"code":"blocklisted",...}}`. Set `"ignore_blocklist": true` to
grab it anyway; interactive search exposes this as **Ignore blocklist**.
`POST /api/v1/autosearch/evaluate` accepts the same flag. Automatic search never
ignores the blocklist. Releases are blocklisted automatically when a download
stalls (see `downloads.stall_action` in [configuration](configuration.md)).

A successful grab for a movie or episode may include `quality_warning` when the
release is lower quality than the file already in the library. The grab still
proceeds, but its import waits for approval in **Activity → Reviews**.

`SystemStatus` is `{ version, commit, buildDate, engine }` — the database
engine name is included so readiness tooling can confirm what backend
this instance is running against.

### Release evaluation and policy previews

`POST /api/v1/autosearch/evaluate` accepts the existing search identity context
(`media_type`, `media_id`, `title`, `alternate_titles`, year/IDs, season/episode,
`daily_date`, `runtime` in minutes), a `quality_profile_id`, and indexer `results`.
Results use the native indexer shape (`size` in bytes, `pub_date`, optional
`seeders`); no search or grab is performed. Linked movie identity is loaded from
the library as for automatic acquisition.

Omit `policy_preview` to use the saved profile. Supply it to replace only that
profile during this evaluation; its `items` is a JSON-encoded quality array,
`format_items` contains `{format_id, score}`, and `min_format_score`, `cutoff`,
`upgrade_allowed` have their native meanings. Quality definitions and
custom-format rules are not replaced. Invalid preview quality arrays and empty
or duplicate quality IDs return HTTP 400; evaluation failures return HTTP 500.
The response includes `preview`, `total`, `passed`, and `results`, ordered by the
same comparator as automatic acquisition (accepted results before rejected).

This example is available after this change ships; substitute local IDs/titles:

```bash
curl -sS -X POST http://localhost:1925/api/v1/autosearch/evaluate \
  -H 'Content-Type: application/json' \
  -d '{"media_type":"movie","title":"Example","quality_profile_id":"profile-id",
       "results":[{"title":"Example.2024.1080p.BluRay","size":2000000000}],
       "policy_preview":{"items":"[{\"id\":\"quality-definition-id\",\"allowed\":true}]",
                         "min_format_score":100,"upgrade_allowed":true,
                         "format_items":[{"format_id":"format-id","score":50}]}}'
```

Each result adds optional `explanation`: `category`, `summary`, `identity` and
`checks` evidence arrays (`field`, `expected`, `actual`, `unit`, `passed`);
`numbering` (season/episode/multi-episode/absolute/date/pack interpretation);
profile-specific `contributions`; and, for accepted results, `rank` and
`ranking_reason`. Missing checks mean evaluation stopped, not success. The
composite score remains display-only. New search-log evaluations use the same
explanation shape; historical rows may omit it. See
[release matching](release-matching.md) for examples and pack-mapping limitations.

### Try every route with curl

Boot the binary on the default port (`make build && ./dist/loom serve`)
or hit your container, then:

```bash
$ curl -s http://localhost:1925/healthz
{"status":"ok"}

$ curl -s http://localhost:1925/livez
{"status":"alive"}

$ curl -s http://localhost:1925/readyz
{"status":"ready"}        # or HTTP 503 with {"status":"not ready","reason":"..."}

$ curl -s http://localhost:1925/api/v1/system/status
{"buildDate":"2026-05-01T02:27:12Z","commit":"e561225","engine":"sqlite","version":"e561225"}

$ curl -s http://localhost:1925/metrics | head -3
# HELP go_build_info Build information about the main Go module.
# TYPE go_build_info gauge
go_build_info{checksum="",path="github.com/ebenderooock/loom",version="..."} 1

# pprof is gated by debug.pprof: true
$ curl -s http://localhost:1925/debug/pprof/goroutine?debug=1 | head -1
goroutine profile: total 9
```

## Headers, middleware, and conventions

### Calendar and discovery details

- `GET /api/v1/calendar?start=YYYY-MM-DD&end=YYYY-MM-DD&timezone=Pacific/Auckland`
  returns a unified array of movie, episode, and album events. Events include
  `monitored` independently of `status`; episode events include `seriesId` to
  resolve the parent show's detail drawer. Status is one of `missing`,
  `downloaded`, `unaired`, `unreleased`, `searching`, `grabbed`, `downloading`,
  or `importing`. `downloaded` is displayed as Available in the UI.
- `GET /api/v1/discover/movie/{id}` and
  `GET /api/v1/discover/series/{id}` return TMDB metadata for a positive numeric
  TMDB ID. Fields use snake_case and include title, overview, poster, genres,
  rating, and release date; movies include runtime, shows include season count.
  Invalid IDs return 400; upstream failures return 502.
- These routes require authentication. Discovery details do not add an item;
  `POST /api/v1/import-lists/discover/add` with `{"item_id":"..."}` adds it
  using the parent list's library, quality, monitoring, and search settings.

- Every response includes `X-Request-Id` (echoed from the request when
  present, otherwise generated by chi's `RequestID` middleware).
- Responses are gzip-compressed when the client signals `Accept-Encoding`.
- `/api/v1/system/status` is wrapped with an `ETag` middleware for
  cheap polling.
- CORS is **off** by default; populate `cors.allowed_origins` to enable.

## Authentication (incoming, Phase 1c)

### TV device pairing

The `/pair` browser page explicitly approves a TV request after sign-in.
Device requests use JSON POST bodies; device secrets and API keys never
appear in approval links. All pairing responses use `Cache-Control: no-store`.

| Method | Path | Auth | Response / purpose |
|---|---|---|---|
| `POST` | `/api/v1/auth/pairing/start` | none | `201`: device secret, human code, verification path, expiry and polling interval. |
| `POST` | `/api/v1/auth/pairing/poll` | device secret in JSON | `200`: pending, denied, or a one-time approved API key. |
| `POST` | `/api/v1/auth/pairing/cancel` | device secret in JSON | `204`: cancel an outstanding request. |
| `GET` | `/api/v1/auth/pairing/request?code=XXXX-XXXX` | browser session or trusted proxy user | Review device name, code, status and remaining lifetime; no mutation. |
| `POST` | `/api/v1/auth/pairing/decision` | browser session or trusted proxy user | Explicit approve/deny with JSON and `X-Loom-Pairing: 1`. |

API-key/default identities cannot authorize devices. Pairing is unavailable
with authentication disabled or setup incomplete. Requests expire after ten
minutes; poll at most every five seconds. Rate limits return `429` and
`Retry-After`; expired/consumed requests return `410`. See
[device pairing](device-pairing.md) for deployment, transport, revocation,
and single-process/sticky-routing constraints.

The OpenAPI spec defines three security schemes ahead of the handlers:

- `apiKey` — header `X-Api-Key`.
- `bearerAuth` — HTTP `Authorization: Bearer <token>`.
- `cookieAuth` — cookie `loom_session`.

The endpoints that consume them land with the Phase 1c auth PR. See
ADR-0004 and [auth.md](auth.md).

Indexer and download-client configuration mutations and connectivity tests
require an administrator role. Authenticated non-admin users retain the
indexer search and download-use surfaces. Config/list/detail and
write responses redact credential-like fields (including API keys, passwords,
cookies, tokens, and usernames). When editing, leave a credential blank or
omit it to preserve the stored value; send a non-empty value to replace it.
Proxy mutations/tests, Jackett imports, indexer-rule mutations, and sensitive
search diagnostics (health/reset and query logs) are administrator-only too.
The server's explicitly disabled-auth mode retains its existing behavior.
Edit-form connectivity tests send the saved `id` plus unsaved settings to
the test-config endpoint, which restores unchanged credentials without saving.

## Indexers (Phase 2a)

The indexer routes accept and emit JSON. Conceptual reference lives
in [indexers.md](indexers.md); routes are summarised below.

Statistics endpoints accept `days` (7, 30, or 90; default 30) and
`media_type` (`movie`, `tv`, `music`, or `other`). Download and import
outcomes follow acquisition admission cohorts; zero-denominator rates are
null. Import failures are neutral unless independently verified evidence
establishes indexer responsibility. See [the statistics guide](web/indexers-ui.md#effectiveness-statistics)
for definitions and retention.

```bash
# Create
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" -H "Content-Type: application/json" \
  -d '{"id":"demo","kind":"builtin/null","name":"Demo","enabled":true,"priority":25,"categories":[2000]}' \
  http://localhost:1925/api/v1/indexers/

# List
curl -sS -H "X-Api-Key: $LOOM_KEY" http://localhost:1925/api/v1/indexers/

# Manual health check
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" \
  http://localhost:1925/api/v1/indexers/demo/test

# Fan-out search
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" -H "Content-Type: application/json" \
  -d '{"query":"ubuntu","categories":[4000]}' \
  http://localhost:1925/api/v1/indexers/search
```

### Newznab + Torznab (Phase 2c)

Loom registers two real source kinds, `newznab` and `torznab`, in
addition to `builtin/null`. They share a single config schema and
parser; only the extended-attribute namespace differs. Full reference
lives in [indexers-newznab.md](indexers-newznab.md).

```bash
# Create a Newznab indexer (e.g. NZBHydra2 or Prowlarr)
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" -H "Content-Type: application/json" \
  -d '{
    "id": "hydra-news",
    "kind": "newznab",
    "name": "NZBHydra2",
    "enabled": true,
    "priority": 50,
    "config": {
      "url": "https://nzbhydra.example/api",
      "api_key": "abcdef0123456789",
      "timeout": "20s"
    },
    "categories": [2000, 5000, 7000]
  }' \
  http://localhost:1925/api/v1/indexers/

# Probe caps (cached to indexer_health.last_caps_json)
curl -sS -H "X-Api-Key: $LOOM_KEY" \
  http://localhost:1925/api/v1/indexers/hydra-news/caps
```

### Proxies (Phase 2e)

Indexers may pin outbound traffic through a proxy row. Conceptual
reference lives in [indexers-proxies.md](indexers-proxies.md). All
routes share the indexer auth scope.

```bash
# Create an HTTP proxy
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" -H "Content-Type: application/json" \
  -d '{
    "kind":"http","name":"Squid","enabled":true,
    "config":{"url":"http://squid.lan:3128","username":"u","password":"p"}
  }' http://localhost:1925/api/v1/proxies/

# Pin an existing indexer to that proxy
curl -sS -X PATCH -H "X-Api-Key: $LOOM_KEY" -H "Content-Type: application/json" \
  -d '{"proxy_id":"http-squid"}' http://localhost:1925/api/v1/indexers/hydra-news

# Test the proxy
curl -sS -X POST -H "X-Api-Key: $LOOM_KEY" \
  http://localhost:1925/api/v1/proxies/http-squid/test
```

### Error envelope

Indexer endpoints reply to 4xx/5xx responses with a structured
envelope:

```json
{ "error": { "code": "not_found", "message": "indexer not found" } }
```

This is **not** the same shape used by the auth package (which today
emits `{"error":"<msg>"}`). Clients should branch on response status
before parsing the body, or accept either shape via
`{ "error": <string|{"code":"...","message":"..."}> }`. The
discrepancy is tracked for unification in a later phase; the
indexer envelope is the long-term direction.

## Adding a route

1. Author the handler in `internal/server/` (or under the relevant
   module package).
2. Update [`api/openapi/loom.yaml`](../api/openapi/loom.yaml) — _every_ new
   route must be in the spec.
3. Re-run `redocly lint api/openapi/loom.yaml` (or
   `swagger-cli validate`).
4. Update this page if the change touches the route table or auth model.

The doc-update policy is enforced by the PR template — see
[contributing-style.md](contributing-style.md#documentation-requirements).
