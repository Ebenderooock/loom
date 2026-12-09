import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  IndexerStatistics,
  StatisticsTable,
  type StatisticsRow,
} from "./statistics";

const get = vi.fn();
vi.mock("@/lib/api-client", () => ({ useApiClient: () => ({ get }) }));

function row(name: string, failures = 0): StatisticsRow {
  const unavailable = { value: null, numerator: 0, denominator: 0 };
  return {
    indexer_id: name,
    indexer_name: name,
    configured: true,
    enabled: true,
    search: {
      successful: 0,
      failed: 0,
      cancelled: 0,
      skipped: 0,
      raw_results: 0,
      usable_results: 0,
      empty: 0,
      response_ms: 0,
      response_samples: 0,
      yield: unavailable,
    },
    matching: { identity: unavailable, quality: unavailable, reasons: {} },
    acquisition: {
      attempts: 1,
      queued: 1,
      pending_submissions: 0,
      submission_errors: {},
      downloads: { completed: 1 },
      completion: { value: 1, numerator: 1, denominator: 1 },
      imports: {
        successful: 0,
        neutral_failures: failures,
        confirmed_indexer_failures: 0,
        partial: 0,
        pending: 0,
        review: 0,
      },
      import_responsibility: failures ? { application: failures } : {},
      import_reliability: unavailable,
    },
  };
}

describe("indexer statistics", () => {
  it("keeps a completed download separate from neutral import failure", async () => {
    render(<StatisticsTable items={[row("Example", 1)]} />);
    const tableRow = screen.getByRole("row", { name: /Example/ });
    expect(within(tableRow).getByText("100%")).toBeTruthy();
    expect(within(tableRow).getByText("0 imported · 1 neutral")).toBeTruthy();
    expect(within(tableRow).getAllByText("Not evaluated")).toHaveLength(3);
    await userEvent.click(screen.getByRole("button", { name: "Example" }));
    expect(screen.getByText("application")).toBeTruthy();
    expect(
      screen.getByText(/Neutral failures do not count against this indexer/),
    ).toBeTruthy();
  });

  it("sorts indexers and marks retained disabled/deleted identities", async () => {
    const deleted = { ...row("Alpha"), configured: false };
    const disabled = { ...row("Zulu"), enabled: false };
    render(<StatisticsTable items={[disabled, deleted]} />);
    expect(screen.getByText("Deleted")).toBeTruthy();
    expect(screen.getByText("Disabled")).toBeTruthy();
    const bodies = () => screen.getAllByRole("row").slice(1);
    expect(bodies()[0]?.textContent).toContain("Alpha");
    await userEvent.click(screen.getByRole("button", { name: /Indexer/ }));
    expect(bodies()[0]?.textContent).toContain("Zulu");
  });

  it("requests common period/media filters and exposes incomplete coverage", async () => {
    get.mockResolvedValue({
      from: "2026-11-01T00:00:00Z",
      to: "2026-12-01T00:00:00Z",
      tracking_since: "2026-12-01T00:00:00Z",
      complete: false,
      data: [],
    });
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const { unmount } = render(
      <QueryClientProvider client={client}>
        <IndexerStatistics />
      </QueryClientProvider>,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Collection is incomplete",
    );
    await userEvent.selectOptions(
      screen.getByLabelText("Reporting period"),
      "7",
    );
    await userEvent.selectOptions(screen.getByLabelText("Media"), "music");
    expect(get).toHaveBeenLastCalledWith(
      "/indexers/stats?days=7&media_type=music",
    );
    unmount();
    client.clear();
  });
});
