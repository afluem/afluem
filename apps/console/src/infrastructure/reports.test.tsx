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
  const first = (await within(builtin).findByText("Deliveries by provider")).closest("a");
  expect(first?.getAttribute("href")).toBe(
    "/infrastructure/reports/builtin-deliveries-by-provider",
  );
  const shared = screen.getByRole("list", { name: "Shared with the instance" });
  const own = within(shared).getByText("Gmail week").closest("a");
  expect(own?.textContent).toContain("Ana Souza, changed ");
  expect(screen.getByText("The reports you save for yourself appear here.")).toBeTruthy();
});

test("a built-in report runs its definition and saves only as a copy", async () => {
  wrap(<ReportPage id="builtin-deliveries-by-provider" onSaved={() => {}} onRemoved={() => {}} />);
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Gmail");
  expect(within(table).getByText("Sent, before")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Save$/ })).toBeNull();
  expect(screen.getByRole("button", { name: "Save as copy" })).toBeTruthy();
});

test("a new report changes with its definition and saves", async () => {
  const onSaved = vi.fn();
  wrap(<ReportPage id="new" onSaved={onSaved} onRemoved={() => {}} />);
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Gmail");

  const dataset = await screen.findByRole("combobox", { name: "Dataset" });
  await waitFor(() => expect(within(dataset).getAllByRole("option")).toHaveLength(5));
  fireEvent.change(dataset, { target: { value: "replies" } });
  await within(table).findByText("Attempts");
  fireEvent.change(screen.getByRole("combobox", { name: "Second dimension" }), {
    target: { value: "code" },
  });
  await within(table).findAllByText("421");

  fireEvent.click(screen.getByRole("button", { name: "Save report" }));
  fireEvent.change(await screen.findByRole("textbox", { name: "Name" }), {
    target: { value: "Replies by provider" },
  });
  fireEvent.click(screen.getAllByRole("button", { name: "Save report" }).at(-1) as HTMLElement);
  await waitFor(() => expect(onSaved).toHaveBeenCalled());
  const saved = listReports().data.find((r) => r.name === "Replies by provider");
  expect(saved?.definition).toMatchObject({
    dataset: "replies",
    metrics: ["attempts"],
    dimensions: ["provider", "code"],
  });
  expect(onSaved).toHaveBeenCalledWith(saved?.id);
});

test("an own report saves a changed definition and deletes", async () => {
  const onRemoved = vi.fn();
  wrap(<ReportPage id="rep_gmail_week" onSaved={() => {}} onRemoved={onRemoved} />);
  const save = await screen.findByRole("button", { name: /^Save$/ });
  await screen.findByRole("table", { name: "Report rows" });
  expect((save as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(await screen.findByRole("button", { name: /^Remove provider/ }));
  await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(save);
  await waitFor(() =>
    expect(
      listReports().data.find((r) => r.id === "rep_gmail_week")?.definition.filters,
    ).toBeUndefined(),
  );

  fireEvent.click(screen.getByRole("button", { name: "Delete" }));
  fireEvent.click(await screen.findByRole("button", { name: "Delete report" }));
  await waitFor(() => expect(onRemoved).toHaveBeenCalled());
  expect(listReports().data.some((r) => r.id === "rep_gmail_week")).toBe(false);
});

test("an unknown report says so", async () => {
  wrap(<ReportPage id="rep_nope" onSaved={() => {}} onRemoved={() => {}} />);
  expect(await screen.findByText("This report is not on this instance.")).toBeTruthy();
});

test("a filter added narrows the rows, and the chart follows the metric picked", async () => {
  wrap(<ReportPage id="new" onSaved={() => {}} onRemoved={() => {}} />);
  const table = screen.getByRole("table", { name: "Report rows" });
  await within(table).findByText("Yahoo");
  expect(screen.getByRole("figure", { name: "Sent by provider" })).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
  fireEvent.change(await screen.findByRole("textbox", { name: "Values" }), {
    target: { value: "gmail, outlook" },
  });
  fireEvent.click(screen.getAllByRole("button", { name: "Add filter" }).at(-1) as HTMLElement);
  await waitFor(() => expect(within(table).queryByText("Yahoo")).toBeNull());
  expect(within(table).getByText("Gmail")).toBeTruthy();
  expect(document.body.textContent).toContain("gmail or outlook");

  fireEvent.click(screen.getByRole("button", { name: /^Delivered rate/ }));
  expect(await screen.findByRole("figure", { name: "Delivered rate by provider" })).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: "Granularity" }), {
    target: { value: "day" },
  });
  expect(await screen.findByRole("figure", { name: "Delivered rate per day" })).toBeTruthy();
});
