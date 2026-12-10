# Changelog

All notable changes to Loom are documented here.

The format is based on [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Add source packaging for unsigned x64 and ARM64 Windows MSI installers.
  Existing ProgramData is never adopted on initial install; native Windows
  acceptance remains required and automatic Windows updates remain disabled.
- Offer a dedicated virtual service account, LocalService, advanced LocalSystem
  or real-user accounts, and per-user Windows tray mode. Test installers leave
  media-folder permissions unchanged; service-account access must be set manually.
- Import Spotify playlist tracks into a music library using conservative
  MusicBrainz matching and encrypted Spotify credentials.
- Import movies and series from an enabled Plex connection's watchlist, with
  separate lists for each media type.
- Compare indexer search yield, matching, download completion, and import
  outcomes over 7, 30, or 90 days. Application and unverified import failures
  remain neutral rather than counting against indexers.
- Add optional DoesTheDogDie content warnings to movie and series details,
  configured through the standard Connect connection flow.

### Fixed

- Close the Windows installer's successful Finish dialog and report retained
  service data before changing the installation, rather than a generic setup failure.
- Restore prerelease databases whose playlist credentials were recorded at
  migration 109, preserving credentials and recovering skipped indexer statistics.
  Record Windows service startup errors in its log before closing the log output.
- Let Windows service MSIs install before media folders are configured, resolve
  LocalService permissions using its well-known identity, and use the Loom
  logo for the Windows notification icon.
- Detect anime series automatically and split multi-cour shows (such as Solo
  Leveling) into release-style seasons using TMDB episode groups when TVDB is
  unavailable. Changing a series' type now rebuilds its seasons.
- Populate missing IMDb IDs in Import Lists from TMDB metadata, including
  previously synced Plex items with cached artwork. Preserve resolved IDs on resync.
- Preserve Plex Watchlist external IDs from RSS GUIDs and authenticated metadata,
  including TVDB IDs when adding movies to the library.
- Update the WebSocket dependency to address GO-2026-6278.

## [0.4.7]

This prerelease includes the changes prepared since 0.4.5. Back up your data
before upgrading: prerelease builds may migrate the database or trigger
automation, and returning to an older version may require restoring that backup.

### Added

- Add an experimental PostgreSQL updater candidate for preflight checks and
  snapshots. Automatic PostgreSQL updates remain disabled; important safety
  and rollback work is still incomplete.
- Add opt-in notifications when the running Loom version changes and when a
  verified update check discovers a new release. Provision the publisher public
  trust root; release alerts also require matching signed manifests.
- Add per-entry and selected import-queue dismissal plus Clear inactive. Keep
  queued/running/retrying work, media files, downloads and import history intact.
- Add matcher-backed custom quality tiers with per-profile allowance, ordering,
  cutoff and stable file identities. Search, testing, previews and imports use
  the same tier matching independently of custom-format scores.
- Add Sync with Jellyfin to movie and series quick actions. Plex and Jellyfin
  sync actions appear only when their respective connection is enabled and
  configured, and request a library refresh without downloading media.
- Let administrators choose a saved collection cover: an adaptive poster
  mosaic, an attached source's artwork, or a title's poster. Mosaic grids grow
  while preserving the overall 2:3 ratio, uncropped posters, and empty cells.
- Add administrator settings for update notifications and release channels.
  Stable is the default; the prerelease channel requires explicit opt-in.
  Experimental Linux and macOS update helpers include backups, health checks
  and rollback, but production activation still requires signed releases and
  native upgrade and reboot validation. Windows and PostgreSQL remain manual-only.
- Add a disabled Windows updater candidate for future testing. Windows
  production archives remain manual-only until native safety and reboot
  recovery checks are complete.
- Build seven native archive targets for `prelease/X.Y.Z` branch CI (also the
  `prerelease/` alias), without publishing/signing credentials. Native Release
  publication and manifest signing still require separate publisher changes.

### Fixed

- Accept TMDB, TVDB, and IMDb collection links when importing or attaching a
  source, including TVDB list slugs.
- Restore a movie's file record when a previously deleted file is imported
  again, so the library reflects the newly imported file.
- Make **Check for updates** bypass the hourly update-check cache so newly
  published releases appear immediately. Manual checks are limited to one per
  channel per minute, reuse ETags, never call GitHub while it is rate limiting,
  and show when the next manual check is allowed. Automatic checks keep the
  one-hour cache.
- Harden the disabled Windows updater candidate's journal so recovery does not
  replay a completed rollback or undo a committed update after a helper restart.
  Refuse quiescence when process access is denied. Windows automatic
  installation remains blocked pending native acceptance.
- Count shared library storage once on the dashboard. Show per-volume free
  space, labelled library and other-usage segments, and low-space warnings.
  Matching NAS capacity readings are grouped with an explicit estimate notice.
- Resize IMDb import-list posters for display to reduce Discover loading and
  decoding costs. Distinguish titles not in the library from missing files.
- Keep Discover, Collections, and Requests sections readable over custom
  background images with opaque panel surfaces. Simplify Discover cards to
  poster, status, title, and year, with compact translucent dismissal controls
  and no redundant detail buttons.
- Decide release quality once at grab time and reuse it at import, so imports
  no longer reject releases that search accepted. Search and import share one
  quality detector. Release names with a resolution but no source, such as
  `1080p HEVC x265`, are assumed WEB-DL (previously search guessed HDTV and
  import rejected them as `unknown-1080p`) and are labelled "assumed". DVD
  imports now match the DVD quality.
- Stop import from blocking files on quality. Profile, cutoff, disabled-upgrade
  and custom-format score problems are now warnings in the workflow timeline and
  import preview, including for downloads Loom did not grab. Releases you
  download manually override the quality profile and are flagged when outside
  the profile or below the cutoff.
- Hold imports that would replace a better file in Activity → Reviews instead
  of rejecting them. Approving replaces the file and resumes the import;
  grabbing a lower-quality release warns that approval will be needed.
- Stop treating numbered title segments such as `Breaking.Dawn.Part.1` as
  unfinished downloads. Keep temporary-file suffix and unpacking-folder checks.
- Honor an allowed Unknown quality tier for first imports with a known resolution
  but no source, such as `1080p HEVC` releases. Keep the detected `unknown-1080p`
  metadata and require review before an unknown-quality file replaces a known
  one.
- Fix creating and editing quality profiles with multiple custom-format scores
  by sending the correct format IDs. Reject missing or duplicate IDs before
  replacing scores, roll back failed saves, and let profiles recover from invalid
  score entries left by earlier failed saves.
- Apply assigned custom-format points and minimum scores during movie and
  episode imports and previews. Share source, codec and quality metadata between
  format testing, acquisition and imports, and enforce post-download file rules.
- Let the custom-format tester use a saved profile's actual points and minimum
  instead of presenting unconfigured zeroes as a meaningful score. Keep custom
  formats reachable in the quality-profile dialog as more qualities are selected.
- Keep title-folder rescans available for missing movies and series. Discover
  manually added library files, repair stale registrations and availability,
  and refresh quick-action eligibility after scanning while preserving folder
  containment and incomplete-file safeguards.
- Apply the global media card size to collection grids and their members.
  Combined collection posters now use the same dimensions as library posters.
- Recognize resolution-tagged scene `WEB` releases (such as `1080p WEB H264`)
  as WebDL so imports no longer reject them as unknown quality.
- Keep replacement destinations continuously available to macOS readers during
  publication and registration rollback by atomically swapping files and using
  the displaced original directly, without redundant backup hardlinks.
- Match movie imports without treating IMAX, Dolby Vision, HDR, or other
  release metadata as part of the title; tolerate catalog punctuation safely.
- Import provider-confirmed named re-releases, such as Endgame Encore, as
  separate editions of the original movie. Preserve both copies, keep quality
  comparisons within each edition, and retain edition tags during renaming.
- Serialize Discord notifications per webhook and honor the response's
  `retry_after` value and rate-limit reset headers to avoid repeated
  rate-limit failures during alert bursts.

## [0.4.5] - 2026-11-17

Includes changes originally prepared for the unpublished v0.4.2, v0.4.3 and
v0.4.4 release attempts.

### Changed

- Run the full Linux, macOS and Windows Go CI matrix on PRs and `main` pushes
  before preparing release versions or tags, as well as on `v*` tags. Keep
  ordinary prerelease branch pushes Linux-only, with four race shards per OS
  and the existing fail-closed aggregate checks.
- Expand bug reports into structured version, deployment, reproduction,
  expected/actual behavior and redacted diagnostic fields. Direct general
  questions and setup help to Discussions, and disable blank issue creation.
- Refresh the roadmap and related capability/migration documentation against
  the implementation, separating published `v0.4.1` from newer source, marking
  experimental and incomplete workflows, and explicitly noting that
  Usenet/NNTP has not been tested at all.

- Publish detailed release-page notes from the matching versioned section of
  this changelog instead of generated commit lists. The trusted publisher reads
  the tagged source commit and rejects missing or empty notes before publishing.
- Split Go CI race/coverage testing into four deterministic package shards per
  applicable OS, with role-specific rolling build caches and merged coverage.
  Keep the existing required Go checks as fail-closed aggregate gates and run
  workflow-engine tests separately without race instrumentation.
- Move production publishing into the separately protected
  `Ebenderooock/loom-publisher` repository. Loom workflows observe
  App-authenticated publication results without publishing credentials;
  public releases, downloads, and status/version badges remain on Loom.
  Support both `prelease/X.Y.Z` and `prerelease/X.Y.Z` image channels.
- Keep title searches open after adding, support selections across searches
  with shared add settings, and remember the last successful quality profile
  for the browser-tab session. Compact mobile add views with expandable
  synopses and cast/crew.
- Skip equal- or lower-quality duplicate music imports without failing the
  batch, and reuse the unique existing track to resolve duplicate album matches.
- Slide the selection highlight between main and settings navigation items.
  Respect the device's reduced-motion preference by moving it immediately.
- Keep the settings navigation aligned and its focus indicators visible, and
  use readable mobile form-control text to avoid involuntary input-focus zoom.
- Make movie, series, music and Discover grids responsive, with configurable
  poster sizes that remain usable on narrow screens.
- Decode MusicBrainz disc and track positions as numbers so album track lists
  and music imports load correctly. Report invalid metadata responses separately
  from network failures.
- Confirm release retries in place across download and music search surfaces,
  including completed downloads whose import failed, while protecting active
  downloads and retaining blocklist checks.
- Restore music import previews and matching for edition-qualified album tags,
  hydrate missing album tracks, and show compact artist biographies with
  inline expansion and movie/TV-style detail actions.
- Use one completion path for new imports, verified existing files and replacements,
  sharing history recording, sidecar handling and source cleanup.
- Treat unavailable download paths during import validation as retryable
  operational failures, not suspicious-content reviews.
- Repair duplicate episode-file registrations with migration 0103 and enforce
  one record per episode/path. Repeated imports update that record atomically
  with episode availability instead of creating duplicates that block replacements.
- Pass the shared quality profile store into the production import pipeline so
  imports can enforce assigned profiles instead of failing with an unavailable-store error.
- Stage import copies beside their destination and publish complete files
  without blindly overwriting collisions. Matched movie and episode imports
  can replace equal or better, profile-accepted files even without a recycle
  bin; downgrades and unrelated files remain protected. Recover fully copied
  destinations after a crash even if import history was not yet recorded.
- Avoid full-file hashing during import scans on NAS storage. Saved metadata
  matches are labelled Previously imported, distinct from content verification;
  actual import skipping and source deletion still verify identity or SHA-256.
  Migration 0102 records destination metadata for new successful imports.
- Run Downloads / Imports scans in the background with progressive, paged
  results and cancellation instead of waiting for large scans to finish in
  one request, avoiding reverse-proxy 524 timeouts.
- Upgrade the Go toolchain to 1.26.11 across CI and container builds to fix
  the net/http MaxBytesReader header race (GO-2026-6859).
- Update the grouped Go dependencies, including Rain, SQLite, OpenTelemetry,
  Prometheus, OIDC, pgx and Goose, with their required transitive dependencies.
- Update grouped web dependencies; keep TypeScript on 6 until
  typescript-eslint supports 7 and Tailwind on 3 pending the v4 config/CSS
  migration.

### Added

- Safe quick actions in movie and series details: sync registered media with
  Plex, refresh metadata, check registered library files, view scoped import
  history, and copy a verified folder path. These actions do not download media
  or ingest unregistered files. Import completion refreshes connected media
  servers.
- Synology package builds for prerelease branches and published releases, with
  run artifacts containing the `.spk` and build-input metadata. DSM package
  revisions allow a stable build to upgrade a prerelease; packages remain
  separate workflow artifacts rather than GitHub release assets.

- Global appearance controls in Settings: Light, Dark, AMOLED or System theme,
  accent presets, and a background image URL with preview and dimming. Admin
  changes persist across devices; the header theme toggle shares these settings.
  Admins can define a custom primary/secondary/accent/background palette and
  upload a PNG, JPEG or WebP background (up to 5 MiB) stored in the database
  (`POST/GET /api/v1/appearance/background`); existing settings keep working.
  The Loom logo follows the custom palette and keeps its original colors by
  default.

- Music support in Downloads / Imports: audio scanning, automatic tagged-track
  matching, and manual album/track selection, including standalone albums and
  compilations. Imports transfer files into the assigned media library and
  distinguish queued work from completion. Episode re-imports now use the series
  library root; Music imports report partial failures and preserve replacement
  track registration when an upgrade reuses the destination path.

- Standalone MusicBrainz album management for compilations and multi-artist
  albums, preserving all credited artists without creating contributor artist
  records. Albums can be browsed in the Albums view, show in a movie-style
  detail drawer with editions, tracks, availability and monitoring actions, and
  organize beneath `Various Artists`. Added `GET/POST /api/v1/albums` and
  `GET /api/v1/albums/lookup`; migration 0100 makes the managed artist optional
  and stores album library/profile and artist-credit metadata.

- Native service installer scripts for Windows, Linux/systemd, and macOS/launchd,
  bundled into platform release archives, with Windows amd64/arm64 release builds.
- Installation pathways for Raspberry Pi, Docker/Compose, Kubernetes/Helm,
  Flux GitOps, and Synology Container Manager or native `.spk` manual upload,
  with persistent storage, permissions, upgrade, and backup guidance.

- Music artwork and details: artists show a photo, background, logo,
  biography, origin, active years and MusicBrainz rating; albums show a cover,
  description and rating. Artwork comes from fanart.tv (optional API key) and
  TheAudioDB (free shared key by default), configured under **Settings → Music
  Profiles → Artwork** or with `LOOM_FANART_API_KEY` and
  `LOOM_THEAUDIODB_API_KEY`. Artists and albums link to Spotify, Apple Music,
  YouTube Music and other services listed on MusicBrainz. A new **Refresh
  Metadata** action updates one artist. See
  [`docs/music.md`](docs/music.md#artwork-and-details).
- Music artist detail drawer with artist, album and per-track monitoring,
  metadata refresh and folder rescan actions, automatic and interactive album
  search, expandable track availability, an edit dialog for monitoring and
  profiles, and Files and History sections. New endpoints:
  `GET /api/v1/artists/{id}/files`, `GET /api/v1/artists/{id}/history` and
  `PUT /api/v1/albums/{id}/tracks/{trackId}/monitoring`.

- Music metadata source setting: admins can keep the public MusicBrainz API or
  point Loom at a self-hosted mirror or hosted MusicBrainz-compatible service,
  with its own request rate, an optional auth header and an option to keep
  artist search on public MusicBrainz. Requests to `musicbrainz.org`, including
  retries, are always spaced at least one second apart. See
  [`docs/music.md`](docs/music.md#metadata-source).

- Persistent file-level import queues with bulk selection, live progress,
  individual file outcomes, restart recovery, and failed-file retries.
  Season packs match each episode independently; verified successful files
  are hidden from scans by default. Torrent-blocked imports wait for the
  client to release files without exhausting retries, and safety-held imports
  require review approval before retrying.
- Music capability management: select an album's MusicBrainz edition, manage
  audio quality and metadata profiles, and search for missing tracks in
  partially available albums. Completed music downloads now import into the
  configured library; higher-quality replacements preserve the previous file
  in the recycle bin. See [`docs/music.md`](docs/music.md).

### Fixed

- Cancel and drain background API-key usage updates before closing authentication
  storage, preventing intermittent Windows test cleanup failures on a locked
  database without delaying authentication requests.
- Correct Windows import regression fixtures: check live-path and byte safety
  when Windows rejects an open-target replacement, including delete-sharing
  readers, and require successful replacement after readers close. Mark large
  metadata-scan fixtures sparse before extending them on NTFS, retaining the
  32 GiB no-payload-read check without allocating it.
- Stop bare-episode matching at Windows drive and UNC roots, preventing manual
  imports from hanging while retaining ancestor series context.
- Make Windows release tests handle CRLF episode-pack fixtures and filesystems
  that do not enforce POSIX directory permissions.
- Synology package: install no longer fails when preinst runs before DSM sets
  package paths; the install/upgrade wizard asks for media and downloads shared
  folders so DSM grants `sc-loom` access, and granted shares become folder-picker
  roots. `LOOM_FILESYSTEM_ALLOWED_BROWSE_ROOTS` now accepts a comma-separated list.
- Deluge 2.x connection tests use `daemon.get_version` instead of the removed
  `daemon.info` method.
- External download clients (qBittorrent, Transmission, Deluge) share one
  cached status snapshot per client with failure backoff, so frequent UI and
  background polling no longer gets clients rate-limited. The built-in torrent
  client is unaffected; the Downloads page shows client errors.
- Import Existing dialogs show progress and scan errors instead of a blank dialog.
- Album search tries the next matching release when the best one was already
  attempted (for example after a failed import) instead of failing with
  "acquisition deferred".
- Monitoring a music album now also monitors its tracks. Previously, tracks
  stayed unmonitored when an album was monitored later, so searches skipped
  them.
- Music imports no longer fail with `could not match audio track` when
  MusicBrainz is temporarily unavailable: the import reports that the album's
  track list could not be loaded and the next attempt fetches it again. The
  library scanner skips such files instead of listing them as unmatched.
  Tagged titles with qualifiers such as `(feat. Kiiara)` or `(album version)`
  now match the MusicBrainz track when the match is unambiguous. MusicBrainz
  requests identify Loom with its version and project URL, and retry waits
  stop when the request is cancelled. Each failed import now sends a single
  "Import Failed" notification instead of two.
- Music artist catalogues now include only official studio albums, EPs and
  singles, deduplicated across editions. Metadata refresh hides legacy excluded
  entries without deleting existing audio files or their records.
- Manual release search keeps Download visible without horizontal scrolling,
  with wrapping release metadata, phone-friendly rows, compact diagnostics and
  independently scrolling results. Download actions show sending, success and
  retryable error states and prevent duplicate submissions.
- Music artist search no longer fails with `Unexpected token '<'` after the
  Music feature is enabled at runtime: the flag now gates the music API per
  request instead of only at startup. Unknown `/api` paths return a JSON 404
  instead of the web app's HTML, and the artist folder rescan button uses the
  correct API path.
- TV monitoring now works at the show and season level. Each season, including
  Specials, has its own monitor toggle that is kept across metadata refreshes.
  Specials no longer count toward show completeness and new specials start
  unmonitored. See [`docs/api.md`](docs/api.md#tv-monitoring-and-completeness).
- Collection and Discover cards now match library card status, including
  Downloading, Importing, Available and series episode progress, with shared
  badges and status strips instead of inferring availability from file presence.

### Upgrade notes

- Back up the database and configuration before upgrading. Migrations 0100,
  0102 and 0103 update music album ownership, import metadata and duplicate
  episode-file registrations. Migration 0103 does not delete media files.
  Rolling back requires the previous binary and its pre-upgrade database backup.
- Production publishing now depends on the separately protected publisher;
  maintainers must complete the coordinated
  [publisher cutover](docs/deployment.md#owner-setup-and-cutover).

## Historical notes through 0.4.1

These cumulative notes were already present in the published `v0.4.1` source.
They are retained here as history, not changes introduced in 0.4.5; earlier
releases did not consistently split the changelog into versioned sections.

### Added

- Collection management: delete collections without touching library media
  (deleted sources are not rediscovered until imported again), add real library
  or TMDB titles with a shared picker, "Add to collection" from movie/show
  drawers and library bulk selection, a collection quality default with an
  explicit previewed "Apply to existing members", and previewed bulk add/search
  for selected titles or the whole collection.
- Automatic, resumable background collection discovery across the full
  movie/show library, with fair batches, progress and retryable errors.
- Library-style poster cards and right-side title drawers with inline add
  settings across Discover and Collections, including narrow-screen layouts.

- Standalone persistent Collections for mixed movie/TV groupings, with optional
  library/media/status filters, multiple simultaneous TMDB/IMDb/TVDB source
  references, explicit source imports and library-based candidate discovery.
  Administrators can create/edit collections, add local members, exclude/restore
  members, retry source refreshes, and merge collections transactionally.
  Exact external IDs deduplicate members; names/overlap never imply collection
  identity. Merged links remain valid and refresh preserves local intent.
  Added members open normal library management; missing members share title
  details and the existing explicit add form. Source access failures remain
  visible without discarding previous membership.

- Share full title details and explicit library-add settings across movie, TV,
  music, Discover, and person search. Requests reuse read-only details while
  retaining request permissions and approval semantics. Discover defaults are
  visible/editable and source tracking can be retried without a duplicate add.

- Interactive search hides blocklisted releases by default and offers an
  **Ignore blocklist** option to show and grab them. Manual grabs of blocklisted
  releases are rejected unless `ignore_blocklist` is set; `POST
/api/v1/blocklist/check` reports blocklist matches for candidate releases.

- Import IMDb Most Popular Movies/TV, Top 250 Movies/TV, and Bottom 100 Movies
  charts by pasting their URLs into the IMDb List / Chart import source.

- Manage all on-disk files from movie, show and season details, including samples,
  subtitles and extras. Administrators can select files for explicitly confirmed
  recycling or permanent deletion, with per-file audit records and immediate
  movie/episode and fulfilled-request availability reconciliation.

- Separate immutable request fulfillment history from current file availability,
  monitoring and media-server observations. Add explicit owner/admin re-requests
  with global active deduplication and normal rolling quotas, mount-identity
  guarded reconciliation, dry-run audits and per-item outcomes. Requests and chat
  status now distinguish historical fulfillment from present/missing/unknown
  files. Migration 0080 preserves legacy fulfillment timestamps.

- Persistent, atomic provider/account API budgets with explicit shared indexer
  groups, conservative remaining/reset signals, per-attempt retry accounting,
  and visible budget skip/resume reasons for manual and automated searches.

- Explain release identity, parsed numbering, quality tiers, profile-specific
  custom-format contributions, numeric policy limits and accepted-result ordering
  using the production acquisition engine. Manual search includes read-only policy
  previews; search logs retain the same evidence for new searches.

- Interactive calendar entries open movie and show detail drawers with search
  actions, labeled acquisition and monitoring states, and expandable busy days.
- Discover cards have separate quick-add and full-details controls, with an
  add-to-library action in the detail drawer using the import list's settings.
- Experimental native Android TV home companion with Loom movie/series
  catalogs, TV apps, settings, and input switching with OEM fallbacks.
- Expiring TV pairing with signed-in browser approval, one-time delivery of
  a dedicated revocable API key, and retained manual API-key setup.
- Isolated `prelease/<semver>` CI and container publishing, starting with
  `prelease/0.2.9`, without advancing stable or main image tags.
- Stable download-client queue ordering in Downloads, with selectable sorting
  by queue position, download speed, time to completion or status and reversible
  sort direction.
- **Grow your library and Collections.** Discover new movie and series
  suggestions from TMDB using recurring cast/directors, genres, related titles
  and movie-set gaps without requiring Import Lists. Browse missing/upcoming
  collection members, persist per-user dismissals, and explicitly add titles
  through the existing dialogs with immediate search off by default.

### Documentation

- Propose independent permanent 1080p/4K version tracks in ADR-0027, including
  default-track compatibility, migration and acquisition/import/deletion
  isolation. This is design work only; concurrent tracks are not implemented.

### Security

- Upgrade `golang.org/x/net` to v0.62.0 and its required Go dependencies to
  address GO-2026-6860 and GO-2026-6866 in HTML parsing and rendering.
- Require administrator access for integration configuration changes and tests,
  redact stored credentials in responses, and preserve unchanged secrets on edit.
- Upgrade the Go toolchain to 1.26.10 across CI and container builds, and update
  OpenTelemetry, gRPC, Gorilla WebSocket, and Go networking/text dependencies
  (including required transitive updates) to address known vulnerabilities.

### Fixed

- Opening a title whose local ID contains punctuation (for example `%`, `:`,
  `&`) no longer fails with a 500 after adding it from a collection; route IDs
  are encoded by the UI and decoded exactly once by the API.
- Stop stalled downloads from staying in "Downloading": stalled workflows now
  fail, reset the movie/episode status and trigger a fresh search. Stall
  detection ignores client/network outages, catches downloads that never start,
  tolerates briefly missing items, recovers late completions, and honors the
  `downloads.check_for_stalled`, `stall_timeout`, `stall_action` and
  `max_retries` settings. Stalled releases are blocklisted so they are not
  grabbed again.
- Recognize TMDb-added movies in IMDb Discover lists using exact cross-provider
  ID mappings, cache resolved identities, and prevent duplicate additions.
  Movie metadata refresh also retains IMDb and TVDb IDs.
- Populate Discover artwork directly from IMDb lists, watchlists, and charts,
  including existing entries missing posters when their lists sync again.
- Make downloaded-title imports recoverable: coordinate a single import owner,
  retain source media until verification and library registration succeed, retry
  partial batches using preserved paths, and resume interrupted import cleanup.
- Restore public IMDb list and watchlist imports through IMDb's GraphQL endpoint,
  including pagination and support for previously saved legacy RSS list URLs.
- Default newly added movies and TV shows to the **Any** quality profile when
  none is selected, including Discovery additions. Highlight existing titles
  without a quality profile in library and detail views so they can be repaired.

- Reject conflicting embedded external IDs even when a release title matches,
  and reject ambiguous multi-season/complete-series packs instead of treating the
  first parsed season as proof of coverage.

- Persist pre-grab acquisition failures in download history with sanitized
  stage reasons, restart-safe admission, bounded retries and administrator
  recovery/blocklist actions in Activity.

- Enforce rolling-search quotas per admitted indexer query and retain retry
  eligibility after failed, cancelled or fully skipped searches.
- Mark requests fulfilled only after imported files satisfy availability checks,
  reconcile fulfillment periodically, and reject negative music request quotas.
- Prevent imports from overwriting existing destinations or following symlinks,
  and preserve moved files when a library update fails.
- Movie searches now send the library year and resolve identity from library metadata
  server-side, preventing older same-title releases from bypassing year validation.
  Movie imports reject conflicting release years even when a workflow links the
  download to a library item, while retaining the existing one-year tolerance.
- Add read-only per-library health reporting with bounded and cancellable execution,
  evidence and uncertainty for suspected samples/duplicates/orphaned records/missing files,
  mount and incomplete-scan safeguards, protected-item detection (hardlinks, versions, extras,
  subtitles), and persisted dismissal/recheck state plus non-executable action previews.
- Calendar movies that are downloading or importing are no longer shown as available.
  Calendar episode entries now include their parent series ID.

## [0.1.1] - 2026-06-09

### Added

- **Music capability (Lidarr parity).** A full Music media domain —
  Artist → Album → Track — alongside Movies and TV, enabled by default. Backed by
  MusicBrainz + Cover Art Archive metadata (no API key). Includes monitored
  artists/albums with track-level completeness, audio quality profiles with
  custom-format scoring, metadata-profile filtering, a music-aware
  scanner/organizer/import pipeline, automated search/grab via the shared indexer
  and download plumbing, per-track cutoff-unmet upgrades, RSS new-release
  discovery, music import lists, a `/music` UI (artist grid + artist/album detail,
  interactive search & grab, bulk monitor/search), calendar release events, and
  artist requests through the requests portal and the Telegram/Discord chat bots
  (with per-user music quota and chat-approval defaults). Database migrations
  0069–0073 (sqlite + postgres).

- **Stateful workflow engine** (`internal/workflows/`). Replaces the old stateless
  "grabs" package with a full state machine tracking search → grab → download →
  import → completion. Includes automatic retry with exponential backoff (up to 3
  attempts), stale-download detection (4h timeout), and self-healing that resets
  media to "missing" on final failure so auto-search can re-acquire. REST API at
  `/api/v1/workflows` (list, get, cancel, retry, delete). Background scheduler
  handles stale detection, retry processing, and completed-workflow pruning.
  See [docs/workflows.md](docs/workflows.md).

- **Phase 5c — Custom formats with Radarr-compatible scoring.** Extends Phase 5b (quality
  definitions/profiles) with flexible release scoring rules. Implements
  `internal/movies/custom_formats.go` service layer with `ValidateCustomFormat()`,
  `EvaluateCustomFormats()`, and stateless filter matching. Eight condition types:
  equals, regex, range, in, gt, gte, lt, lte. Eight allowed fields: codec, source,
  year, bitdepth, resolution, hdr, audio, language. Filters use implicit AND logic
  (all must match). Score formula: FinalScore = (quality_tier_order × 100) +
  sum(matching_custom_format_scores). Database migration `0014_custom_formats.sql`
  adds `custom_formats` and `custom_format_filters` tables with soft-delete support
  and CASCADE delete for atomicity. Repository layer implements full CRUD
  (AddCustomFormat, GetCustomFormat, UpdateCustomFormat, DeleteCustomFormat,
  ListCustomFormats, GetCustomFormatByName). Service integration delegates to
  custom format service. HTTP handlers: 6 endpoints (list, create, get by ID,
  update, delete, test). OpenAPI spec updated with CustomFormat, CustomFormatFilter,
  and request/response schemas. Comprehensive unit tests (15+) cover field
  allowlist, condition validation, filter matching, edge cases, ReDoS protection.
  See [ADR-0026](docs/adr/0026-custom-formats-architecture.md) for design
  rationale and future work (Phase 5d: release-name parser for numeric conditions,
  Phase 5e: OR logic support, performance optimization). All tests pass `-race`.

- **Phase 4e — Metadata orchestration router.** Builds on Phase 4a–4d
  (metadata service + providers TMDB, TVDB, MusicBrainz) with a concurrent
  fan-out layer that returns the first successful metadata match within a
  10-second total timeout (3s per provider, parallel execution). New
  `internal/metadata/router.go` package implements `ResolveMovie()`,
  `ResolveSeries()`, `ResolveEpisode()` methods that try external ID
  lookups first, then fall back to title-based search. Uses `errgroup.Group`
  for concurrent provider queries; avoids sequential bottleneck (3 providers
  at 1s each = ~1s parallel, not 3s sequential). Router integrates with
  downloads module: after successfully queuing a download, calls metadata
  router in a background goroutine (non-blocking) to enrich with movie/series
  metadata, emitting `TopicMetadataEnriched` or `TopicMetadataFailure`
  events to downstream subscribers (search indexes, release tracking).
  New event types: `MetadataEnrichedEvent` (download + matched metadata),
  `MetadataFailureEvent` (download + reason). Configuration via env vars:
  `LOOM_METADATA_PROVIDERS` (comma-separated list, default:
  tmdb,tvdb,musicbrainz), `LOOM_METADATA_TIMEOUT` (default: 10s),
  `LOOM_METADATA_CACHE_ENABLED` (default: true). Downloads router enhanced
  with optional metadata router field; on successful download queue,
  spawns background enrichment goroutine that publishes metadata events.
  All router and downloads changes pass `-race` flag. See
  [ADR-0025](docs/adr/0025-metadata-router-integration.md) for fan-out
  rationale (why concurrent beats sequential, why total timeout beats
  per-provider timeout) and integration pattern (non-blocking background
  enrichment). Docs updated in `docs/metadata.md` with router section.
  Tests: 10+ new tests covering resolve by ID, search fallback, no match,
  timeout handling, partial results (first succeeds, others slow), concurrent
  race-safe operations, config loading from env vars; all pass `-race`.

- **Phase 4a — Metadata service foundation.** Pluggable abstraction layer
  for movie, series, and episode metadata sourced from external providers
  (TMDB, TVDB, MusicBrainz). New `internal/metadata/` package implements
  a three-tier lookup strategy: in-process cache (TTL 30min for search
  results, 7d for full details, cleaned every 5min), persistent SQL
  repository (SQLite/Postgres, append-mostly with soft expiration),
  and pluggable provider interface (`MetadataProvider` with
  `FindMovie()`, `FindSeries()`, `FindEpisode()`). Service is
  non-blocking (3s per provider, 10s total timeout) and returns first
  successful result or nil on timeout. Metadata is immutable once cached;
  updates require explicit refresh. All types: `MovieMetadata`,
  `SeriesMetadata`, `EpisodeMetadata` carry external IDs (TMDB, IMDB,
  TVDB) as optional pointers for flexible lookup. Repository is
  engine-neutral; implementations dispatch to raw SQL for both SQLite
  and Postgres. Cache uses `sync.Mutex` and is safe for concurrent use.
  Migration 0011 creates `metadata_movies`, `metadata_series`,
  `metadata_episodes` tables with indexes on external IDs. See
  [ADR-0021](docs/adr/0021-metadata-abstraction.md) for design rationale
  and [metadata.md](docs/metadata.md) for integration patterns. Tests:
  13 cases passing with `-race` flag (cache TTL, repository CRUD, service
  lookup chain, timeouts, concurrency). Deferred to Phase 5+: Redis
  caching, provider fallback strategies, metadata refresh webhooks,
  confidence scoring.

- **Phase 3g — Download routing and monitoring.** Bridges indexer intake
  pipeline and download clients via two interconnected services. `Router`
  subscribes to indexer results, applies quality filtering (simple
  seeder-based heuristics for Phase 3; full semantic rules deferred to
  Phase 5), and queues high-quality results on configured download clients
  in priority order. `Monitor` periodically polls clients for status
  updates and emits completion events with duplicate prevention. Both
  services emit typed events (`TopicDownloadQueued`, `TopicDownloadFailed`,
  `TopicDownloadCompleted`) on the event bus for downstream consumption.
  Quality filter: rejects torrents with 0 seeders, accepts Usenet results
  (nil seeders), accepts torrents with >0 seeders. New event types:
  `IndexerResultEvent` wraps `indexers.Result` for bus compatibility;
  `DownloadQueuedEvent`, `DownloadFailureEvent`, `DownloadCompletedEvent`
  carry origin result IDs, client IDs, download IDs, and timestamps. See
  [ADR-0020](docs/adr/0020-download-routing-and-monitoring.md) for design
  rationale and limitations (ClientID inference, flat item tracking).

- **Phase 3f — NZBGet download client.** Second Usenet driver on the
  Phase 3a download-client abstraction. New
  `internal/downloads/nzbget/` package speaks NZBGet's JSON-RPC 2.0
  endpoint at `<base_path>/jsonrpc` (NZBGet 21+), authenticating
  with HTTP Basic (`ControlUsername`/`ControlPassword`) on every
  request and surfacing JSON-RPC `error` envelopes as typed errors
  (`ErrAuth`, `ErrServer`, `ErrNotFound`, `ErrUpstream`,
  `ErrMissingNZBID`, `ErrMalformedNZB`, `ErrConfig`). `Add` covers
  both URL fetches (URL passed as `NZBFilename` with empty
  `NZBContent`, server-side fetch on NZBGet 17+) and raw `.nzb`
  uploads (base64-encoded `NZBContent`), via NZBGet's positional
  `append(NZBFilename, NZBContent, Category, Priority, AddToTop,
AddPaused, DupeKey, DupeScore, DupeMode, PostProcessParameters)`
  signature; tag conventions cover `priority`, `add_to_top`,
  `add_paused`, `dupekey`, `dupescore`, `dupemode`, and
  `pp_<name>=<value>` post-process pass-through. `Status` merges
  `listgroups(0)` and `history(false)` into a single
  `[]downloads.Item`, mapping NZBGet's 17-string queue + history
  vocabulary onto Loom's `ItemStatus` enum in two audited tables;
  `Pause`/`Resume` dispatch on the id list (global
  `pausedownload`/`resumedownload` for empty, `editqueue` with
  `GroupPause`/`GroupResume` for specific ids); `Remove`
  distinguishes `GroupDelete` (preserves history + on-disk bytes)
  from `GroupFinalDelete` (purges both) on `deleteFiles`;
  `Categories` parses `Category{N}.Name`/`Category{N}.DestDir` from
  NZBGet's `config()` RPC with a 30s in-process TTL cache that
  rides out transient errors; `FreeSpace` reads
  `status().FreeDiskSpaceMB` (binary MB→bytes) returning `-1` when
  absent; `Test` issues `version()`. Outbound HTTP composes the
  same proxy + throttle stack as indexers via
  `downloads.TransportForDefinition`. OpenAPI adds an
  `NzbgetConfig` schema documenting the recognised `config` blob.
  XML-RPC fallback, server-side category writes, history retention
  controls, speed-limit control, and TLS-skip are deferred. See
  [`docs/downloads-nzbget.md`](docs/downloads-nzbget.md) and
  [ADR-0019](docs/adr/0019-nzbget-download-client-kind.md).

- **Phase 3b — qBittorrent download client.** First real driver on the
  Phase 3a download-client abstraction. New
  `internal/downloads/qbittorrent/` package speaks the qBittorrent v2
  Web API (qBittorrent 4.1+ and 5.x), authenticates via cookie-based
  `/auth/login`, persists the SID in an `http.CookieJar`, and
  transparently re-logs in once on a 403. Supports magnet / raw
  `.torrent` / URL adds via `/torrents/add` (multipart), with the v1
  infohash returned client-side as the item id. `Status` maps the
  qBittorrent state vocabulary onto Loom's `ItemStatus` enum in a
  single audited table; `Pause`, `Resume`, `Remove(deleteFiles)`,
  `Categories`, `FreeSpace`, and `Test` round-trip the matching v2
  endpoints. Outbound HTTP composes the same proxy + throttle stack
  as indexers via `downloads.TransportForDefinition`. `OpenAPI` adds
  a `QbittorrentConfig` schema documenting the recognised `config`
  blob. See [`docs/downloads-qbittorrent.md`](docs/downloads-qbittorrent.md)
  and [ADR-0015](docs/adr/0015-qbittorrent-download-client.md).

- **Phase 3e — SABnzbd download client.** First Usenet driver on the
  Phase 3a download-client abstraction. New
  `internal/downloads/sabnzbd/` package speaks the SABnzbd JSON API
  (SABnzbd 3.x and newer), authenticating with the operator's apikey
  on every request and surfacing SAB's HTTP-200 `{"status":false,"error":...}`
  envelope as typed errors (`ErrAuth`, `ErrServer`, `ErrNotFound`,
  `ErrUpstream`, `ErrMalformedNZB`, `ErrConfig`). `Add` covers both
  URL fetches (`mode=addurl`) and raw `.nzb` uploads
  (`mode=addfile`, multipart), encoding category, priority, script,
  and post-processing via tag-prefixed `AddRequest.Tags`. `Status`
  merges the live queue and recent history into a single
  `[]downloads.Item`, mapping SAB's queue + history vocabularies onto
  Loom's `ItemStatus` enum in two audited tables; `Pause`, `Resume`,
  `Remove(deleteFiles)` (with queue→history fallback), `Categories`
  (rich `get_config` with `get_cats` fallback, filtering SAB's `*`
  default sentinel), `FreeSpace` (incomplete dir, GB-string→bytes),
  and `Test` (`mode=version`) round-trip the matching endpoints.
  Outbound HTTP composes the same proxy + throttle stack as indexers
  via `downloads.TransportForDefinition`. OpenAPI adds a
  `SabnzbdConfig` schema documenting the recognised `config` blob.
  Server-config management, post-processing scripts management,
  speed-limit control, and TLS-skip are deferred. See
  [`docs/downloads-sabnzbd.md`](docs/downloads-sabnzbd.md) and
  [ADR-0016](docs/adr/0016-sabnzbd-download-client-kind.md).

- **Phase 3a — Download client abstraction.** New
  `internal/downloads/` package providing a pluggable download-client
  registry that mirrors the indexer subsystem: `DownloadClient`
  interface, in-process registry with timeout-bounded fan-out, dual
  SQLite/Postgres repository, service layer with hydrate-on-startup,
  scheduled `downloads.health` job, and a chi-mounted HTTP surface at
  `/api/v1/download-clients` (CRUD + `test`, `categories`,
  `free-space`, `items`, `pause`, `resume`). Migration `0010` adds
  `download_clients` and `download_client_health` on both engines.
  A no-op `builtin/null` driver ships in-tree so the rest of the
  stack is exercisable without configuring a real client; subsequent
  drivers register themselves via `downloads.RegisterKind(...)` from
  their own `init()`. A new `downloads:` config block (with
  `operation_timeout`, `max_parallel`, `health_check_schedule`, and
  `health_check_timeout`) wires defaults; transport composition reuses
  `internal/indexers/throttle` so FlareSolverr/SOCKS/HTTP proxies
  apply uniformly. See [`docs/downloads.md`](docs/downloads.md) and
  [ADR-0014](docs/adr/0014-download-clients-abstraction.md).

- **Phase 2f — Per-indexer rate limiting and retry/backoff.** Every
  outbound indexer request now passes through a token-bucket rate
  limiter (default 60 req/min, burst 5) followed by an exponential-
  backoff retry loop (default 3 retries, capped at 30s) that honours
  `Retry-After` on 429/503 responses. Defaults can be overridden per
  indexer via three new optional fields on the API object —
  `rate_limit_per_min`, `rate_limit_burst`, `retry_max_attempts` —
  and the response surfaces a `rate_limit` block showing both the
  configured override and the effective value. Migration `0009`
  adds nullable INTEGER columns on `indexers` for both SQLite and
  Postgres. Four new Prometheus metrics under `loom_indexer_*`
  expose request outcomes, latency, retries, and rate-limit wait
  time. New package `internal/indexers/throttle`. See
  [`docs/indexers-rate-limits.md`](docs/indexers-rate-limits.md) and
  [ADR-0013](docs/adr/0013-per-indexer-rate-limiting-and-retry.md).

- **Phase 2b — Cardigann YAML definition loader.** New `cardigann`
  indexer kind that loads tracker definitions from
  `<data_dir>/definitions/cardigann/` (override via
  `indexers.cardigann.definitions_dir`) and drives login + search
  flows through CSS/XPath selectors and a small filter chain. The
  API never accepts inline definitions — operators distribute YAML
  out-of-band — and the indexer config references a definition by
  filename. Implements the form/post/cookie login modes, the
  most-used filters (replace, trim, regexp, querystring, prepend,
  append, split, lowercase, uppercase, join), and the standard
  Newznab category-name lookup (`Movies/HD`, `TV/HD`, …). New
  package `internal/indexers/cardigann`. See
  [`docs/indexers-cardigann.md`](docs/indexers-cardigann.md) and
  [ADR-0012](docs/adr/0012-cardigann-yaml-definition-loader.md).

- **Phase 2d — Newznab/Torznab aggregator server.** Loom now
  presents every enabled indexer as a single Prowlarr-compatible
  Newznab/Torznab endpoint, mounted at both `/api` (the canonical
  Prowlarr-compat path) and `/api/v1/aggregate` (Loom-namespaced
  alias). Supports `t=caps`, `t=search`, `t=movie`, `t=tvsearch`,
  `t=music`, `t=book`. Caps document is the union of every
  indexer's modes/categories/supported IDs. Authentication is via
  the existing API key store, supplied as `?apikey=…` (with
  `X-Api-Key` accepted as a fallback) and surfaced as Newznab-shape
  XML errors. Per-indexer failures during a fan-out are logged and
  dropped from the response rather than failing the whole request,
  matching Prowlarr's partial-success semantics. New package
  `internal/indexers/newznabserver`. See
  [`docs/indexers-aggregator.md`](docs/indexers-aggregator.md) and
  [ADR-0011](docs/adr/0011-newznab-aggregator-server.md).

- **Phase 2g — indexer & proxy management UI.** New `/indexers` and
  `/proxies` pages in the React frontend, with create/edit/delete
  dialogs, manual search per indexer (via the fan-out endpoint scoped
  with `indexer_ids`), health badges with a 24 h staleness rule,
  credential-masked proxy URLs, and PATCH null-vs-omit `proxy_id`
  semantics matching the OpenAPI contract. Typed fetch client parses
  the `{error: {code, message}}` envelope into an `ApiError`, surfacing
  `409 proxy_in_use` inline. See
  [`docs/web/indexers-ui.md`](docs/web/indexers-ui.md) and
  [ADR-0010](docs/adr/0010-indexers-and-proxies-ui.md).

### Changed

- **Indexers — first-class torrent fields on `Result`.** Added
  `Infohash`, `MagnetURI`, and switched `Seeders`/`Peers` to `*int` on
  `internal/indexers.Result` so torrent metadata no longer rides on
  the unrelated `Quality` field. Torznab parsing populates all four
  from the matching `<torznab:attr>` tags; Usenet results leave the
  torrent fields zero/nil, which lets callers tell "indexer didn't
  report this" apart from "torrent has zero seeders right now". The
  OpenAPI `Result` schema gains `infohash`, `peers` (replacing the
  unused `leechers` placeholder), `magnet_uri`, and `quality`
  properties with descriptions.

### Added

- **Phase 0 — bootstrap.** Repository skeleton, AGPL-3.0 license,
  `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, GitHub issue
  templates, GoReleaser config, multi-arch Dockerfile, and the first
  five ADRs (language, storage, API, auth, observability). (`2d291e6`)
- **Phase 1a — platform kernel.** Layered Viper config with hot-reload,
  `slog` JSON logging with PII redaction, OpenTelemetry SDK + OTLP
  exporter, Prometheus `/metrics`, pprof gating, in-process event bus,
  cron-style scheduler, chi-based HTTP server with health probes
  (`/healthz`, `/livez`, `/readyz`) and `/api/v1/system/status`. (`f0ea941`)
- **Phase 1b — storage layer.** Two-engine database abstraction
  (SQLite via `modernc.org/sqlite`, Postgres via `jackc/pgx`), embedded
  goose migrations per engine, sqlc-generated query packages, schema
  meta table, and a unified `Querier` interface. (`10bdae3`)
- **Phase 1e — frontend scaffold.** React 18 + TypeScript + Vite +
  TanStack Router/Query + shadcn/ui + Tailwind app under `web/`,
  including ESLint flat config, Prettier, Storybook, Playwright. (`1b2fb09`)
- **Phase 1d — persistent scheduler.** Cron-driven scheduler in
  `internal/kernel/scheduler` backed by `robfig/cron/v3` and the
  `scheduled_jobs` table. Run history (`last_run_at`, `next_run_at`,
  `last_status`, `last_error`) survives restarts. Idempotent
  `Register`, per-job `TryLock` to prevent overlapping runs,
  bounded-grace shutdown, configurable timezone, and a built-in
  `system.housekeeping` job (`PRAGMA optimize` / `VACUUM ANALYZE`
  every 6 hours). New config keys: `scheduler.enabled`,
  `scheduler.timezone`, `scheduler.shutdown_grace`. Migration
  `0005_scheduled_jobs_status.sql` adds `enabled`, `last_status`,
  `last_error` columns on both engines. ADR-0006.
- **Phase 2a — indexer core.** Pluggable indexer abstraction in
  `internal/indexers`: an `Indexer` interface, a concurrency-safe
  `Registry` with bounded fan-out search, an engine-dispatched
  `Repository` over sqlc-generated SQLite and Postgres queries, a
  `Service` orchestrator with hydration and CRUD, a `HealthChecker`
  hosted by the persistent scheduler, and the first kind
  (`builtin/null`) used to exercise the full surface end-to-end.
  HTTP routes under `/api/v1/indexers/*` (list, create, get,
  replace, patch, delete, caps, test, search) with a structured
  `{error:{code,message}}` envelope. Storage migration adds the
  `indexers` and `indexer_health` tables on both engines. New config
  keys: `indexers.search_timeout`, `indexers.max_parallel`,
  `indexers.health_check_schedule`, `indexers.health_check_timeout`.
  ADR-0007.
- **Phase 2c — Newznab + Torznab outbound client.** First-class
  support for querying existing Newznab and Torznab feeds, registered
  under kinds `newznab` and `torznab`. Single-binary client at
  `internal/indexers/newznab` covers `t=caps`, `t=search`,
  `t=tvsearch`, and `t=movie`, with typed error taxonomy
  (`ErrAuthFailed`, `ErrCapsParse`, `ErrRateLimited`, `ErrUpstream`,
  `ErrTimeout`, `ErrMalformedXML`). Caps documents are cached on
  `indexer_health.last_caps_json` so a restart doesn't blank-state
  every indexer; the cache is wired through a new `CapsCache`
  interface (`internal/indexers/caps_cache.go`) with both engine
  implementations. Storage migration `0007_indexer_caps_cache.sql`
  adds the column on both engines (TEXT on SQLite, JSONB on
  Postgres). Operator slip-ups (trailing `/` on URL, embedded
  `?apikey=`) are tolerated by `parseConfig`. Search routes between
  modes based on the inbound `Query` (imdb/tmdb → movie, tvdb /
  season → tvsearch, otherwise plain search). ADR-0008.
- **Phase 2e — Indexer outbound proxies.** New
  `internal/indexers/proxies` package and `proxies` table
  (migration 0008) with full CRUD at `/api/v1/proxies/*`.
  Supported kinds: `http`, `https`, `socks5`, and `flaresolverr`.
  Indexers gain a nullable `proxy_id` FK; setting it routes all
  outbound traffic from that indexer through the matching proxy
  row. The proxies service implements a new
  `indexers.TransportProvider` interface and caches one
  `http.RoundTripper` per proxy ID; the cache is invalidated on
  any Replace/Patch/Delete. The FlareSolverr transport POSTs
  `request.get` to `<URL>/v1` and synthesises a Go `*http.Response`
  from the solution envelope; opt-in `session_mode: shared`
  reuses one FlareSolverr session per proxy row. `DELETE` on a
  proxy that any indexer still pins returns `409 proxy_in_use`
  with `details.indexer_ids` enumerating the blockers.
  `POST /api/v1/proxies/{id}/test` runs a real probe (HTTP fetch
  for HTTP/HTTPS/SOCKS5; `sessions.list` for FlareSolverr). New
  kernel keys `indexers.proxies.flaresolverr_default_timeout` and
  `indexers.proxies.test_probe_url`. New direct dependency:
  `golang.org/x/net/proxy` (SOCKS5). ADR-0009.
- **Documentation baseline.** `docs/` developer documentation
  (architecture, configuration, observability, storage, API,
  development, deployment, security), per-package `doc.go` comments,
  OpenAPI 3.1 spec stub at `api/openapi/loom.yaml`, public roadmap,
  PR template, code-owners placeholder.

### Changed

- **Scheduler API replaced.** The Phase-1a in-memory ticker scheduler
  has been removed. `scheduler.Register` now takes a unique job name,
  a cron expression, a `HandlerFunc(ctx) error`, and an optional
  payload, and persists through a `Store`. Callers must construct the
  scheduler via `scheduler.New(cfg, store, logger, clock)`; the
  binary wires this in `cmd/loom/scheduler.go`.
- **Newznab/Torznab `httpClientFactory` signature.** The internal
  `httpClientFactory` in `internal/indexers/newznab` now takes
  `(cfg, def)` (was `(cfg)`) so it can resolve a per-definition
  `http.RoundTripper` via `indexers.TransportForDefinition`. Affects
  in-tree callers only; no public API change.

### Fixed

- _(none yet)_

### Security

- _(none yet)_

[Unreleased]: https://github.com/ebenderooock/loom/compare/v0.4.5...HEAD
[0.4.5]: https://github.com/ebenderooock/loom/compare/v0.4.1...v0.4.5
[0.1.1]: https://github.com/ebenderooock/loom/compare/v0.1.0...v0.1.1
