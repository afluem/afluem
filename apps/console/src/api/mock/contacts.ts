import { isTimeZone } from "../../time-zones.ts";
import { ApiError } from "../errors.ts";
import type {
  Contact,
  ContactDetail,
  ContactField,
  ContactImport,
  ContactImportConfirmation,
  ContactImportFindings,
  ContactImportRequest,
  ContactImportRow,
  ContactImportSkip,
  ContactList,
  ContactOutcome,
  ContactReceived,
  ContactRequest,
  ContactStatus,
  ContactUpdate,
  ListContactsQuery,
  Suppression,
} from "../types.ts";
import { deliveryOf, sendTimeOf } from "./deliveries.ts";
import type { Log } from "./engine.ts";
import { journeyEmailsOf } from "./journeys.ts";
import { sentNewsletters } from "./newsletters.ts";
import { type Person, people } from "./people.ts";
import { activeRecords } from "./suppressions.ts";
import { changeSubscribers, isTopic, resetSubscribers } from "./topics.ts";

const ME = "Ana Souza";
const EMAIL = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;
const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

const added: Person[] = [];
const changed = new Map<string, Person>();
let edits = 0;

/** Counts the changes to contacts in this session, so what is computed from them can be kept. */
export const contactsVersion = () => edits;

/** Every contact, newest first, with the changes of this session. */
export function everyone(): Person[] {
  const base = people().people;
  const list = changed.size > 0 ? base.map((p) => changed.get(p.id) ?? p) : base;
  return added.length > 0 ? [...[...added].reverse(), ...list] : list;
}

function byEmail(email: string): Person | undefined {
  const found = added.find((p) => p.email === email) ?? people().byEmail.get(email);
  return found ? (changed.get(found.id) ?? found) : undefined;
}

function byId(id: string): Person | undefined {
  const found = added.find((p) => p.id === id) ?? people().byId.get(id);
  return found ? (changed.get(found.id) ?? found) : undefined;
}

function editable(p: Person): Person {
  edits += 1;
  if (added.includes(p) || changed.get(p.id) === p) return p;
  const copy = structuredClone(p);
  changed.set(p.id, copy);
  return copy;
}

/** The active record on "*" of each suppressed address. */
export function suppressedAddresses(log: Log) {
  const map = new Map<string, Suppression>();
  for (const r of activeRecords(log)) {
    if (r.topic === "*" && !map.has(r.recipient)) map.set(r.recipient, r);
  }
  return map;
}

const statusOf = (p: Person, record?: Suppression): ContactStatus =>
  record ? "suppressed" : p.topics.length > 0 ? "subscribed" : "unsubscribed";

function received(log: Log, p: Person, record?: Suppression): ContactReceived[] {
  const out: ContactReceived[] = [];
  const now = log.now * 1000;
  for (const n of sentNewsletters()) {
    const d = deliveryOf(p, n, record, now);
    if (!d) continue;
    const outcome: ContactOutcome = d.outcome;
    out.push({
      kind: "newsletter",
      id: n.id,
      name: n.name,
      topic: n.topic,
      sent_at: isoOf(sendTimeOf(p, n)),
      outcome,
    });
  }
  const journeys = journeyEmailsOf(log, p);
  if (journeys.length === 0) return out.reverse();
  return [...out, ...journeys].sort((a, b) => b.sent_at.localeCompare(a.sent_at));
}

function toContact(log: Log, p: Person, record?: Suppression): Contact {
  const last = received(log, p, record)[0];
  return {
    id: p.id,
    email: p.email,
    ...(p.name ? { name: p.name } : {}),
    status: statusOf(p, record),
    ...(record ? { suppression_reason: record.reason } : {}),
    topics: [...p.topics],
    source: { ...p.source },
    ...(p.time_zone ? { time_zone: p.time_zone } : {}),
    created_at: p.created_at,
    ...(last ? { last_activity: last.outcome, last_activity_at: last.sent_at } : {}),
  };
}

