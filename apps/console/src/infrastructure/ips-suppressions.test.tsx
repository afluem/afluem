import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { IpPage } from "./ip.tsx";
import { Ips } from "./ips.tsx";
import { SuppressionPage } from "./suppression.tsx";
import { Suppressions } from "./suppressions.tsx";

fixClock();

test("IPs and pools groups addresses by pool and names the one without PTR", async () => {
  wrap(<Ips />);
  const pool = await screen.findByRole("list", { name: "IPs in transactional" });
  const row = within(pool).getByText("203.0.113.25").closest("a");
  expect(row?.textContent).toContain("No PTR");
  expect(await screen.findByText(/day 9 of 17, [\d,]+ of [\d,]+ today/)).toBeTruthy();
  expect(screen.getByText(/^\d+ IPs in \d+ pools, 1 needs a fix$/)).toBeTruthy();
});

test("IPs and pools lists the delivery nodes, and an address names its node", async () => {
  wrap(<Ips />);
  const table = await screen.findByRole("table", { name: "Delivery nodes" });
  const live = (await within(table).findByText("mta-1")).closest("tr");
  expect(live?.textContent).toMatch(
    /Live2Batch 50, 50\/s shared, each mailbox's own sessions, 5 per other domain/,
  );
  const stopped = within(table).getByText("mta-3").closest("tr");
  expect(stopped?.textContent).toMatch(/Last seen \d\d-\d\d \d\d:\d\d UTC0/);
  cleanup();
  wrap(<IpPage address="203.0.113.26" />);
  expect(await screen.findByText(/In pool bulk, on node mta-2,/)).toBeTruthy();
});

test("Suppressions filtered by reason shows only that reason, and the menu counts each reason", async () => {
  const change = vi.fn();
  wrap(<Suppressions search={{ reason: ["complaint"] }} onSearchChange={change} />);
  const list = screen.getByRole("list", { name: "Suppressions" });
  await within(list).findAllByText("Complaint");
  expect(within(list).queryByText("Hard bounce")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /Complaint/ }));
  const all = await screen.findByRole("menuitemradio", { name: /All reasons/ });
  expect(all.textContent).toMatch(/All reasons[\d,]+/);
  fireEvent.click(await screen.findByRole("menuitemradio", { name: /Hard bounce/ }));
  expect(change).toHaveBeenLastCalledWith({ reason: ["hard_bounce"] });
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
});

test("a search that matches nothing says so", async () => {
  wrap(<Suppressions search={{ q: "nobody-here" }} onSearchChange={() => {}} />);
  expect(await screen.findByText('No suppressed address matches "nobody-here".')).toBeTruthy();
});

test("an IP links from its row and shows its blocklists and mailboxes", async () => {
  wrap(<Ips />);
  const row = (await screen.findByText("203.0.113.27")).closest("a");
  expect(row?.getAttribute("href")).toBe("/infrastructure/ips/203.0.113.27");
  cleanup();
  wrap(<IpPage address="203.0.113.27" />);
  expect(await screen.findByRole("table", { name: "Warm-up of 203.0.113.27 by day" })).toBeTruthy();
  const blocklists = screen.getByRole("table", { name: "Blocklists for 203.0.113.27" });
  expect(await within(blocklists).findAllByText("Not listed")).toHaveLength(3);
  expect(screen.getByRole("link", { name: "Messages" }).getAttribute("href")).toBe(
    "/infrastructure/messages?window=24h&ip=203.0.113.27",
  );
});

test("a provisioning IP says what it waits for and Replace swaps it after confirming", async () => {
  const { api } = await import("../api/index.ts");
  const added = await api.addIp("transactional");
  let replacedWith = "";
  wrap(<IpPage address={added.address} onReplaced={(next) => (replacedWith = next)} />);
  fireEvent.click(await screen.findByRole("button", { name: "Replace" }));
  const confirm = await screen.findByRole("dialog", { name: `Replace ${added.address}?` });
  fireEvent.click(within(confirm).getByRole("button", { name: "Replace address" }));
  expect(await screen.findByText(new RegExp(`^Replaced ${added.address} with `))).toBeTruthy();
  await waitFor(() => expect(replacedWith).not.toBe(""));
  expect(replacedWith).not.toBe(added.address);
  await expect(api.getIp(added.address)).rejects.toThrow();
  cleanup();
  wrap(<IpPage address="203.0.113.27" />);
  await screen.findByRole("table", { name: "Warm-up of 203.0.113.27 by day" });
  expect(screen.queryByRole("button", { name: "Replace" })).toBeNull();
});

