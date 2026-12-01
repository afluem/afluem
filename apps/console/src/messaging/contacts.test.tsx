import { ShortcutsProvider, ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { resetContacts } from "../api/mock/contacts.ts";
import { listTopics } from "../api/mock/newsletters.ts";
import { createQueryClient } from "../queries.ts";
import { ContactPage } from "./contact.tsx";
import { ContactImportPage, ContactImportStart } from "./contact-import.tsx";
import { Contacts } from "./contacts.tsx";
import { parseContactsSearch } from "./contacts-model.ts";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetContacts();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wrap = (node: React.ReactNode) =>
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ShortcutsProvider defaultEnabled>
        <ToastProvider>{node}</ToastProvider>
      </ShortcutsProvider>
    </QueryClientProvider>,
  );

test("the URL holds the search, the topic, the status and the reason, and only valid ones", () => {
  expect(
    parseContactsSearch({
      q: " lena ",
      topic: "Tips",
      status: "suppressed",
      reason: ["complaint", "spam"],
      page: "3",
    }),
  ).toEqual({ q: "lena", topic: "Tips", status: "suppressed", reason: ["complaint"], page: 3 });
  expect(parseContactsSearch({ status: "bounced", reason: "complaint", page: "1" })).toEqual({});
});

test("the tabs count each status under the topic and keep it in their links", async () => {
  wrap(<Contacts search={{ topic: "Events" }} onSearchChange={() => {}} onNavigate={() => {}} />);
  const tabs = screen.getByRole("navigation", { name: "Contacts" });
  const suppressed = within(tabs).getByRole("link", { name: /Suppressed/ });
  await waitFor(() => expect(suppressed.textContent).toContain("57"));
  expect(suppressed.getAttribute("href")).toBe(
    "/messaging/contacts?topic=Events&status=suppressed",
  );
  expect(within(tabs).getByRole("link", { name: /All/ }).textContent).toContain("4,120");
  expect(screen.getByRole("button", { name: "Remove Topic filter" })).toBeTruthy();
  const table = screen.getByRole("table", { name: "Contacts" });
  expect(within(table).getAllByRole("row")).toHaveLength(26);
});

