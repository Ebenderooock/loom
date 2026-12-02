import { useCallback, useEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  Check,
  ExternalLink,
  Loader2,
  Music2,
  Unplug,
  X,
} from "lucide-react";
import { Link } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { useSetPageHeader } from "@/hooks/use-page-header";
import { useLibraries } from "@/lib/libraries-api";
import { useAudioQualityProfiles } from "@/lib/music-api";
import {
  beginSpotifyAuthorization,
  cancelSpotifyPlaylistImport,
  completeSpotifyAuthorization,
  configureSpotify,
  disconnectSpotify,
  getSpotifyPlaylists,
  getSpotifyPlaylistImport,
  getSpotifyStatus,
  importSpotifyPlaylist,
  type PlaylistImportJob,
  type PlaylistImportResult,
  type SpotifyPlaylist,
  type SpotifyStatus,
} from "@/lib/playlist-import-api";

const defaultRedirectUri = (() => {
  const url = new URL("/music/import", window.location.origin);
  const host = url.hostname;
  if (
    url.protocol === "https:" ||
    (url.protocol === "http:" && (host === "127.0.0.1" || host === "::1"))
  ) {
    return url.toString();
  }
  return "";
})();

function statusLabel(status: PlaylistImportResult["status"]) {
  switch (status) {
    case "added":
      return "Added & monitored";
    case "already_added":
      return "Already in library";
    case "unmatched":
      return "Unmatched";
    case "ambiguous":
      return "Needs review";
    case "skipped":
      return "Unsupported";
    default:
      return "Import failed";
  }
}

function statusVariant(status: PlaylistImportResult["status"]) {
  if (status === "added") return "default";
  if (status === "already_added") return "secondary";
  if (status === "unmatched" || status === "ambiguous" || status === "error") {
    return "destructive";
  }
  return "outline";
}

const activePlaylistImportKey = "loom.music.playlist-import.job";

