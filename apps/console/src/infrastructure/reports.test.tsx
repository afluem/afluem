import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { listReports, resetSavedReports } from "../api/mock/reports.ts";
import { fixClock, wrap } from "../testing.tsx";
import { ReportPage } from "./report.tsx";
import { Reports } from "./reports.tsx";

fixClock(resetSavedReports);

test("lists the built-in reports first, each linked to its page", async () => {
  wrap(<Reports />);
  const builtin = await screen.findByRole("list", { name: "Built in" });
  const first = (await within(builtin).findByText("Deliveries by mailbox")).closest("a");
  expect(first?.getAttribute("href")).toBe(
    "/infrastructure/reports/00000000-0000-7000-8000-000000000001",
  );
  const shared = screen.getByRole("list", { name: "Shared with the instance" });
  const own = within(shared).getByText("Gmail week").closest("a");
  expect(own?.textContent).toContain("Ana Souza, changed ");
  expect(screen.getByText("The reports you save for yourself appear here.")).toBeTruthy();
});

test("a built-in report runs its definition, compares each row and saves only as a copy", async () => {
  wrap(
    <ReportPage
      id="00000000-0000-7000-8000-000000000001"
      onSaved={() => {}}
      onRemoved={() => {}}
    />,
  );
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Gmail");
  expect(within(table).getAllByText(/^(up|down|no change)/i).length).toBeGreaterThan(0);
  expect(screen.queryByRole("button", { name: "More actions" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Save$/ })).toBeNull();
  expect(screen.getByRole("button", { name: "Save as copy" })).toBeTruthy();
});

test("a new report changes with its menus and saves its range", async () => {
  const onSaved = vi.fn();
  wrap(<ReportPage id="new" onSaved={onSaved} onRemoved={() => {}} />);
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Gmail");

  fireEvent.click(await screen.findByRole("button", { name: /^Dataset/ }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: /^Replies/ }));
  await within(table).findByText("Attempts");
  fireEvent.click(screen.getByRole("button", { name: /^Split by/ }));
  fireEvent.click(await screen.findByRole("option", { name: /^Code/ }));
  await within(table).findAllByText("421");

  fireEvent.click(screen.getByRole("button", { name: "Range: Last 7 days" }));
  fireEvent.click(await screen.findByRole("button", { name: /November 25, 2026/ }));
  fireEvent.click(screen.getByRole("button", { name: /November 28, 2026/ }));

  fireEvent.click(screen.getByRole("button", { name: "Save report" }));
  fireEvent.change(await screen.findByRole("textbox", { name: "Name" }), {
    target: { value: "Replies by mailbox" },
  });
  fireEvent.click(screen.getAllByRole("button", { name: "Save report" }).at(-1) as HTMLElement);
  await waitFor(() => expect(onSaved).toHaveBeenCalled());
  const saved = listReports().data.find((r) => r.name === "Replies by mailbox");
  expect(saved?.definition).toMatchObject({
    dataset: "replies",
    metrics: ["attempts"],
    dimensions: ["mailbox", "code"],
    start: "2026-11-25T00:00:00Z",
    end: "2026-11-29T00:00:00Z",
  });
  expect(saved?.definition.window).toBeUndefined();
  expect(onSaved).toHaveBeenCalledWith(saved?.id);
});

test("an own report saves a changed definition and deletes from its menu", async () => {
  const onRemoved = vi.fn();
  wrap(
    <ReportPage
      id="00000001-0000-7000-b000-000000000000"
      onSaved={() => {}}
      onRemoved={onRemoved}
    />,
  );
  const save = await screen.findByRole("button", { name: /^Save$/ });
  await screen.findByRole("table", { name: "Report rows" });
  expect((save as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(await screen.findByRole("button", { name: "Remove Mailbox filter" }));
  await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(save);
  await waitFor(() =>
    expect(
      listReports().data.find((r) => r.id === "00000001-0000-7000-b000-000000000000")?.definition
        .filters,
    ).toBeUndefined(),
  );

  fireEvent.click(screen.getByRole("button", { name: "More actions" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
  fireEvent.click(await screen.findByRole("button", { name: "Delete report" }));
  await waitFor(() => expect(onRemoved).toHaveBeenCalled());
  expect(listReports().data.some((r) => r.id === "00000001-0000-7000-b000-000000000000")).toBe(
    false,
  );
});

test("an unknown report says so", async () => {
  wrap(
    <ReportPage
      id="00000001-0000-7000-b000-0000000000ff"
      onSaved={() => {}}
      onRemoved={() => {}}
    />,
  );
  expect(await screen.findByText("This report is not on this instance.")).toBeTruthy();
});

test("a filter picked from the values in range narrows the rows, and the chart follows the metric picked", async () => {
  wrap(<ReportPage id="new" onSaved={() => {}} onRemoved={() => {}} />);
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Yahoo");
  expect(screen.getByRole("list", { name: "Sent by mailbox" })).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "Filter" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Mailbox" }));
  const picker = await screen.findByRole("listbox", { name: "Mailbox" });
  fireEvent.click(await within(picker).findByRole("option", { name: /^Gmail/ }));
  fireEvent.click(within(picker).getByRole("option", { name: /^Outlook/ }));
  await waitFor(() => expect(within(table).queryByText("Yahoo")).toBeNull());
  expect(within(table).getByText("Gmail")).toBeTruthy();
  expect(document.body.textContent).toContain("Gmail, Outlook");

  fireEvent.click(screen.getByRole("button", { name: /^Delivered rate/ }));
  expect(await screen.findByRole("list", { name: "Delivered rate by mailbox" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /^Time/ }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: "By day" }));
  expect(await screen.findByRole("figure", { name: "Delivered rate per day" })).toBeTruthy();
});
