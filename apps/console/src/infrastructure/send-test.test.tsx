import { ShortcutsProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { api, type MessageDetail } from "../api/index.ts";
import { sendTest as sendTestMock, testMessage } from "../api/mock/test-sends.ts";
import { createQueryClient } from "../queries.ts";
import { SendTestButton, SendTestDialog } from "./send-test.tsx";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function Harness() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <SendTestButton onOpen={() => setOpen(true)} />
      <SendTestDialog open={open} onOpenChange={setOpen} />
    </>
  );
}

const wrap = () =>
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ShortcutsProvider defaultEnabled>
        <Harness />
      </ShortcutsProvider>
    </QueryClientProvider>,
  );

test("C opens Send test, it sends and shows the receiver's answer, Send another keeps the address", async () => {
  wrap();
  fireEvent.keyDown(document.body, { key: "c" });
  const to = await screen.findByRole("combobox", { name: "To" });
  await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(2));
  fireEvent.change(to, { target: { value: "nobody@example.net" } });
  fireEvent.submit(to.closest("form") as HTMLFormElement);
  expect(await screen.findByText("Queuing to nobody@example.net")).toBeTruthy();
  const result = await screen.findByRole(
    "dialog",
    { name: "Test to nobody@example.net" },
    { timeout: 4000 },
  );
  expect(result.textContent).toContain("Returned");
  expect(result.textContent).toMatch(/[0-9a-f]{8}-0000-7000-a000-[0-9a-f]{12}/);
  fireEvent.click(screen.getByRole("button", { name: "Send another" }));
  expect(((await screen.findByRole("combobox", { name: "To" })) as HTMLInputElement).value).toBe(
    "nobody@example.net",
  );
});

test("after the 202 it polls the message until the delivery node has tried it", async () => {
  const sendTest = vi.spyOn(api, "sendTest").mockResolvedValue({ message_id: "msg_POLL" });
  const made = sendTestMock(
    { to: "ops@example.org", from: "postmaster@example.com", ip_pool: "transactional" },
    new Date(),
  );
  const base = { ...(testMessage(made.message_id) as MessageDetail), id: "msg_POLL" };
  const getMessage = vi
    .spyOn(api, "getMessage")
    .mockResolvedValueOnce({ ...base, status: "deferred", sessions: [] })
    .mockResolvedValue({ ...base, status: "delivered" });
  wrap();
  fireEvent.keyDown(document.body, { key: "c" });
  const to = await screen.findByRole("combobox", { name: "To" });
  await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(2));
  fireEvent.change(to, { target: { value: "ops@example.org" } });
  fireEvent.submit(to.closest("form") as HTMLFormElement);
  expect(await screen.findByText("Sending to ops@example.org")).toBeTruthy();
  const result = await screen.findByRole(
    "dialog",
    { name: "Test to ops@example.org" },
    { timeout: 4000 },
  );
  expect(result.textContent).toContain("Delivered");
  expect(result.textContent).toContain("msg_POLL");
  expect(sendTest).toHaveBeenCalledTimes(1);
  expect(getMessage.mock.calls.length).toBeGreaterThanOrEqual(2);
  expect(getMessage).toHaveBeenCalledWith("msg_POLL", { window: "24h" });
});