export function MusicPlaylistImportPage() {
  useSetPageHeader(
    "Import playlist",
    "Read a Spotify playlist into a Loom music library",
  );
  const callbackHandled = useRef(false);
  const [status, setStatus] = useState<SpotifyStatus>();
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [redirectUri, setRedirectUri] = useState(defaultRedirectUri);
  const [selectedPlaylist, setSelectedPlaylist] = useState("");
  const [libraryId, setLibraryId] = useState("");
  const [qualityProfileId, setQualityProfileId] = useState("");
  const [playlists, setPlaylists] = useState<SpotifyPlaylist[]>([]);
  const [results, setResults] = useState<PlaylistImportResult[]>([]);
  const [job, setJob] = useState<PlaylistImportJob>();
  const [jobId, setJobId] = useState<string>();
  const [jobPollError, setJobPollError] = useState("");
  const [working, setWorking] = useState(false);
  const [message, setMessage] = useState("");
  const [statusError, setStatusError] = useState("");
  const { data: libraries = [] } = useLibraries();
  const { data: qualityProfiles = [] } = useAudioQualityProfiles();
  const musicLibraries = libraries.filter(
    (library) => library.media_type === "music",
  );

  const refreshStatus = useCallback(async () => {
    try {
      const current = await getSpotifyStatus();
      setStatus(current);
      setStatusError("");
    } catch (error) {
      setStatusError(
        error instanceof Error
          ? error.message
          : "Could not read Spotify status.",
      );
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  useEffect(() => {
    try {
      const savedJobId = window.sessionStorage.getItem(activePlaylistImportKey);
      if (savedJobId) setJobId(savedJobId);
    } catch {
      // Import progress remains available in this tab even when storage is disabled.
    }
  }, []);

  useEffect(() => {
    if (!jobId) return;
    const controller = new AbortController();
    let disposed = false;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const current = await getSpotifyPlaylistImport(
          jobId,
          0,
          100,
          controller.signal,
        );
        if (disposed) return;
        setJob(current);
        setJobPollError("");
        if (
          current.status === "completed" ||
          current.status === "failed" ||
          current.status === "cancelled"
        ) {
          const allResults = [...current.results];
          let offset = current.nextOffset;
          while (offset < current.processed) {
            const page = await getSpotifyPlaylistImport(
              jobId,
              offset,
              100,
              controller.signal,
            );
            if (disposed) return;
            if (page.nextOffset <= offset) {
              throw new Error(
                "Could not retrieve all playlist import results.",
              );
            }
            allResults.push(...page.results);
            offset = page.nextOffset;
          }
          setResults(allResults);
          setWorking(false);
          setMessage(
            current.status === "completed"
              ? `Import finished. ${allResults.filter((result) => result.status === "added" || result.status === "already_added").length} track${allResults.filter((result) => result.status === "added" || result.status === "already_added").length === 1 ? "" : "s"} matched to library albums.`
              : current.error || "Playlist import stopped before completion.",
          );
          try {
            window.sessionStorage.removeItem(activePlaylistImportKey);
          } catch {
            // The final results are already loaded in memory.
          }
          setJobId(undefined);
          return;
        }
        timer = window.setTimeout(() => void poll(), 1000);
      } catch (error) {
        if (disposed || controller.signal.aborted) return;
        const detail =
          error instanceof Error
            ? error.message
            : "Could not read import progress.";
        setJobPollError(detail);
        if (detail.includes("not found or has expired")) {
          setJobPollError(
            "This playlist import is no longer available. Loom may have restarted while it was running; albums already added remain in your library, but remaining progress and results could not be recovered.",
          );
          try {
            window.sessionStorage.removeItem(activePlaylistImportKey);
          } catch {
            // Ignore disabled storage.
          }
          setJobId(undefined);
          setWorking(false);
          return;
        }
        timer = window.setTimeout(() => void poll(), 3000);
      }
    };
    void poll();
    return () => {
      disposed = true;
      controller.abort();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [jobId]);

  useEffect(() => {
    if (callbackHandled.current) return;
    const query = new URLSearchParams(window.location.search);
    const code = query.get("code") ?? "";
    const state = query.get("state") ?? "";
    const providerError = query.get("error") ?? "";
    if (!state || (!code && !providerError)) return;
    callbackHandled.current = true;
    window.history.replaceState({}, document.title, window.location.pathname);
    setWorking(true);
    void completeSpotifyAuthorization({ code, state, error: providerError })
      .then((current) => {
        setStatus(current);
        setMessage("Spotify is connected. Select a playlist to import.");
      })
      .catch((error: unknown) => {
        setMessage(
          error instanceof Error
            ? error.message
            : "Spotify authorization failed.",
        );
      })
      .finally(() => setWorking(false));
  }, []);

  const saveConfiguration = async () => {
    setWorking(true);
    setMessage("");
    try {
      const next = await configureSpotify({
        clientId,
        clientSecret,
        redirectUri,
      });
      setStatus(next);
      setClientSecret("");
      setMessage("Spotify app settings saved securely. Continue to authorize.");
    } catch (error) {
      setMessage(
        error instanceof Error
          ? error.message
          : "Could not save Spotify settings.",
      );
    } finally {
      setWorking(false);
    }
  };

  const cancelImport = async () => {
    if (!jobId) return;
    setWorking(true);
    try {
      const updated = await cancelSpotifyPlaylistImport(jobId);
      setJob(updated);
      setMessage(
        "Cancellation requested. Loom will keep completed results; any albums already added remain in the library.",
      );
    } catch (error) {
      setMessage(
        error instanceof Error ? error.message : "Could not cancel the import.",
      );
    } finally {
      setWorking(false);
    }
  };

  const connect = async () => {
    setWorking(true);
    setMessage("");
    try {
      const { authorizeUrl } = await beginSpotifyAuthorization();
      window.location.assign(authorizeUrl);
    } catch (error) {
      setMessage(
        error instanceof Error
          ? error.message
          : "Could not start Spotify authorization.",
      );
      setWorking(false);
    }
  };

  const loadPlaylists = async () => {
    setWorking(true);
    setMessage("");
    try {
      const available = await getSpotifyPlaylists();
      setPlaylists(available);
      setSelectedPlaylist(available[0]?.id ?? "");
      setMessage(
        available.length
          ? ""
          : "No playlists are available to this Spotify account.",
      );
    } catch (error) {
      setMessage(
        error instanceof Error
          ? error.message
          : "Could not load Spotify playlists.",
      );
    } finally {
      setWorking(false);
    }
  };

  const runImport = async () => {
    if (!selectedPlaylist || !libraryId || !qualityProfileId) return;
    setWorking(true);
    setMessage("");
    setResults([]);
    setJob(undefined);
    setJobPollError("");
    try {
      const started = await importSpotifyPlaylist({
        playlistId: selectedPlaylist,
        destination: { libraryId, qualityProfileId },
      });
      setJob(started);
      setJobId(started.id);
      try {
        window.sessionStorage.setItem(activePlaylistImportKey, started.id);
      } catch {
        // The job continues even when progress cannot be saved in this tab.
      }
      setMessage(
        "Playlist import started. Progress and results will appear here.",
      );
    } catch (error) {
      setMessage(
        error instanceof Error ? error.message : "Playlist import failed.",
      );
    } finally {
      setWorking(false);
    }
  };

  const disconnect = async () => {
    if (
      !window.confirm(
        "Disconnect Spotify? Loom will forget its saved app credentials and tokens. Existing library music is unchanged.",
      )
    )
      return;
    setWorking(true);
    setMessage("");
    try {
      await disconnectSpotify();
      setStatus((current) => ({
        configured: false,
        connected: false,
        needsReauthorization: false,
        encryptionAvailable: current?.encryptionAvailable ?? false,
      }));
      setPlaylists([]);
      setResults([]);
      setMessage(
        "Spotify was disconnected from Loom. Revoke Loom's access separately in your Spotify account settings if desired.",
      );
    } catch (error) {
      setMessage(
        error instanceof Error
          ? error.message
          : "Could not disconnect Spotify.",
      );
    } finally {
      setWorking(false);
    }
  };

  const connection = status;
  const importActive =
    !!jobId ||
    job?.status === "queued" ||
    job?.status === "running" ||
    job?.status === "cancelling";
  const visibleResults = importActive && job ? job.results : results;
  let redirectHint =
    "Register this exact redirect URI in your Spotify developer app. Spotify requires HTTPS except literal 127.0.0.1 or ::1 over HTTP.";
  try {
    if (redirectUri && new URL(redirectUri).protocol === "http:") {
      redirectHint =
        "HTTP is allowed only for literal 127.0.0.1 or ::1 addresses. localhost is not accepted by Spotify.";
    }
  } catch {
    redirectHint =
      "Enter an absolute HTTPS redirect URI, or HTTP on literal 127.0.0.1 or ::1.";
  }

  return (
    <main className="mx-auto max-w-5xl space-y-6 px-6 pb-10 pt-2">
      <div>
        <Link
          to="/music"
          className="mb-4 inline-flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="h-4 w-4" /> Back to Music
        </Link>
        <h1 className="text-2xl font-semibold">Import from Spotify</h1>
        <p className="mt-1 max-w-3xl text-sm text-muted-foreground">
          This is a one-time, read-only import. Loom only adds and monitors
          exact MusicBrainz album matches in the library you choose. It does not
          create a maintained playlist, change Spotify, remove library music, or
          start searches.
        </p>
      </div>

      <section className="rounded-lg border border-border bg-card p-5">
        <div className="flex items-start justify-between gap-4">
          <div>
            <h2 className="font-medium">Spotify connection</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              Credentials and tokens are encrypted before being saved; Loom
              never returns them.
            </p>
          </div>
          {connection?.connected && (
            <Badge variant="secondary" className="shrink-0">
              <Check className="mr-1 h-3.5 w-3.5" /> Connected
            </Badge>
          )}
        </div>

        {statusError && (
          <p role="alert" className="mt-4 text-sm text-destructive">
            {statusError}
          </p>
        )}
        {connection?.message && !connection.connected && (
          <p role="status" className="mt-4 text-sm text-muted-foreground">
            {connection.message}
          </p>
        )}
        {!connection?.encryptionAvailable && (
          <p
            role="alert"
            className="mt-4 rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm"
          >
            Spotify credentials cannot be stored safely until Loom is configured
            with
            <code className="mx-1">auth.session_secret</code> containing at
            least 32 random bytes. Provide it through your deployment secret
            configuration, then restart Loom. No credentials will be accepted or
            saved without it.
          </p>
        )}

        <div className="mt-5 grid gap-4 md:grid-cols-2">
          <label htmlFor="spotify-client-id" className="space-y-1.5 text-sm">
            <span>Spotify client ID</span>
            <Input
              id="spotify-client-id"
              value={clientId}
              onChange={(event) => setClientId(event.target.value)}
              autoComplete="off"
            />
          </label>
          <label
            htmlFor="spotify-client-secret"
            className="space-y-1.5 text-sm"
          >
            <span>Spotify client secret</span>
            <Input
              id="spotify-client-secret"
              type="password"
              value={clientSecret}
              onChange={(event) => setClientSecret(event.target.value)}
              autoComplete="new-password"
            />
          </label>
          <label
            htmlFor="spotify-redirect-uri"
            className="space-y-1.5 text-sm md:col-span-2"
          >
            <span>Redirect URI</span>
            <Input
              id="spotify-redirect-uri"
              value={redirectUri}
              onChange={(event) => setRedirectUri(event.target.value)}
              spellCheck={false}
            />
            <span className="block text-xs text-muted-foreground">
              {redirectHint}
            </span>
          </label>
        </div>
        <p className="mt-3 text-xs text-muted-foreground">
          Create a Spotify developer app and add the exact URI above to its
          redirect allowlist. Loom requests playlist read permissions only.
          Development-mode apps can access only playlists owned by or
          collaborated on by the authorized user; access to arbitrary public
          playlists is not guaranteed.
        </p>
        {connection?.needsReauthorization && (
          <p
            role="status"
            className="mt-3 text-sm text-amber-700 dark:text-amber-400"
          >
            Spotify needs authorization again. Refreshing does not extend the
            refresh token's six-month lifetime; an expired or revoked token
            requires reconnecting.
          </p>
        )}
        {connection?.refreshTokenExpiresAt && (
          <p className="mt-2 text-xs text-muted-foreground">
            Refresh token expires{" "}
            {new Date(connection.refreshTokenExpiresAt).toLocaleDateString()}.
          </p>
        )}
        <div className="mt-4 flex flex-wrap gap-2">
          <Button
            onClick={saveConfiguration}
            disabled={
              working ||
              importActive ||
              !connection?.encryptionAvailable ||
              !clientId ||
              !clientSecret ||
              !redirectUri
            }
          >
            Save app settings
          </Button>
          <Button
            variant="outline"
            onClick={connect}
            disabled={
              working ||
              importActive ||
              !connection?.configured ||
              !connection.encryptionAvailable
            }
          >
            {working ? (
              <Loader2 className="mr-2 h-4 w-4 animate-spin" />
            ) : (
              <ExternalLink className="mr-2 h-4 w-4" />
            )}
            {connection?.connected || connection?.needsReauthorization
              ? "Reconnect Spotify"
              : "Authorize Spotify"}
          </Button>
          {connection?.configured && (
            <Button
              variant="outline"
              onClick={disconnect}
              disabled={working || importActive}
            >
              <Unplug className="mr-2 h-4 w-4" /> Disconnect
            </Button>
          )}
        </div>
        {message && (
          <p role="status" className="mt-4 text-sm text-muted-foreground">
            {message}
          </p>
        )}
      </section>

      <section className="rounded-lg border border-border bg-card p-5">
        <h2 className="font-medium">Choose a playlist and destination</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Every playlist item is reported. Unsupported, unmatched, and ambiguous
          entries are kept visible and are never guessed into the library.
        </p>
        <div className="mt-4 flex flex-wrap gap-2">
          <Button
            variant="outline"
            onClick={loadPlaylists}
            disabled={working || importActive || !connection?.connected}
          >
            <Music2 className="mr-2 h-4 w-4" /> Load my playlists
          </Button>
          <select
            aria-label="Spotify playlist"
            value={selectedPlaylist}
            onChange={(event) => setSelectedPlaylist(event.target.value)}
            disabled={!playlists.length}
            className="h-9 min-w-56 rounded-md border border-input bg-background px-3 text-sm"
          >
            <option value="">Select a playlist</option>
            {playlists.map((playlist) => (
              <option key={playlist.id} value={playlist.id}>
                {playlist.name} ({playlist.trackCount})
              </option>
            ))}
          </select>
        </div>
        <div className="mt-4 grid gap-4 md:grid-cols-2">
          <label
            htmlFor="playlist-import-library"
            className="space-y-1.5 text-sm"
          >
            <span>Loom music library</span>
            <select
              id="playlist-import-library"
              aria-label="Loom music library"
              value={libraryId}
              onChange={(event) => setLibraryId(event.target.value)}
              className="h-9 w-full rounded-md border border-input bg-background px-3"
            >
              <option value="">Choose a music library</option>
              {musicLibraries.map((library) => (
                <option key={library.id} value={library.id}>
                  {library.name}
                </option>
              ))}
            </select>
          </label>
          <label
            htmlFor="playlist-import-quality"
            className="space-y-1.5 text-sm"
          >
            <span>Music quality profile</span>
            <select
              id="playlist-import-quality"
              aria-label="Music quality profile"
              value={qualityProfileId}
              onChange={(event) => setQualityProfileId(event.target.value)}
              className="h-9 w-full rounded-md border border-input bg-background px-3"
            >
              <option value="">Choose a quality profile</option>
              {qualityProfiles.map((profile) => (
                <option key={profile.id} value={profile.id}>
                  {profile.name}
                </option>
              ))}
            </select>
          </label>
        </div>
        <Button
          className="mt-4"
          onClick={runImport}
          disabled={
            working ||
            importActive ||
            !connection?.connected ||
            !selectedPlaylist ||
            !libraryId ||
            !qualityProfileId
          }
        >
          {working || importActive ? (
            <Loader2 className="mr-2 h-4 w-4 animate-spin" />
          ) : null}
          {importActive ? "Import in progress" : "Import selected playlist"}
        </Button>
        <p className="mt-2 text-xs text-muted-foreground">
          Imports are processed in the background. Playlists are limited to 500
          items per import so work and retained results stay bounded.
        </p>
      </section>

      {job && (
        <section
          className="rounded-lg border border-border bg-card p-5"
          aria-live="polite"
        >
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="font-medium">
                {job.status === "completed"
                  ? "Import complete"
                  : job.status === "failed"
                    ? "Import stopped"
                    : job.status === "cancelled"
                      ? "Import cancelled"
                      : "Playlist import"}
              </h2>
              <p className="mt-1 text-sm text-muted-foreground">
                {job.phase === "validating"
                  ? "Checking the library and quality profile…"
                  : job.phase === "reading_playlist"
                    ? "Reading the full playlist before making library changes…"
                    : job.phase === "processing"
                      ? "Matching tracks and adding exact album matches…"
                      : job.phase === "cancelling"
                        ? "Stopping after the current operation…"
                        : job.phase}
              </p>
            </div>
            {(job.status === "queued" ||
              job.status === "running" ||
              job.status === "cancelling") && (
              <Button
                variant="outline"
                onClick={cancelImport}
                disabled={working || job.status === "cancelling"}
              >
                {working ? (
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                ) : (
                  <X className="mr-2 h-4 w-4" />
                )}
                {job.status === "cancelling" ? "Cancelling…" : "Cancel import"}
              </Button>
            )}
          </div>
          {job.total > 0 && (
            <div className="mt-4">
              <progress
                aria-label="Playlist import progress"
                className="h-2 w-full accent-primary"
                max={job.total}
                value={job.processed}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                {job.processed} of {job.total} items processed
              </p>
            </div>
          )}
          {job.error && (
            <p role="alert" className="mt-3 text-sm text-destructive">
              {job.error}
            </p>
          )}
          {importActive && (
            <p className="mt-3 text-xs text-muted-foreground">
              Cancelling does not roll back albums already added. Progress is
              retained for one hour.
            </p>
          )}
        </section>
      )}

      {jobPollError && (
        <p
          role="alert"
          className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive"
        >
          {jobPollError}
        </p>
      )}

      {visibleResults.length > 0 && (
        <section className="overflow-hidden rounded-lg border border-border bg-card">
          <div className="border-b border-border p-5">
            <h2 className="font-medium">
              Import results ({job?.processed ?? results.length})
            </h2>
            {importActive && job && job.processed > job.results.length && (
              <p className="mt-1 text-xs text-muted-foreground">
                Showing the first {job.results.length} processed items.
              </p>
            )}
          </div>
          <div className="divide-y divide-border">
            {visibleResults.map((result, index) => (
              <div
                key={`${result.entry.isrc ?? result.entry.title ?? "item"}-${index}`}
                className="grid gap-2 p-4 md:grid-cols-[1fr_auto] md:items-center"
              >
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">
                    {result.entry.title ||
                      result.entry.reason ||
                      "Unavailable item"}
                  </p>
                  {result.entry.artists?.length ? (
                    <p className="truncate text-xs text-muted-foreground">
                      {result.entry.artists.join(", ")}
                      {result.entry.album ? ` · ${result.entry.album}` : ""}
                    </p>
                  ) : null}
                  {result.message && (
                    <p className="mt-1 text-xs text-muted-foreground">
                      {result.message}
                    </p>
                  )}
                </div>
                <Badge variant={statusVariant(result.status)}>
                  {statusLabel(result.status)}
                </Badge>
              </div>
            ))}
          </div>
        </section>
      )}
    </main>
  );
}
