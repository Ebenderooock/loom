# Playlist import

Loom can perform a one-time import from a selected Spotify playlist into a
chosen Loom music library. Spotify is read-only for playlist contents: Loom
does not create or maintain a playlist, write changes to Spotify, remove music
from Loom, or start searches as part of this import.

Each playlist item is resolved by its ISRC through MusicBrainz. Loom reads the
ISRC JSON lookup's `recordings` and artist credits, then browses every linked
release for each recording using MusicBrainz's paginated release endpoint.
Release-group IDs and album titles come from those linked release records. Loom
requires an exact track title, artist-credit, and album-title match before
adding the release group. It verifies every browse page against MusicBrainz's
`release-count` and `release-offset`; an incomplete page, changing total,
duplicate release, or missing release-group ID fails resolution rather than
selecting from a partial candidate set. Missing, unsupported, or ambiguous
items remain visible in the results; Loom does not guess. Existing albums are
not duplicated, and matched albums are monitored in the selected library. An
album already assigned to a different Loom library is not moved.

The ISRC lookup does not accept `recordings` as an `inc` parameter. Loom uses
`inc=artist-credits` on the ISRC lookup and `inc=artist-credits+release-groups`
on the paginated release browse. See the [MusicBrainz Web
Service](https://musicbrainz.org/doc/MusicBrainz_API) and its [API
examples](https://musicbrainz.org/doc/MusicBrainz_API/Examples).

## Spotify application setup

1. Create a Spotify developer application and register the exact redirect URI
   shown on Loom's playlist-import page.
2. Provide its client ID and client secret to Loom, then authorize the Spotify
   account whose playlists should be read.
3. Select a playlist, a Loom music library, and a music quality profile. Imports
   are explicitly started by a user; there is no scheduled playlist sync.

Spotify's current redirect URI rules require HTTPS. HTTP is accepted only for
the literal loopback addresses `127.0.0.1` and `::1`; `localhost` is not an
allowed substitute. See the [Spotify redirect URI
requirements](https://developer.spotify.com/documentation/web-api/concepts/redirect_uri).

Loom requests playlist-read permissions only. Spotify development-mode
applications can retrieve playlist items only from playlists the authorized
user owns or collaborates on. Arbitrary public playlists are not guaranteed to
be accessible. Spotify may deny an inaccessible or unsupported playlist; Loom
shows that restriction rather than bypassing it. See Spotify's [playlist
items API](https://developer.spotify.com/documentation/web-api/reference/get-playlists-items)
and [development-mode migration
guide](https://developer.spotify.com/documentation/web-api/tutorials/february-2026-migration-guide).

## Credential storage and lifecycle

Loom never returns the Spotify client secret, access token, or refresh token in
API responses, and does not log token endpoint bodies or authorization codes.
The client secret and tokens are encrypted as one authenticated AES-256-GCM
payload in the database. The encryption key is purpose-derived from the
externally configured `auth.session_secret`; Loom refuses to save credentials
unless it contains at least 32 bytes. Configure a random secret via your
deployment's secret manager or environment configuration. A database-generated
session secret is deliberately not used as the encryption key.

Keep the same `auth.session_secret` across restarts. Before rotating it,
disconnect Spotify from Loom; if it was already rotated, the encrypted payload
cannot be decrypted, but it can still be deleted with Disconnect before
reconfiguring Spotify. Disconnect removes the local encrypted credentials; it
does not modify Spotify playlists. To revoke Loom's app access, also remove it
from the Spotify account's app access settings.

Spotify access tokens are refreshed only when needed. Refresh tokens expire six
months after they are issued, and refreshing an access token does not extend
that refresh-token lifetime. If a refresh response omits `refresh_token`, Loom
preserves the prior refresh token and its original expiry. An `invalid_grant`
response is treated as a reauthorization requirement; reconnect Spotify from
the import page. See Spotify's [refresh-token
documentation](https://developer.spotify.com/documentation/web-api/tutorials/refreshing-tokens).

## API

The `/api/v1/music/playlist-import` endpoints are administrator-only and are
available only while the music feature is enabled. The API status, playlist
listing, import results, and errors contain no Spotify credentials. The
configuration endpoint accepts client credentials but returns only connection
status. Import requests return `202 Accepted` with a job ID; poll that job for
phase, item progress, and paged results, or cancel it. Jobs run in memory,
allow one active import at a time, retain at most eight snapshots for up to an
hour, and have a 30-minute runtime limit. Imports are capped at 500 playlist items.
Cancellation or a time limit does not roll back albums already added; completed
item results remain available while the job snapshot is retained. Job snapshots
are in memory and are lost when Loom restarts; any library additions already
made remain in place.