function toDetail(log: Log, p: Person): ContactDetail {
  const records = activeRecords(log).filter((r) => r.recipient === p.email);
  const record = records.find((r) => r.topic === "*");
  return {
    ...toContact(log, p, record),
    left_topics: [...p.left].sort((a, b) => b.left_at.localeCompare(a.left_at)),
    suppressions: records.map((r) => ({ ...r })),
    received: received(log, p, record),
  };
}

export function listContacts(log: Log, query: ListContactsQuery, empty = false): ContactList {
  const counts = { all: 0, subscribed: 0, unsubscribed: 0, suppressed: 0 };
  if (empty) return { data: [], total: 0, has_more: false, counts };
  const q = (query.q ?? "").trim().toLowerCase();
  const statuses = query.status ?? [];
  const reasons = query.reason ?? [];
  const suppressed = suppressedAddresses(log);
  const matched: { person: Person; record?: Suppression }[] = [];
  for (const person of everyone()) {
    if (query.topic && !person.topics.includes(query.topic)) continue;
    if (q && !person.email.includes(q) && !person.name?.toLowerCase().includes(q)) continue;
    const record = suppressed.get(person.email);
    const status = statusOf(person, record);
    counts.all += 1;
    counts[status] += 1;
    if (statuses.length > 0 && !statuses.includes(status)) continue;
    if (reasons.length > 0 && !(record && reasons.includes(record.reason))) continue;
    matched.push({ person, ...(record ? { record } : {}) });
  }
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < matched.length;
  return {
    data: matched.slice(offset, offset + limit).map((m) => toContact(log, m.person, m.record)),
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
    counts,
  };
}

export function getContact(log: Log, id: string): ContactDetail {
  const p = byId(id);
  if (!p) throw new ApiError(404, `No contact ${id}.`);
  return toDetail(log, p);
}

function checkTopics(topics: string[]) {
  const unknown = topics.find((t) => !isTopic(t));
  if (unknown) throw new ApiError(400, `No topic ${unknown}.`);
}

function checkTimeZone(zone: string) {
  if (!isTimeZone(zone)) throw new ApiError(400, `${zone} is not an IANA time zone.`);
}

function setTopics(p: Person, topics: string[]) {
  const next = [...new Set(topics)];
  for (const t of p.topics) if (!next.includes(t)) changeSubscribers(t, -1);
  for (const t of next) if (!p.topics.includes(t)) changeSubscribers(t, 1);
  p.topics = next;
}

let sequence: number | undefined;
const nextId = () => {
  sequence = (sequence ?? people().people.length) + 1;
  edits += 1;
  return `con_${String(sequence).padStart(6, "0")}`;
};

export function createContact(log: Log, request: ContactRequest, now: Date): ContactDetail {
  const email = request.email.trim().toLowerCase();
  if (!EMAIL.test(email)) throw new ApiError(400, `${request.email} is not an email address.`);
  if (byEmail(email)) throw new ApiError(409, `${email} is already a contact.`);
  checkTopics(request.topics);
  const zone = request.time_zone?.trim();
  if (zone) checkTimeZone(zone);
  const name = request.name?.trim();
  const person: Person = {
    id: nextId(),
    email,
    ...(name ? { name } : {}),
    topics: [],
    left: [],
    source: { type: "console", name: ME },
    created_at: isoOf(now.getTime()),
    ...(zone ? { time_zone: zone } : {}),
  };
  setTopics(person, request.topics);
  added.push(person);
  return toDetail(log, person);
}

export function updateContact(log: Log, id: string, update: ContactUpdate): ContactDetail {
  const found = byId(id);
  if (!found) throw new ApiError(404, `No contact ${id}.`);
  if (update.topics) {
    checkTopics(update.topics);
    const back = update.topics.find(
      (t) => !found.topics.includes(t) && found.left.some((l) => l.topic === t),
    );
    if (back) {
      const left = found.left.find((l) => l.topic === back)?.left_at.slice(0, 10);
      throw new ApiError(
        409,
        `${found.name ?? found.email} left ${back} on ${left}. Only they can subscribe again.`,
      );
    }
  }
  const zone = update.time_zone?.trim();
  if (zone) checkTimeZone(zone);
  const p = editable(found);
  if (update.time_zone !== undefined) {
    if (zone) p.time_zone = zone;
    else delete p.time_zone;
  }
  if (update.name !== undefined) {
    const name = update.name.trim();
    if (name) p.name = name;
    else delete p.name;
  }
  if (update.topics) setTopics(p, update.topics);
  return toDetail(log, p);
}

