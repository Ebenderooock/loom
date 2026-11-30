import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ContentWarnings } from "./content-warnings";

afterEach(() => {
  vi.unstubAllGlobals();
});

it("loads only on request, labels votes without declaring safety, and hides spoilers when closed", async () => {
  let resolve!: (response: Response) => void;
  const fetchMock = vi.fn(
    () =>
      new Promise<Response>((done) => {
        resolve = done;
      }),
  );
  vi.stubGlobal("fetch", fetchMock);
  render(<ContentWarnings mediaType="movie" mediaId="local/id" />);
  const user = userEvent.setup();
  const toggle = screen.getByRole("button", { name: "Content warnings" });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(fetchMock).not.toHaveBeenCalled();
  expect(
    screen.getByRole("link", { name: "Powered by DoesTheDogDie.com" }),
  ).toHaveAttribute("href", "https://www.doesthedogdie.com/");

  await user.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByRole("status")).toHaveTextContent("Loading");
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/content-warnings/movie/local%2Fid",
    expect.objectContaining({ method: "GET", credentials: "include" }),
  );
  resolve(
    Response.json({
      item: { id: 5, name: "Matched movie" },
      topics: [
        {
          topic_id: 1,
          topic_name: "A sensitive topic?",
          yes_sum: 3,
          no_sum: 2,
          num_comments: 4,
        },
        {
          topic_id: 2,
          topic_name: "Another topic?",
          yes_sum: 0,
          no_sum: 0,
          num_comments: 0,
        },
      ],
    }),
  );
  expect(await screen.findByText("A sensitive topic?")).toBeVisible();
  expect(screen.getByText("Yes: 3 · No: 2 · Comments: 4")).toBeVisible();
  expect(screen.getByText(/No votes yet/)).toBeVisible();
  expect(screen.getByText(/not a guarantee of safety/)).toBeVisible();
  await user.click(toggle);
  expect(screen.queryByText("A sensitive topic?")).not.toBeInTheDocument();
});

it("shows an empty state without implying the title is safe", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue(
        Response.json({ item: { id: 1, name: "Show" }, topics: [] }),
      ),
  );
  render(<ContentWarnings mediaType="series" mediaId="show-1" />);
  await userEvent.click(
    screen.getByRole("button", { name: "Content warnings" }),
  );
  expect(
    await screen.findByText(/does not mean the title is free/),
  ).toBeVisible();
});

it("shows errors for HTTP and malformed responses and allows retry", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response("", { status: 503 }))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(
      Response.json({ item: { id: 1, name: "Show" }, topics: [] }),
    );
  vi.stubGlobal("fetch", fetchMock);
  render(<ContentWarnings mediaType="series" mediaId="show-1" />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Content warnings" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("not configured");
  expect(screen.getByRole("alert")).toHaveTextContent(
    "Settings → Integrations → Connect",
  );
  await user.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Unexpected content warnings response",
  );
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(
    await screen.findByText(/does not mean the title is free/),
  ).toBeVisible();
});

it("discards a pending response when the panel closes", async () => {
  let resolve!: (response: Response) => void;
  const fetchMock = vi
    .fn()
    .mockImplementationOnce(
      () =>
        new Promise<Response>((done) => {
          resolve = done;
        }),
    )
    .mockResolvedValueOnce(
      Response.json({ item: { id: 2, name: "New" }, topics: [] }),
    );
  vi.stubGlobal("fetch", fetchMock);
  render(<ContentWarnings mediaType="series" mediaId="s1" />);
  const user = userEvent.setup();
  const toggle = screen.getByRole("button", { name: "Content warnings" });
  await user.click(toggle);
  const signal = fetchMock.mock.calls[0]![1].signal as AbortSignal;
  await user.click(toggle);
  expect(signal.aborted).toBe(true);
  resolve(
    Response.json({
      item: { id: 1, name: "Old" },
      topics: [
        {
          topic_id: 1,
          topic_name: "Old result",
          yes_sum: 1,
          no_sum: 0,
          num_comments: 0,
        },
      ],
    }),
  );
  await user.click(toggle);
  expect(
    await screen.findByText(/does not mean the title is free/),
  ).toBeVisible();
  expect(screen.queryByText("Old result")).not.toBeInTheDocument();
});
