import { beforeEach, expect, test } from "vitest";
import {
  confirmContactImport,
  createContact,
  createContactImport,
  getContact,
  getContactImport,
  listContacts,
  resetContacts,
  updateContact,
} from "./contacts.ts";
import { logAt } from "./engine.ts";
import { getNewsletter, listTopics } from "./newsletters.ts";
import { getSuppression, listSuppressions, removeSuppression } from "./suppressions.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

beforeEach(() => {
  resetContacts();
});

test("counts every contact by status, newest first", () => {
  const list = listContacts(log, {});
  expect(list.counts).toEqual({
    all: 21_996,
    subscribed: 20_512,
    unsubscribed: 1_184,
    suppressed: 300,
  });
  expect(list.total).toBe(21_996);
  expect(list.data).toHaveLength(25);
  const times = list.data.map((c) => c.created_at);
  expect([...times].sort().reverse()).toEqual(times);
  const next = listContacts(log, { cursor: list.next_cursor });
  expect(next.data[0]?.id).not.toBe(list.data[0]?.id);
  expect(listContacts(log, {}, true)).toMatchObject({ data: [], total: 0 });
});

test("a topic has as many contacts as it has subscribers, and its suppressed ones are the newsletter's", () => {
  for (const topic of listTopics().data) {
    const list = listContacts(log, { topic: topic.name, limit: 1 });
    expect(list.total).toBe(topic.subscribers);
  }
  const november = getNewsletter(log, "nl_01");
  const left = listContacts(log, { topic: november.topic, status: ["suppressed"] });
  expect(left.total).toBe(november.suppressed);
  expect(left.total).toBe(214);
});

test("filters by status, by reason and by part of the name or the address", () => {
  const complained = listContacts(log, { status: ["suppressed"], reason: ["complaint"] });
  expect(complained.total).toBe(26);
  expect(complained.data.every((c) => c.suppression_reason === "complaint")).toBe(true);
  expect(listContacts(log, { status: ["unsubscribed"] }).data.every((c) => c.topics.length === 0));
  expect(listContacts(log, { q: "Lena Hart" }).data.map((c) => c.email)).toEqual([
    "lena@example.org",
  ]);
  expect(listContacts(log, { q: "priya@" }).data[0]).toMatchObject({
    status: "suppressed",
    suppression_reason: "complaint",
  });
});

test("a suppressed contact's record is the one Suppressions lists, and removing it frees the contact", () => {
  const joao = getContact(log, "con_000003");
  expect(joao.status).toBe("suppressed");
  expect(joao.suppressions).toEqual(getSuppression(log, "joao@example.org").records);
  expect(joao.suppressions[0]).toMatchObject({ reason: "hard_bounce", evidence: "dsn:5.1.1" });
  expect(listSuppressions(log, { q: "joao@example.org" }).total).toBe(1);
  expect(joao.received.map((r) => [r.id, r.outcome])).toContainEqual(["nl_06", "returned"]);
  expect(joao.received.some((r) => r.id === "nl_04")).toBe(false);
  removeSuppression(log, "joao@example.org", "*");
  expect(getContact(log, "con_000003").status).toBe("subscribed");
});

test("a topic change moves the topic's subscribers, and a topic the contact left stays off", () => {
  const before = listTopics().data.find((t) => t.name === "Events")?.subscribers ?? 0;
  const kim = updateContact(log, "con_000006", { topics: ["Offers", "Events"] });
  expect(kim.topics).toEqual(["Offers", "Events"]);
  expect(listTopics().data.find((t) => t.name === "Events")?.subscribers).toBe(before + 1);
  expect(() => updateContact(log, "con_000002", { topics: ["Product updates", "Tips"] })).toThrow(
    /left Tips on 2026-10-27/,
  );
  const rafael = getContact(log, "con_000002");
  expect(rafael.left_topics).toEqual([{ topic: "Tips", left_at: "2026-10-27T16:42:00Z" }]);
  expect(rafael.received.find((r) => r.id === "nl_05")?.outcome).toBe("unsubscribed");
});

test("contacts carry an IANA time zone, or none", () => {
  expect(getContact(log, "con_000001").time_zone).toBe("Europe/Berlin");
  expect(getContact(log, "con_000005").time_zone).toBeUndefined();
  const zones = new Set(listContacts(log, { limit: 100 }).data.map((c) => c.time_zone));
  expect(zones.size).toBeGreaterThan(5);
  expect(updateContact(log, "con_000005", { time_zone: "Europe/Lisbon" }).time_zone).toBe(
    "Europe/Lisbon",
  );
  expect(updateContact(log, "con_000005", { time_zone: "" }).time_zone).toBeUndefined();
  expect(() => updateContact(log, "con_000005", { time_zone: "Mars/Olympus" })).toThrow(
    /not an IANA time zone/,
  );
});