export function parseCsv(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let cell = "";
  let quoted = false;
  const source = text.replace(/^﻿/, "");
  for (let k = 0; k < source.length; k += 1) {
    const c = source[k];
    if (quoted) {
      if (c === '"' && source[k + 1] === '"') {
        cell += '"';
        k += 1;
      } else if (c === '"') quoted = false;
      else cell += c;
    } else if (c === '"') quoted = true;
    else if (c === ",") {
      row.push(cell);
      cell = "";
    } else if (c === "\n" || c === "\r") {
      if (c === "\r" && source[k + 1] === "\n") k += 1;
      row.push(cell);
      rows.push(row);
      row = [];
      cell = "";
    } else cell += c;
  }
  if (cell !== "" || row.length > 0) {
    row.push(cell);
    rows.push(row);
  }
  return rows.filter((r) => r.some((value) => value.trim() !== ""));
}

const FIELD_NAMES: [RegExp, ContactField][] = [
  [/^(e-?mail|email_?address|mail|address)$/, "email"],
  [/^(name|full_?name|contact)$/, "name"],
  [/^(first_?name|first|given_?name|firstname)$/, "first_name"],
  [/^(last_?name|last|surname|family_?name|lastname)$/, "last_name"],
];

function proposeField(header: string, values: string[], emailTaken: boolean): ContactField {
  const key = header
    .trim()
    .toLowerCase()
    .replace(/[\s-]+/g, "_");
  const named = FIELD_NAMES.find(([pattern]) => pattern.test(key))?.[1];
  if (named === "email") return emailTaken ? "ignore" : "email";
  if (named) return named;
  const filled = values.filter((v) => v.trim() !== "");
  if (
    !emailTaken &&
    filled.length > 0 &&
    filled.filter((v) => v.includes("@")).length * 2 > filled.length
  )
    return "email";
  return "custom";
}

interface MockImport {
  data: ContactImport;
  header: string[];
  rows: string[][];
}

const imports = new Map<string, MockImport>();

interface Analysis {
  findings: ContactImportFindings;
  skips: ContactImportSkip[];
  keep: { email: string; row: string[] }[];
}

function analyze(log: Log, rows: string[][], fields: ContactField[]): Analysis {
  const at = fields.indexOf("email");
  const lastRow = new Map<string, number>();
  const invalid: ContactImportRow[] = [];
  const empty: ContactImportRow[] = [];
  const duplicates: ContactImportRow[] = [];
  const emails = rows.map((r) => (r[at] ?? "").trim().toLowerCase());
  emails.forEach((email, k) => {
    if (email && EMAIL.test(email)) lastRow.set(email, k);
  });
  emails.forEach((email, k) => {
    const value = (rows[k]?.[at] ?? "").trim();
    if (!email) empty.push({ row: k + 2, value });
    else if (!EMAIL.test(email)) invalid.push({ row: k + 2, value });
    else if (lastRow.get(email) !== k) duplicates.push({ row: k + 2, value });
  });
  const suppressed = suppressedAddresses(log);
  const keep = [...lastRow].map(([email, k]) => ({ email, row: rows[k] ?? [] }));
  const existing = keep.filter((r) => byEmail(r.email)).length;
  const bad = [...invalid, ...empty].sort((a, b) => a.row - b.row);
  return {
    findings: {
      new: keep.length - existing,
      existing,
      duplicates: duplicates.length,
      invalid: bad.length,
      suppressed: keep.filter((r) => suppressed.has(r.email)).length,
      invalid_rows: bad.slice(0, 10),
      duplicate_rows: duplicates.slice(0, 10),
    },
    skips: [
      { reason: "duplicate" as const, rows: duplicates },
      { reason: "invalid_address" as const, rows: invalid },
      { reason: "empty_address" as const, rows: empty },
    ].filter((s) => s.rows.length > 0),
    keep,
  };
}

