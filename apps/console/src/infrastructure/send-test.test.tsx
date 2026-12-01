import { ShortcutsProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test } from "vitest";
import { createQueryClient } from "../queries.ts";
import { SendTestButton, SendTestDialog } from "./send-test.tsx";

afterEach(cleanup);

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
  expect(await screen.findByText("Sending to nobody@example.net")).toBeTruthy();
  const result = await screen.findByRole(
    "dialog",
    { name: "Test to nobody@example.net" },
    { timeout: 4000 },
  );
  expect(result.textContent).toContain("Returned");
  expect(result.textContent).toContain("msg_TEST");
  fireEvent.click(screen.getByRole("button", { name: "Send another" }));
  expect(((await screen.findByRole("combobox", { name: "To" })) as HTMLInputElement).value).toBe(
    "nobody@example.net",
  );
});
