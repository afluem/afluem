import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { listRequestLogs } from "../api/mock/request-logs.ts";
import { fixClock, NOW, wrap } from "../testing.tsx";
import { Developers, RequestLogPage, RequestLogs } from "./developers.tsx";

fixClock();

test("the overview names the API, SMTP and MCP endpoints and the recent failures", async () => {
  wrap(<Developers />);
  expect(screen.getByRole("link", { name: "Overview" })).toBeTruthy();
  expect(screen.getByText(`${window.location.origin}/mcp`)).toBeTruthy();
  expect(screen.getByText("STARTTLS")).toBeTruthy();
  expect(screen.getByText(`${window.location.origin}/compat/resend`)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Migrate from Resend" }).getAttribute("href")).toBe(
    "/docs/guides/migrate-from-resend/",
  );
  expect(screen.getByText(`${window.location.origin}/compat/postmark`)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Migrate from Postmark" }).getAttribute("href")).toBe(
    "/docs/guides/migrate-from-postmark/",
  );
  expect(screen.getByText(`${window.location.origin}/compat/sendgrid`)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Migrate from SendGrid" }).getAttribute("href")).toBe(
    "/docs/guides/migrate-from-sendgrid/",
  );
  const failed = await screen.findByRole("list", { name: "Failed requests" });
  const rows = await within(failed).findAllByRole("link");
  expect(rows.length).toBeGreaterThan(0);
  expect(rows[0]?.getAttribute("href")).toMatch(
    /^\/infrastructure\/developers\/logs\/[0-9a-f]{8}-/,
  );
});

test("the log lists requests of every source, filtered by the URL", async () => {
  wrap(<RequestLogs search={{ window: "24h", source: ["mcp"] }} onSearchChange={() => {}} />);
  const list = await screen.findByRole("list", { name: "Requests" });
  const rows = await within(list).findAllByText(/^MCP [a-z_]+$/);
  expect(rows.length).toBeGreaterThan(0);
  expect(within(list).queryByText("POST /v1/emails")).toBeNull();
  expect(screen.getByText(/requests? match in the last 24h$/)).toBeTruthy();
});

test("a request shows the exchange, its actor and the message it queued", async () => {
  const r = listRequestLogs(logAt(NOW), {
    window: "1h",
    source: ["api_key"],
    status: ["2xx"],
    limit: 1,
  }).data[0];
  wrap(<RequestLogPage id={r?.id ?? ""} search={{ window: "1h" }} />);
  expect(await screen.findByText(/^Response, 202 in \d+ ms$/)).toBeTruthy();
  expect(screen.getByText(/Authorization: \[redacted\]/)).toBeTruthy();
  const message = r?.message_ids?.[0] ?? "";
  expect(screen.getByRole("link", { name: message }).getAttribute("href")).toBe(
    `/infrastructure/messages/${message}`,
  );
  expect(screen.getByRole("link", { name: "All of this actor" }).getAttribute("href")).toContain(
    "actor=00000001-0000-7000-8000-0000000000a1",
  );
});

test("an unknown request says it is not in the log", async () => {
  wrap(<RequestLogPage id="req_nope" search={{ window: "24h" }} />);
  expect(await screen.findByText("This request is not in the log.")).toBeTruthy();
});
