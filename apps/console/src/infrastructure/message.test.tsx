import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { listMessages } from "../api/mock/messages.ts";
import { fixClock, NOW, wrap } from "../testing.tsx";
import { Message } from "./message.tsx";
import type { MessagesSearch } from "./messages-model.ts";

fixClock();

function renderMessage(
  id: string,
  search: MessagesSearch,
  tab: "timeline" | "headers" = "timeline",
) {
  const onNavigate = vi.fn();
  wrap(<Message id={id} tab={tab} search={search} onNavigate={onNavigate} />);
  return { onNavigate };
}

const search: MessagesSearch = { window: "24h", status: ["returned"] };
const list = () => listMessages(logAt(NOW), { window: "24h", status: ["returned"], limit: 3 });

test("shows the steps of a message, its session and its facts", async () => {
  const id = list().data[1]?.id ?? "";
  renderMessage(id, search);
  expect(await screen.findByText(`2 of ${list().total}`)).toBeTruthy();
  expect(screen.getByText("Accepted from API key", { exact: false })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 2, name: "Sessions" })).toBeTruthy();
  expect(screen.getByText(id, { selector: "dd span" })).toBeTruthy();
});

test("the id of a message copies itself", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  const id = list().data[1]?.id ?? "";
  renderMessage(id, search);
  await screen.findByText(/2 of/);
  fireEvent.click(screen.getByRole("button", { name: id }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(id));
  expect(await screen.findByText("Copied")).toBeTruthy();
});

test("the API request is the message with the list it was opened from", async () => {
  const id = list().data[1]?.id ?? "";
  renderMessage(id, search);
  await screen.findByText(/2 of/);
  fireEvent.keyDown(document.body, { key: "." });
  expect(
    await screen.findByText(`GET /v1/messages/${id}?window=24h&status=returned&sort=-created_at`),
  ).toBeTruthy();
});

test("J and K open the next and previous message of the same list", async () => {
  const data = list().data;
  const { onNavigate } = renderMessage(data[1]?.id ?? "", search);
  await screen.findByText(/2 of/);
  fireEvent.keyDown(document.body, { key: "j" });
  expect(onNavigate).toHaveBeenLastCalledWith(
    `/infrastructure/messages/${data[2]?.id}?window=24h&status=returned`,
  );
  fireEvent.keyDown(document.body, { key: "k" });
  expect(onNavigate).toHaveBeenLastCalledWith(
    `/infrastructure/messages/${data[0]?.id}?window=24h&status=returned`,
  );
});

test("the headers link opens the headers as sent", async () => {
  renderMessage(list().data[0]?.id ?? "", search, "headers");
  expect(await screen.findByText(/^From: /)).toBeTruthy();
});

test("a message outside the log says so and leads back to the list", async () => {
  renderMessage("msg_ZZZZZZ001", search);
  expect(await screen.findByText("This message is not in the last 14 days.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Back to the list" }).getAttribute("href")).toBe(
    "/infrastructure/messages?window=24h&status=returned",
  );
});

test("a deferred message says why and links its mailbox's queue", async () => {
  const deferred = listMessages(logAt(NOW), { window: "24h", status: ["deferred"], limit: 1 });
  renderMessage(deferred.data[0]?.id ?? "", { window: "24h", status: ["deferred"] });
  expect(
    await screen.findByText(/has deferred this message|waits for its first attempt/),
  ).toBeTruthy();
  expect(screen.getByRole("link", { name: / queue$/ }).getAttribute("href")).toMatch(
    /^\/infrastructure\/queues\/.+/,
  );
});

test("a delivered message from a tracking domain shows its opens and clicks after delivery", async () => {
  const log = logAt(NOW);
  const delivered = listMessages(log, { window: "24h", status: ["delivered"], limit: 200 }).data;
  const { messageDetail } = await import("../api/mock/message-detail.ts");
  const m = delivered
    .map((x) => messageDetail(log, x.id, {}))
    .find((x) => x.engagement?.events.some((e) => e.type === "clicked"));
  if (!m?.engagement) throw new Error("no clicked message in the mock");
  renderMessage(m.id, { window: "24h", status: ["delivered"] });
  expect(await screen.findByText("Opens and clicks")).toBeTruthy();
  expect(screen.queryByText(/object Object/)).toBeNull();
  expect(screen.getAllByText("Opened").length).toBeGreaterThan(0);
  expect(screen.getByText("Clicked link 1")).toBeTruthy();
  const click = screen.getByText("Clicked link 1").closest("li");
  const steps = Array.from(click?.parentElement?.children ?? []).map((li) => li.textContent ?? "");
  const at = steps.findIndex((t) => t.includes("Clicked link 1"));
  expect(steps.slice(0, at).some((t) => t.includes("Delivered"))).toBe(true);
});
