import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Messages } from "./messages.tsx";
import type { MessagesSearch } from "./messages-model.ts";

fixClock();

function renderMessages(search: MessagesSearch, scenario?: string) {
  const onSearchChange = vi.fn();
  wrap(<Messages search={search} onSearchChange={onSearchChange} />, scenario);
  return { onSearchChange };
}

const bodyRows = () =>
  within(screen.getByRole("list", { name: "Messages" }))
    .getAllByRole("link")
    .filter((a) => a.classList.contains("af-link-row"));

test("shows 25 messages and how many match", async () => {
  renderMessages({ window: "24h" });
  expect(await screen.findByText(/^25 of /)).toBeTruthy();
  expect(bodyRows()).toHaveLength(25);
});

test("each row opens its message with the list kept in the URL", async () => {
  renderMessages({ window: "24h", status: ["returned"] });
  await screen.findByText(/^25 of /);
  const link = bodyRows()[0];
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_[0-9A-Z]+\?window=24h&status=returned$/,
  );
});

test("J and K move through the rows and the line names a reply that was not a delivery", async () => {
  renderMessages({ window: "24h", status: ["returned"] });
  await screen.findByText(/^25 of /);
  fireEvent.keyDown(document.body, { key: "j" });
  expect(document.activeElement).toBe(bodyRows()[0]);
  fireEvent.keyDown(document.body, { key: "j" });
  expect(document.activeElement).toBe(bodyRows()[1]);
  fireEvent.keyDown(document.body, { key: "k" });
  expect(document.activeElement).toBe(bodyRows()[0]);
  expect(bodyRows()[0]?.textContent).toMatch(/5\d\d \d\.\d+\.\d+/);
  expect(screen.getByText(/ messages match in the last 24h$/)).toBeTruthy();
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
  expect(await screen.findByText(/^25 of 10,000\+$/)).toBeTruthy();
  expect(screen.queryByRole("group", { name: "Range" })).toBeNull();
  const link = bodyRows()[0];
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
  const link = bodyRows()[0];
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

test("Space opens the focused row beside the list, J and K carry it, Escape closes it", async () => {
  renderMessages({ window: "24h", status: ["returned"] });
  await screen.findByText(/^25 of /);
  const peek = () => screen.queryByRole("complementary", { name: "Message preview" });
  expect(peek()).toBeNull();
  fireEvent.keyDown(document.body, { key: "j" });
  const first = bodyRows()[0] as HTMLElement;
  fireEvent.keyDown(first, { key: " " });
  const open = await screen.findByRole("complementary", { name: "Message preview" });
  const id = first.getAttribute("href")?.split("/").at(-1)?.split("?")[0] ?? "";
  expect(within(open).getByRole("button", { name: id })).toBeTruthy();
  expect(within(open).getByRole("link", { name: "Open" }).getAttribute("href")).toBe(
    first.getAttribute("href"),
  );
  expect(first.getAttribute("aria-current")).toBe("true");
  fireEvent.keyDown(document.body, { key: "j" });
  const second = bodyRows()[1] as HTMLElement;
  await waitFor(() => expect(second.getAttribute("aria-current")).toBe("true"));
  expect(within(open).getByRole("link", { name: "Open" }).getAttribute("href")).toBe(
    second.getAttribute("href"),
  );
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() => expect(peek()).toBeNull());
});

test("a search marks where it matched in each row", async () => {
  renderMessages({ window: "24h", q: "example" });
  await screen.findByText(/ messages match in the last 24h$/);
  const marks = bodyRows()[0]?.querySelectorAll("mark") ?? [];
  expect([...marks].map((m) => m.textContent?.toLowerCase())).toContain("example");
});

test("the API request is the list with the filters of the URL", async () => {
  renderMessages({ window: "24h", status: ["deferred", "returned"], q: "acme" });
  fireEvent.keyDown(document.body, { key: "." });
  const sheet = await screen.findByRole("dialog", { name: "API request" });
  const path =
    "/v1/messages?window=24h&q=acme&status=deferred&status=returned&sort=-created_at&limit=25";
  expect(within(sheet).getByText(`GET ${path}`)).toBeTruthy();
  expect(sheet.textContent).toContain(`${window.location.origin}${path}`);
  expect(sheet.textContent).toContain("Authorization: Bearer $AFLUEM_API_KEY");
});
