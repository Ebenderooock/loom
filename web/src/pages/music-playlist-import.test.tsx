import type { ReactNode } from "react";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MusicPlaylistImportPage } from "./music-playlist-import";

const api = vi.hoisted(() => ({
  beginSpotifyAuthorization: vi.fn(),
  cancelSpotifyPlaylistImport: vi.fn(),
  completeSpotifyAuthorization: vi.fn(),
  configureSpotify: vi.fn(),
  disconnectSpotify: vi.fn(),
  getSpotifyPlaylists: vi.fn(),
  getSpotifyPlaylistImport: vi.fn(),
  getSpotifyStatus: vi.fn(),
  importSpotifyPlaylist: vi.fn(),
}));

vi.mock("@/lib/playlist-import-api", () => api);
vi.mock("@/lib/libraries-api", () => ({
  useLibraries: () => ({ data: [] }),
}));
vi.mock("@/lib/music-api", () => ({
  useAudioQualityProfiles: () => ({ data: [] }),
}));
vi.mock("@/hooks/use-page-header", () => ({ useSetPageHeader: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => (
    <a href="/music">{children}</a>
  ),
}));

describe("MusicPlaylistImportPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.sessionStorage.setItem("loom.music.playlist-import.job", "old-job");
    api.getSpotifyStatus.mockResolvedValue({
      configured: false,
      connected: false,
      needsReauthorization: false,
      encryptionAvailable: true,
    });
    api.getSpotifyPlaylistImport.mockRejectedValue(
      new Error("Playlist import was not found or has expired."),
    );
  });

  it("warns about an interrupted import even when no job snapshot is available", async () => {
    render(<MusicPlaylistImportPage />);

    const warning = await screen.findByText(
      /This playlist import is no longer available/i,
    );
    expect(warning).toHaveTextContent(/may have restarted/i);
    expect(warning).toHaveTextContent(/already added remain in your library/i);
    expect(warning).toHaveTextContent(
      /progress and results could not be recovered/i,
    );
    expect(api.getSpotifyPlaylistImport).toHaveBeenCalledWith(
      "old-job",
      0,
      100,
      expect.any(AbortSignal),
    );
  });
});
