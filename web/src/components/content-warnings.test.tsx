import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ContentWarnings } from "./content-warnings";

afterEach(() => {
  vi.unstubAllGlobals();
});

it("shows voted topics as summaries and expands vote splits and comments on request", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(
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
    )
    .mockResolvedValueOnce(
      Response.json({
        comments: [
          {
            id: 1,
            vote: "Yes",
            trigger_description: "The dog is injured.",
            cue_description: "During the final scene.",
          },
        ],
      }),
    );
  vi.stubGlobal("fetch", fetchMock);
  render(<ContentWarnings mediaType="movie" mediaId="local/id" />);
  const user = userEvent.setup();
  const toggle = screen.getByRole("button", { name: "Content warnings" });
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(fetchMock).not.toHaveBeenCalled();

  await user.click(toggle);
  expect(
    screen.getByRole("dialog", { name: "Content warnings" }),
  ).toBeVisible();
  expect(
    screen.getByRole("link", { name: "Powered by DoesTheDogDie.com" }),
  ).toHaveAttribute("href", "https://www.doesthedogdie.com/");
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/content-warnings/movie/local%2Fid",
    expect.objectContaining({ method: "GET", credentials: "include" }),
  );
  const topic = await screen.findByRole("button", {
    name: /A sensitive topic\?\s*Yes/,
  });
  expect(topic).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /Another topic\?/ }),
  ).not.toBeInTheDocument();
  expect(screen.queryByText("Yes: 3")).not.toBeInTheDocument();
  expect(screen.getByText(/not a guarantee of safety/)).toBeVisible();

  await user.click(topic);
  expect(topic).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByText("Yes: 3")).toBeVisible();
  expect(screen.getByText("No: 2")).toBeVisible();
  expect(
    screen.getByRole("img", { name: "Vote split: 3 yes and 2 no" }),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: "View Comments" }));
  expect(await screen.findByText("The dog is injured.")).toBeVisible();
  expect(fetchMock).toHaveBeenLastCalledWith(
    "/api/v1/content-warnings/movie/local%2Fid/topics/1/comments",
    expect.objectContaining({ method: "GET", credentials: "include" }),
  );

  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(toggle).toHaveFocus();
  expect(screen.queryByText("A sensitive topic?")).not.toBeInTheDocument();
});

it("searches all voted topics in the dialog and restores them when cleared", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      Response.json({
        item: { id: 1, name: "Show" },
        topics: Array.from({ length: 10 }, (_, index) => ({
          topic_id: index,
          topic_name: `Question ${index + 1}?`,
          yes_sum: index === 9 ? 0 : 1,
          no_sum: index === 9 ? 1 : 0,
          num_comments: 0,
        })),
      }),
    ),
  );
  render(<ContentWarnings mediaType="series" mediaId="show-1" />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Content warnings" }));
  const topic = await screen.findByRole("button", { name: "Question 10? No" });
  const search = screen.getByRole("searchbox", { name: "Search topics" });
  await user.type(search, "question 10");
  expect(
    screen.queryByRole("button", { name: "Question 1? Yes" }),
  ).not.toBeInTheDocument();
  await user.click(topic);
  expect(topic).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByText("No: 1")).toBeVisible();

  await user.clear(search);
  expect(screen.queryByText("No: 1")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Question 1? Yes" })).toBeVisible();
  await user.type(search, "no matches");
  expect(screen.getByRole("status")).toHaveTextContent(
    "No voted topics match your search.",
  );
});

it("shows an empty state without implying the title is safe", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(
      Response.json({
        item: { id: 1, name: "Show" },
        topics: [
          {
            topic_id: 1,
            topic_name: "No votes",
            yes_sum: 0,
            no_sum: 0,
            num_comments: 0,
          },
        ],
      }),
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
  await user.keyboard("{Escape}");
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