test("a topic picked from the filter, a search and Load more go to the URL", async () => {
  const onSearchChange = vi.fn();
  wrap(<Contacts search={{ q: "x" }} onSearchChange={onSearchChange} onNavigate={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: "Topic" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Tips" }));
  expect(onSearchChange).toHaveBeenLastCalledWith({ q: "x", topic: "Tips" });
  const search = screen.getByRole("searchbox", { name: "Search name or email" });
  fireEvent.change(search, { target: { value: "priya" } });
  fireEvent.keyDown(search, { key: "Enter" });
  expect(onSearchChange).toHaveBeenLastCalledWith({ q: "priya" });
  cleanup();
  const more = vi.fn();
  wrap(<Contacts search={{ status: "suppressed" }} onSearchChange={more} onNavigate={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: /Load 25 more/ }));
  expect(more).toHaveBeenLastCalledWith({ status: "suppressed", page: 2 });
  fireEvent.click(screen.getByRole("button", { name: "Reason" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Complaint" }));
  expect(more).toHaveBeenLastCalledWith({ status: "suppressed", reason: ["complaint"] });
});

test("saving topics changes the contact and the topic's subscribers", async () => {
  const before = listTopics().data.find((t) => t.name === "Events")?.subscribers ?? 0;
  wrap(<ContactPage id="con_000006" />);
  const events = await screen.findByRole("checkbox", { name: "Events" });
  const save = screen.getByRole("button", { name: "Save topics" });
  expect(save.getAttribute("disabled")).not.toBeNull();
  fireEvent.click(events);
  expect(save.getAttribute("disabled")).toBeNull();
  fireEvent.click(save);
  expect(await screen.findByText("Saved the topics of Kim Park")).toBeTruthy();
  expect(listTopics().data.find((t) => t.name === "Events")?.subscribers).toBe(before + 1);
});

test("a topic the contact left cannot be checked again, and a suppressed contact says why", async () => {
  wrap(<ContactPage id="con_000002" />);
  const tips = await screen.findByRole("checkbox", { name: /Tips/ });
  expect((tips as HTMLInputElement).disabled).toBe(true);
  expect(screen.getByText("Unsubscribed 2026-10-27. Only they can subscribe again.")).toBeTruthy();
  cleanup();
  wrap(<ContactPage id="con_000003" />);
  const alert = await screen.findByText(/bounced/);
  expect(alert.closest(".af-alert")?.textContent).toContain("Q3 changelog, dsn:5.1.1.");
  expect(screen.getByRole("link", { name: "Open in Infrastructure" }).getAttribute("href")).toBe(
    "/infrastructure/suppressions/joao@example.org",
  );
});

const CSV = [
  "email,first_name,plan",
  "new.one@example.com,New,trial",
  "lena@example.org,Lena,pro",
  "dup@example.com,Dup,trial",
  "maria@exmaple,Maria,trial",
  "dup@example.com,Dup,pro",
].join("\n");

test("the agent proposes the mapping, a person changes it and confirms, and the result counts", async () => {
  const onNavigate = vi.fn();
  wrap(<ContactImportStart onNavigate={onNavigate} />);
  const input = screen.getByLabelText("Drop a CSV file here");
  fireEvent.change(input, {
    target: { files: [new File([CSV], "people.csv", { type: "text/csv" })] },
  });
  await waitFor(
    () => expect(onNavigate).toHaveBeenCalledWith("/messaging/contacts/import/imp_01"),
    {
      timeout: 3000,
    },
  );
  cleanup();
  wrap(<ContactImportPage id="imp_01" />);
  expect(await screen.findByText("2 new contacts")).toBeTruthy();
  expect(screen.getByText("1 address is already a contact")).toBeTruthy();
  expect(screen.getByText("1 duplicate row")).toBeTruthy();
  expect(screen.getByText("1 invalid address")).toBeTruthy();
  const plan = screen.getByRole("combobox", { name: "Field for plan" }) as HTMLSelectElement;
  expect(plan.value).toBe("custom");
  fireEvent.change(plan, { target: { value: "ignore" } });
  fireEvent.click(await screen.findByRole("checkbox", { name: "Tips" }));
  fireEvent.click(screen.getByRole("button", { name: "Import 3 contacts" }));
  expect(await screen.findByText(/^Imported by Ana Souza/)).toBeTruthy();
  const skipped = screen.getByRole("table", { name: "Skipped rows" });
  expect(within(skipped).getAllByRole("row")).toHaveLength(3);
  expect(within(skipped).getByText("maria@exmaple")).toBeTruthy();
  expect(within(skipped).getByText("Duplicate address")).toBeTruthy();
  expect(screen.getByRole("complementary", { name: "Import" }).textContent).toContain("Leave out");
});

test("a column picked twice for Email blocks the import", async () => {
  const onNavigate = vi.fn();
  wrap(<ContactImportStart onNavigate={onNavigate} />);
  fireEvent.change(screen.getByLabelText("Drop a CSV file here"), {
    target: { files: [new File([CSV], "people.csv", { type: "text/csv" })] },
  });
  await waitFor(() => expect(onNavigate).toHaveBeenCalled(), { timeout: 3000 });
  const id = String(onNavigate.mock.calls[0]?.[0]).split("/").pop() ?? "";
  cleanup();
  wrap(<ContactImportPage id={id} />);
  const plan = await screen.findByRole("combobox", { name: "Field for plan" });
  fireEvent.change(plan, { target: { value: "email" } });
  expect(screen.getByText("Exactly one column maps to Email.")).toBeTruthy();
  expect(
    screen.getByRole("button", { name: "Import contacts" }).getAttribute("disabled"),
  ).not.toBeNull();
});