test("adds a contact by hand once per address", () => {
  const made = createContact(log, { email: "Noa@Example.com", name: "Noa", topics: ["Tips"] }, NOW);
  expect(made).toMatchObject({ email: "noa@example.com", status: "subscribed", received: [] });
  expect(listContacts(log, {}).data[0]?.email).toBe("noa@example.com");
  expect(listContacts(log, {}).total).toBe(21_997);
  expect(() => createContact(log, { email: "noa@example.com", topics: [] }, NOW)).toThrow(
    /already a contact/,
  );
  expect(() => createContact(log, { email: "noa", topics: [] }, NOW)).toThrow(/not an email/);
});

const CSV = [
  "Email,First name,Last name,plan",
  "new.one@example.com,New,One,trial",
  "LENA@example.org,Lena,Hartmann,pro",
  "dup@example.com,Dup,First,trial",
  "not-an-address,Bad,Row,trial",
  ",Empty,Cell,trial",
  "dup@example.com,Dup,Last,trial",
  "priya@example.com,Priya,Nair,pro",
  '"quoted@example.net","Quo, Ted",Name,trial',
].join("\r\n");

test("an import proposes the mapping and reports what it found, without changing a contact", () => {
  const proposal = createContactImport(log, { file_name: "people.csv", csv: CSV }, NOW);
  expect(proposal.columns.map((c) => [c.name, c.field])).toEqual([
    ["Email", "email"],
    ["First name", "first_name"],
    ["Last name", "last_name"],
    ["plan", "custom"],
  ]);
  expect(proposal).toMatchObject({ status: "proposed", rows: 8, proposed_by: "agent", topics: [] });
  expect(proposal.findings).toMatchObject({
    new: 3,
    existing: 2,
    duplicates: 1,
    invalid: 2,
    suppressed: 1,
    invalid_rows: [
      { row: 5, value: "not-an-address" },
      { row: 6, value: "" },
    ],
    duplicate_rows: [{ row: 4, value: "dup@example.com" }],
  });
  expect(listContacts(log, {}).total).toBe(21_996);
  expect(() => createContactImport(log, { file_name: "x.csv", csv: "name\nLena" }, NOW)).toThrow(
    /email addresses/,
  );
});

test("confirming imports with the person's mapping and topics, once", () => {
  const { id } = createContactImport(log, { file_name: "people.csv", csv: CSV }, NOW);
  const tips = listTopics().data.find((t) => t.name === "Tips")?.subscribers ?? 0;
  const mapping = [
    { name: "Email", field: "email" as const },
    { name: "First name", field: "first_name" as const },
    { name: "Last name", field: "last_name" as const },
    { name: "plan", field: "ignore" as const },
  ];
  const done = confirmContactImport(log, id, { columns: mapping, topics: ["Tips"] }, NOW);
  expect(done).toMatchObject({ status: "done", confirmed_by: "Ana Souza", topics: ["Tips"] });
  expect(done.result).toEqual({
    added: 3,
    updated: 2,
    skipped: [
      { reason: "duplicate", rows: [{ row: 4, value: "dup@example.com" }] },
      { reason: "invalid_address", rows: [{ row: 5, value: "not-an-address" }] },
      { reason: "empty_address", rows: [{ row: 6, value: "" }] },
    ],
  });
  expect(getContactImport(id).status).toBe("done");
  expect(listTopics().data.find((t) => t.name === "Tips")?.subscribers).toBe(tips + 3);
  const quoted = listContacts(log, { q: "quoted@" }).data[0];
  expect(quoted).toMatchObject({ name: "Quo, Ted Name", source: { type: "import" } });
  expect(listContacts(log, { q: "dup@" }).data[0]?.name).toBe("Dup Last");
  expect(getContact(log, "con_000004").status).toBe("suppressed");
  expect(() => confirmContactImport(log, id, { columns: mapping, topics: [] }, NOW)).toThrow(
    /already done/,
  );
});

test("confirming needs exactly one email column", () => {
  const { id } = createContactImport(log, { file_name: "people.csv", csv: CSV }, NOW);
  expect(() =>
    confirmContactImport(
      log,
      id,
      { columns: [{ name: "Email", field: "ignore" }], topics: [] },
      NOW,
    ),
  ).toThrow(/Exactly one column/);
});
