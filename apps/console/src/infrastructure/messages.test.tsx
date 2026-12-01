import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { Messages } from "./messages.tsx";
import type { MessagesSearch } from "./messages-model.ts";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});

function renderMessages(search: MessagesSearch, scenario?: string) {
  window.history.replaceState(null, "", scenario ? `/?scenario=${scenario}` : "/");
  const onSearchChange = vi.fn();
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Messages search={search} onSearchChange={onSearchChange} />
    </QueryClientProvider>,
  );
  return { onSearchChange };
}

const bodyRows = () =>
  within(screen.getByRole("table", { name: "Messages" }))
    .getAllByRole("row")
    .slice(1);

test("shows 25 messages and how many match", async () => {
  renderMessages({ window: "24h" });
  expect(await screen.findByText(/^25 of /)).toBeTruthy();
  expect(bodyRows()).toHaveLength(25);
});

test("each row opens its message with the list kept in the URL", async () => {
  renderMessages({ window: "24h", status: ["returned"] });
  await screen.findByText(/^25 of /);
  const link = bodyRows()[0]?.querySelector("a.af-rowlink");
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_[0-9A-Z]+\?window=24h&status=returned$/,
  );
});

test("fetches every page the URL asks for", async () => {
  renderMessages({ window: "24h", page: 3 });
  expect(await screen.findByText(/^75 of /, {}, { timeout: 3000 })).toBeTruthy();
  expect(bodyRows()).toHaveLength(75);
});

test("Load more asks for the next page in the URL", async () => {
  const { onSearchChange } = renderMessages({ window: "24h", status: ["returned"] });
  fireEvent.click(await screen.findByRole("button", { name: "Load 25 more" }));
  expect(onSearchChange).toHaveBeenCalledWith({ window: "24h", status: ["returned"], page: 2 });
});

test("an applied filter shows its values and removes itself", async () => {
  const { onSearchChange } = renderMessages({
    window: "24h",
    status: ["deferred", "returned"],
    page: 2,
  });
  const remove = screen.getByRole("button", { name: "Remove Status filter" });
  expect(remove.parentElement?.textContent).toBe("Status is Deferred or Returned");
  fireEvent.click(remove);
  expect(onSearchChange).toHaveBeenCalledWith({ window: "24h" });
});

test("a newsletter's messages are its whole send, behind a chip that gives the range back", async () => {
  const { onSearchChange } = renderMessages({ window: "1h", newsletter: "nl_04" });
  const remove = screen.getByRole("button", { name: "Remove Newsletter filter" });
  await waitFor(() =>
    expect(remove.parentElement?.textContent).toBe("Newsletter is October product update"),
  );
  expect(await screen.findByText(/^25 of 12,/)).toBeTruthy();
  expect(screen.queryByRole("group", { name: "Range" })).toBeNull();
  const link = bodyRows()[0]?.querySelector("a.af-rowlink");
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_NL04X[0-9A-Z]+\?window=1h&newsletter=nl_04$/,
  );
  fireEvent.click(remove);
  expect(onSearchChange).toHaveBeenCalledWith({ window: "1h" });
});

test("a journey's messages are all its emails, behind a Journey chip", async () => {
  const { onSearchChange } = renderMessages({ window: "1h", journey: "jrn_01" });
  const remove = screen.getByRole("button", { name: "Remove Journey filter" });
  await waitFor(() =>
    expect(remove.parentElement?.textContent).toBe("Journey is Trial onboarding"),
  );
  expect(await screen.findByText(/^25 of 1,/)).toBeTruthy();
  expect(screen.queryByRole("group", { name: "Range" })).toBeNull();
  const link = bodyRows()[0]?.querySelector("a.af-rowlink");
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_JN01S\d+X[0-9A-Z]+\?window=1h&journey=jrn_01$/,
  );
  fireEvent.click(remove);
  expect(onSearchChange).toHaveBeenCalledWith({ window: "1h" });
});

test("a search that matches nothing offers to clear the filters", async () => {
  const { onSearchChange } = renderMessages({ window: "24h", q: "zzzz", source: ["key_01"] });
  expect(await screen.findByText('No message matches "zzzz".')).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(onSearchChange).toHaveBeenCalledWith({ window: "24h" });
});

test("names what did not load", async () => {
  renderMessages({ window: "24h" }, "error");
  expect(await screen.findByText("Messages did not load.")).toBeTruthy();
  expect(screen.getByText(/The API answered 503/)).toBeTruthy();
});

test("a window without mail says so", async () => {
  renderMessages({ window: "1h" }, "empty");
  expect(await screen.findByText("No mail in this window.")).toBeTruthy();
});