test("Adopt IP lists the Elastic IPs, says why some wait, and adopts one keeping its PTR", async () => {
  let adopted = "";
  wrap(<Ips onAdded={(address) => (adopted = address)} />);
  fireEvent.click(await screen.findByRole("button", { name: "Adopt IP" }));
  const dialog = await screen.findByRole("dialog", { name: "Adopt IP" });
  const choice = await within(dialog).findByRole("combobox", { name: "Elastic IP" });
  expect(within(choice).getAllByRole("option")).toHaveLength(1);
  expect(within(dialog).getByText("2 more cannot be adopted yet")).toBeTruthy();
  expect(
    within(dialog).getByText(/create-tags --resources eipalloc-0b2c3d4e5f6071829/),
  ).toBeTruthy();
  fireEvent.submit(choice.closest("form") as HTMLFormElement);
  expect(await screen.findByText(/^Adopted 198\.51\.100\.20 into /)).toBeTruthy();
  await waitFor(() => expect(adopted).toBe("198.51.100.20"));
  cleanup();
  wrap(<IpPage address="198.51.100.20" />);
  expect(await screen.findByText(/, adopted, released only by its owner$/)).toBeTruthy();
  expect(screen.getByText("mta7.example.org")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Replace" })).toBeNull();
});

test("a pool name already taken says so in the dialog", async () => {
  wrap(<Ips />);
  fireEvent.click(await screen.findByRole("button", { name: "New pool" }));
  const create = await screen.findByRole("dialog", { name: "New pool" });
  fireEvent.change(within(create).getByRole("textbox", { name: "Name" }), {
    target: { value: "bulk" },
  });
  fireEvent.click(within(create).getByRole("button", { name: "Create pool" }));
  expect(
    await within(create).findByText("Another IP pool already has this name; choose another."),
  ).toBeTruthy();
});

test("an address moves to a new pool, pauses with a reason and resumes, and the empty pool goes", async () => {
  wrap(<Ips />);
  fireEvent.click(await screen.findByRole("button", { name: "New pool" }));
  const create = await screen.findByRole("dialog", { name: "New pool" });
  fireEvent.change(within(create).getByRole("textbox", { name: "Name" }), {
    target: { value: "spare" },
  });
  fireEvent.click(within(create).getByRole("button", { name: "Create pool" }));
  expect(await screen.findByText("Created pool spare")).toBeTruthy();
  cleanup();

  wrap(<IpPage address="203.0.113.24" />);
  fireEvent.click(await screen.findByRole("button", { name: "Move" }));
  const move = await screen.findByRole("dialog", { name: "Move 203.0.113.24" });
  const to = await within(move).findByRole("combobox", { name: "To pool" });
  const spare = within(to)
    .getAllByRole("option")
    .find((o) => o.textContent?.startsWith("spare"));
  fireEvent.change(to, { target: { value: spare?.getAttribute("value") } });
  fireEvent.click(within(move).getByRole("button", { name: "Move" }));
  expect(await screen.findByText("Moved 203.0.113.24 to spare")).toBeTruthy();

  fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
  const pause = await screen.findByRole("dialog", { name: "Pause 203.0.113.24?" });
  fireEvent.change(within(pause).getByRole("textbox", { name: "Reason" }), {
    target: { value: "Gmail deferrals" },
  });
  fireEvent.click(within(pause).getByRole("button", { name: "Pause" }));
  expect(await screen.findByText(/UTC, Gmail deferrals$/)).toBeTruthy();
  fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
  expect(await screen.findByRole("button", { name: "Pause" })).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "Move" }));
  const back = await screen.findByRole("dialog", { name: "Move 203.0.113.24" });
  const pick = await within(back).findByRole("combobox", { name: "To pool" });
  const transactional = within(pick)
    .getAllByRole("option")
    .find((o) => o.textContent?.startsWith("transactional"));
  fireEvent.change(pick, { target: { value: transactional?.getAttribute("value") } });
  fireEvent.click(within(back).getByRole("button", { name: "Move" }));
  expect(await screen.findByText("Moved 203.0.113.24 to transactional")).toBeTruthy();
  cleanup();

  wrap(<Ips />);
  fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
  const remove = await screen.findByRole("dialog", { name: "Delete pool spare?" });
  fireEvent.click(within(remove).getByRole("button", { name: "Delete pool" }));
  expect(await screen.findByText("Deleted pool spare")).toBeTruthy();
});

test("a suppressed address links from its row and says what the next message does and why", async () => {
  wrap(<Suppressions search={{ reason: ["complaint"] }} onSearchChange={() => {}} />);
  const list = screen.getByRole("list", { name: "Suppressions" });
  const row = (await within(list).findAllByText("Complaint"))[0]?.closest("a");
  const href = row?.getAttribute("href") ?? "";
  expect(href).toMatch(/^\/infrastructure\/suppressions\/.+@example\.(com|org|net)$/);
  expect(row?.textContent).toMatch(/Added \d\d-\d\d \d\d:\d\d UTC/);
  cleanup();
  wrap(<SuppressionPage recipient={href.split("/").at(-1) ?? ""} />);
  const title = screen.getByRole("heading", { level: 1 });
  expect(await within(title).findByText("Suppressed")).toBeTruthy();
  expect(screen.getAllByText("Not sent").length).toBe(2);
  expect(screen.getByText("The recipient reported a message as spam.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Suppressions" }).getAttribute("href")).toBe(
    "/infrastructure/suppressions",
  );
});

test("Add address adds a manual record and Remove takes it away after confirming", async () => {
  wrap(<Suppressions search={{}} onSearchChange={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add address" }));
  const dialog = await screen.findByRole("dialog", { name: "Add address" });
  fireEvent.change(within(dialog).getByRole("combobox", { name: "Address" }), {
    target: { value: "noor.tests@example.org" },
  });
  fireEvent.submit(
    within(dialog).getByRole("combobox", { name: "Address" }).closest("form") as HTMLFormElement,
  );
  expect(await screen.findByText("Added noor.tests@example.org")).toBeTruthy();
  cleanup();
  wrap(<SuppressionPage recipient="noor.tests@example.org" />);
  fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
  const confirm = await screen.findByRole("dialog", {
    name: "Remove the All mail record of noor.tests@example.org?",
  });
  fireEvent.click(within(confirm).getByRole("button", { name: "Remove record" }));
  expect(await screen.findByText("This address is not suppressed.")).toBeTruthy();
});
