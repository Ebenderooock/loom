import { apiFetch } from "@/lib/fetch";

const endpoint = "/api/v1/music/playlist-import";

export interface SpotifyStatus {
  configured: boolean;
  connected: boolean;
  needsReauthorization: boolean;
  encryptionAvailable: boolean;
  refreshTokenExpiresAt?: string;
  message?: string;
}

export interface SpotifyPlaylist {
  id: string;
  name: string;
  owner?: string;
  trackCount: number;
}

export interface PlaylistImportEntry {
  title?: string;
  artists?: string[];
  album?: string;
  isrc?: string;
  reason?: string;
}

export interface PlaylistImportResult {
  entry: PlaylistImportEntry;
  status:
    "added" | "already_added" | "unmatched" | "ambiguous" | "skipped" | "error";
  albumId?: string;
  message?: string;
}

export interface PlaylistImportJob {
  id: string;
  status:
    "queued" | "running" | "cancelling" | "completed" | "failed" | "cancelled";
  phase: string;
  total: number;
  processed: number;
  error?: string;
  results: PlaylistImportResult[];
  nextOffset: number;
  createdAt: string;
  updatedAt: string;
  completedAt?: string;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await apiFetch(`${endpoint}${path}`, init);
  if (!response.ok) {
    let message = `Request failed (${response.status})`;
    try {
      const body = (await response.json()) as {
        error?: { message?: string };
      };
      if (body.error?.message) message = body.error.message;
    } catch {
      // Keep the generic status message if the error response is not JSON.
    }
    throw new Error(message);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

export function getSpotifyStatus(signal?: AbortSignal) {
  return request<SpotifyStatus>("/status", { signal });
}

export function configureSpotify(input: {
  clientId: string;
  clientSecret: string;
  redirectUri: string;
}) {
  return request<SpotifyStatus>("/spotify/config", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
}

export function beginSpotifyAuthorization() {
  return request<{ authorizeUrl: string }>("/spotify/authorize", {
    method: "POST",
  });
}

export function completeSpotifyAuthorization(input: {
  code?: string;
  state: string;
  error?: string;
}) {
  return request<SpotifyStatus>("/spotify/callback", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
}

export function getSpotifyPlaylists(signal?: AbortSignal) {
  return request<SpotifyPlaylist[]>("/spotify/playlists", { signal });
}

export function importSpotifyPlaylist(input: {
  playlistId: string;
  destination: {
    libraryId: string;
    qualityProfileId: string;
    metadataProfileId?: string;
  };
}): Promise<PlaylistImportJob> {
  return request<{ data: PlaylistImportJob }>("/import", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  }).then((response) => response.data);
}

export function getSpotifyPlaylistImport(
  id: string,
  offset = 0,
  limit = 100,
  signal?: AbortSignal,
) {
  const query = new URLSearchParams({
    offset: String(offset),
    limit: String(limit),
  });
  return request<{ data: PlaylistImportJob }>(
    `/imports/${encodeURIComponent(id)}?${query}`,
    { signal },
  ).then((response) => response.data);
}

export function cancelSpotifyPlaylistImport(id: string) {
  return request<{ data: PlaylistImportJob }>(
    `/imports/${encodeURIComponent(id)}`,
    {
      method: "DELETE",
    },
  ).then((response) => response.data);
}

export function disconnectSpotify() {
  return request<void>("/spotify", { method: "DELETE" });
}
