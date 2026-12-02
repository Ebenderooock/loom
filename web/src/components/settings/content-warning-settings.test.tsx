import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ContentWarningSettings } from "./content-warning-settings";

let role = "admin";
vi.mock("@/hooks/use-auth", () => ({
  useAuth: () => ({ user: { role } }),
}));

const endpoint = "/api/v1/content-warning-settings";

function show() {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <ContentWarningSettings />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  role = "admin";
  vi.unstubAllGlobals();
});

it("loads empty settings and saves a new key without displaying the saved value", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ key_set: false, key_from_env: false }),
    )
    .mockResolvedValueOnce(
      Response.json({ key_set: true, key_from_env: false }),
    );
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  show();
  expect(await screen.findByText(/Not configured/)).toBeVisible();
  expect(fetchMock).toHaveBeenNthCalledWith(
    1,
    endpoint,
    expect.objectContaining({ method: "GET", credentials: "include" }),
  );
  expect(screen.getByRole("link", { name: /profile/i })).toHaveAttribute(
    "href",
    "https://www.doesthedogdie.com/profile",
  );
  expect(screen.getByRole("link", { name: /API terms/i })).toHaveAttribute(
    "href",
    "https://www.doesthedogdie.com/api/terms",
  );
  const input = screen.getByLabelText("New or replacement API key");
  expect(input).toHaveAttribute("type", "password");
  expect(screen.getByRole("button", { name: "Save API key" })).toBeDisabled();
  await user.type(input, "new-secret");
  await user.click(screen.getByRole("button", { name: "Save API key" }));
  expect(fetchMock).toHaveBeenNthCalledWith(
    2,
    endpoint,
    expect.objectContaining({
      method: "PUT",
      credentials: "include",
      body: JSON.stringify({ api_key: "new-secret", clear_api_key: false }),
    }),
  );
  expect(await screen.findByText(/Configured with a saved key/)).toBeVisible();
  expect(input).toHaveValue("");
  expect(screen.getByRole("status")).toHaveTextContent("API key saved");
});

it("clears a saved key after confirmation and shows environment fallback", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ key_set: true, key_from_env: false }),
    )
    .mockResolvedValueOnce(
      Response.json({ key_set: false, key_from_env: true }),
    );
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  show();
  await user.click(
    await screen.findByRole("button", { name: "Clear saved key" }),
  );
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveTextContent("server environment key if available");
  await user.click(
    within(dialog).getByRole("button", { name: "Clear saved key" }),
  );
  expect(fetchMock).toHaveBeenLastCalledWith(
    endpoint,
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ api_key: "", clear_api_key: true }),
    }),
  );
  expect(
    await screen.findByText(/Configured using the server environment/),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Clear saved key" }),
  ).not.toBeInTheDocument();
});

it("replaces an environment key and exposes loading and clearing states", async () => {
  let resolveSave!: (response: Response) => void;
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ key_set: false, key_from_env: true }),
    )
    .mockImplementationOnce(
      () => new Promise<Response>((resolve) => (resolveSave = resolve)),
    )
    .mockResolvedValueOnce(
      Response.json({ key_set: false, key_from_env: false }),
    );
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  show();
  expect(
    await screen.findByText(/Configured using the server environment/),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Clear saved key" }),
  ).not.toBeInTheDocument();
  await user.type(
    screen.getByLabelText("New or replacement API key"),
    "replacement",
  );
  await user.click(screen.getByRole("button", { name: "Save API key" }));
  expect(screen.getByRole("button", { name: "Updating…" })).toBeDisabled();
  resolveSave(Response.json({ key_set: true, key_from_env: false }));
  await user.click(
    await screen.findByRole("button", { name: "Clear saved key" }),
  );
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", {
      name: "Clear saved key",
    }),
  );
  expect(await screen.findByText(/Not configured/)).toBeVisible();
});

it("supports load retry and reports update failures while retaining the input", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(new Response("", { status: 500 }))
    .mockResolvedValueOnce(
      Response.json({ key_set: false, key_from_env: false }),
    )
    .mockResolvedValueOnce(new Response("", { status: 500 }));
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  show();
  expect(await screen.findByRole("alert")).toHaveTextContent("Could not load");
  await user.click(screen.getByRole("button", { name: "Retry" }));
  const input = await screen.findByLabelText("New or replacement API key");
  await user.type(input, "replacement");
  await user.click(screen.getByRole("button", { name: "Save API key" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Could not update",
  );
  expect(input).toHaveValue("replacement");
  expect(screen.getByText(/Not configured/)).toBeVisible();
});

it("does not fetch or expose settings to non-administrators", () => {
  role = "user";
  const fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  show();
  expect(
    screen.queryByText("DoesTheDogDie content warnings"),
  ).not.toBeInTheDocument();
  expect(fetchMock).not.toHaveBeenCalled();
});

it("explains invalid keys before submitting", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValue(Response.json({ key_set: false, key_from_env: false }));
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  show();
  const input = await screen.findByLabelText("New or replacement API key");
  await user.type(input, "bad key");
  expect(input).toHaveAttribute("aria-invalid", "true");
  expect(screen.getByText(/printable characters without spaces/)).toBeVisible();
  expect(screen.getByRole("button", { name: "Save API key" })).toBeDisabled();
  expect(fetchMock).toHaveBeenCalledTimes(1);
});