export function createContactImport(
  log: Log,
  request: ContactImportRequest,
  now: Date,
): ContactImport {
  const [header, ...rows] = parseCsv(request.csv);
  if (!header || rows.length === 0)
    throw new ApiError(400, "The file has no rows under its header.");
  let emailTaken = false;
  const fields = header.map((h, k) => {
    const field = proposeField(
      h,
      rows.slice(0, 50).map((r) => r[k] ?? ""),
      emailTaken,
    );
    if (field === "email") emailTaken = true;
    return field;
  });
  if (!emailTaken) throw new ApiError(400, "No column of the file holds email addresses.");
  const id = `imp_${String(imports.size + 1).padStart(2, "0")}`;
  const data: ContactImport = {
    id,
    file_name: request.file_name,
    status: "proposed",
    rows: rows.length,
    columns: header.map((name, k) => ({
      name,
      samples: rows.slice(0, 3).map((r) => r[k] ?? ""),
      field: fields[k] ?? "ignore",
    })),
    findings: analyze(log, rows, fields).findings,
    topics: [],
    proposed_by: "agent",
    created_at: isoOf(now.getTime()),
  };
  imports.set(id, { data, header, rows });
  return structuredClone(data);
}

export function getContactImport(id: string): ContactImport {
  const found = imports.get(id);
  if (!found) throw new ApiError(404, `No import ${id}.`);
  return structuredClone(found.data);
}

export function confirmContactImport(
  log: Log,
  id: string,
  confirmation: ContactImportConfirmation,
  now: Date,
): ContactImport {
  const found = imports.get(id);
  if (!found) throw new ApiError(404, `No import ${id}.`);
  if (found.data.status === "done") throw new ApiError(409, "This import is already done.");
  const fields = found.header.map(
    (name) => confirmation.columns.find((c) => c.name === name)?.field ?? "ignore",
  );
  if (fields.filter((f) => f === "email").length !== 1)
    throw new ApiError(400, "Exactly one column must map to email.");
  checkTopics(confirmation.topics);
  const { findings, skips, keep } = analyze(log, found.rows, fields);
  const value = (row: string[], field: ContactField) => {
    const k = fields.indexOf(field);
    return k < 0 ? "" : (row[k] ?? "").trim();
  };
  const at = isoOf(now.getTime());
  let addedCount = 0;
  let updatedCount = 0;
  for (const { email, row } of keep) {
    const name =
      value(row, "name") || [value(row, "first_name"), value(row, "last_name")].join(" ").trim();
    const existing = byEmail(email);
    if (existing) {
      const p = editable(existing);
      if (name) p.name = name;
      setTopics(p, [
        ...p.topics,
        ...confirmation.topics.filter((t) => !p.left.some((l) => l.topic === t)),
      ]);
      updatedCount += 1;
    } else {
      const person: Person = {
        id: nextId(),
        email,
        ...(name ? { name } : {}),
        topics: [],
        left: [],
        source: { type: "import", name: found.data.file_name },
        created_at: at,
      };
      setTopics(person, confirmation.topics);
      added.push(person);
      addedCount += 1;
    }
  }
  found.data = {
    ...found.data,
    status: "done",
    columns: found.data.columns.map((c, k) => ({ ...c, field: fields[k] ?? "ignore" })),
    findings,
    topics: [...confirmation.topics],
    confirmed_by: ME,
    confirmed_at: at,
    result: { added: addedCount, updated: updatedCount, skipped: skips },
  };
  return structuredClone(found.data);
}

export function resetContacts() {
  added.length = 0;
  changed.clear();
  imports.clear();
  sequence = undefined;
  edits += 1;
  resetSubscribers();
}
