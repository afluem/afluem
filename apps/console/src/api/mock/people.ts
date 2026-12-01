import type { ContactSource, ContactTopicLeft, Suppression, SuppressionReason } from "../types.ts";
import { sentNewsletters } from "./newsletters.ts";
import { noise } from "./random.ts";
import { suppressedOn, TOPICS } from "./topics.ts";

export interface Person {
  id: string;
  email: string;
  name?: string;
  topics: string[];
  left: ContactTopicLeft[];
  source: ContactSource;
  created_at: string;
  time_zone?: string;
  suppression?: Suppression;
  outcomes?: Record<string, "returned" | "complained" | "unsubscribed">;
}

export const PEOPLE = {
  subscribed: 20_512,
  unsubscribed: 1_184,
  hard_bounce: 268,
  complaint: 26,
  manual: 6,
};

export const PEOPLE_TOTAL =
  PEOPLE.subscribed + PEOPLE.unsubscribed + PEOPLE.hard_bounce + PEOPLE.complaint + PEOPLE.manual;

const FIRST = [
  "Aiko",
  "Amara",
  "Arjun",
  "Astrid",
  "Beatriz",
  "Bilal",
  "Camila",
  "Chen",
  "Clara",
  "Dario",
  "Dmitri",
  "Elif",
  "Emeka",
  "Esther",
  "Farah",
  "Felipe",
  "Freya",
  "Gabriel",
  "Hana",
  "Hugo",
  "Ines",
  "Ivan",
  "Jana",
  "Jonas",
  "Kenji",
  "Lara",
  "Leon",
  "Luca",
  "Maya",
  "Mateo",
  "Mia",
  "Nadia",
  "Nikos",
  "Noor",
  "Olga",
  "Omar",
  "Paula",
  "Pedro",
  "Rania",
  "Ravi",
  "Rosa",
  "Sami",
  "Sara",
  "Sofia",
  "Tariq",
  "Teresa",
  "Theo",
  "Valeria",
  "Vikram",
  "Yara",
  "Yusuf",
  "Zoe",
  "Malik",
  "Ingrid",
  "Diego",
  "Leila",
  "Oskar",
  "Petra",
  "Rui",
  "Selin",
];

const LAST = [
  "Abbott",
  "Adeyemi",
  "Almeida",
  "Andersen",
  "Barros",
  "Bauer",
  "Bennett",
  "Brandt",
  "Campos",
  "Carvalho",
  "Castro",
  "Dalton",
  "Duarte",
  "Eriksen",
  "Ferreira",
  "Fischer",
  "Fonseca",
  "Garcia",
  "Gomes",
  "Haddad",
  "Halvorsen",
  "Ibarra",
  "Jensen",
  "Kaplan",
  "Keller",
  "Kowalski",
  "Lambert",
  "Lindqvist",
  "Lopes",
  "Marchetti",
  "Moreau",
  "Nakamura",
  "Novak",
  "Okafor",
  "Oliveira",
  "Ortega",
  "Petrov",
  "Pinto",
  "Quintero",
  "Ramos",
  "Rebelo",
  "Rossi",
  "Saito",
  "Schmidt",
  "Serrano",
  "Silveira",
  "Tanaka",
  "Teixeira",
  "Torres",
  "Vasquez",
  "Vieira",
  "Wagner",
  "Weber",
  "Yilmaz",
  "Zanetti",
  "Moretti",
  "Hoffmann",
  "Navarro",
  "Lindgren",
  "Okonkwo",
];

const DOMAINS = ["example.com", "example.net", "example.org"];

/** The time zones of the contacts and the share of each; the rest have none. */
export const ZONES: [string, number][] = [
  ["America/Los_Angeles", 9],
  ["America/Chicago", 6],
  ["America/New_York", 13],
  ["America/Sao_Paulo", 9],
  ["Europe/London", 10],
  ["Europe/Lisbon", 4],
  ["Europe/Berlin", 12],
  ["Africa/Lagos", 4],
  ["Asia/Kolkata", 7],
  ["Asia/Singapore", 4],
  ["Asia/Tokyo", 6],
  ["Australia/Sydney", 5],
];

const ZONELESS = 11;

function zoneOf(r: number): string | undefined {
  let at = r * (ZONES.reduce((sum, [, w]) => sum + w, 0) + ZONELESS);
  for (const [zone, weight] of ZONES) {
    at -= weight;
    if (at < 0) return zone;
  }
  return undefined;
}

const SOURCES: ContactSource[] = [
  { type: "form", name: "Sign-up form" },
  { type: "form", name: "Sign-up form" },
  { type: "form", name: "Sign-up form" },
  { type: "import", name: "customers-2026-06.csv" },
  { type: "import", name: "webinar-sept.csv" },
  { type: "api", name: "prod-auth" },
  { type: "console", name: "Ana Souza" },
];

const DAY = 86_400_000;
const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");
const pick = <T>(list: readonly T[], r: number) =>
  list[Math.floor(r * list.length) % list.length] as T;

const record = (
  recipient: string,
  reason: SuppressionReason,
  at: string,
  evidence: string,
): Suppression => ({
  recipient,
  topic: "*",
  reason,
  evidence,
  occurred_at: at,
  created_at: at,
});

const ME = "Ana Souza";
const REVIEWER = "Tiago Ferraz";

const WRITTEN: Person[] = [
  {
    id: "con_000001",
    email: "lena@example.org",
    name: "Lena Hartmann",
    topics: ["Product updates", "Tips", "Events"],
    left: [],
    source: { type: "form", name: "Sign-up form" },
    created_at: "2026-08-12T10:24:00Z",
    time_zone: "Europe/Berlin",
  },
  {
    id: "con_000002",
    email: "rafael@example.net",
    name: "Rafael Costa",
    topics: ["Product updates", "Offers"],
    left: [{ topic: "Tips", left_at: "2026-10-27T16:42:00Z" }],
    source: { type: "import", name: "customers-2026-06.csv" },
    created_at: "2026-06-03T09:00:00Z",
    time_zone: "America/Sao_Paulo",
    outcomes: { nl_05: "unsubscribed" },
  },
  {
    id: "con_000003",
    email: "joao@example.org",
    name: "Joao Mendes",
    topics: ["Product updates"],
    left: [],
    source: { type: "import", name: "customers-2026-06.csv" },
    created_at: "2026-06-03T09:00:00Z",
    time_zone: "Europe/Lisbon",
    suppression: record("joao@example.org", "hard_bounce", "2026-10-06T09:03:41Z", "dsn:5.1.1"),
    outcomes: { nl_06: "returned" },
  },
  {
    id: "con_000004",
    email: "priya@example.com",
    name: "Priya Nair",
    topics: ["Offers", "Tips"],
    left: [],
    source: { type: "form", name: "Sign-up form" },
    created_at: "2026-07-19T18:11:00Z",
    time_zone: "Asia/Kolkata",
    suppression: record("priya@example.com", "complaint", "2026-11-24T11:26:05Z", "fbl:yahoo"),
    outcomes: { nl_09: "complained" },
  },
  {
    id: "con_000005",
    email: "marta@example.net",
    name: "Marta Silveira",
    topics: [],
    left: [
      { topic: "Product updates", left_at: "2026-11-03T10:15:00Z" },
      { topic: "Offers", left_at: "2026-09-22T13:02:00Z" },
    ],
    source: { type: "import", name: "customers-2026-06.csv" },
    created_at: "2026-06-03T09:00:00Z",
    outcomes: { nl_04: "unsubscribed", nl_13: "unsubscribed" },
  },
  {
    id: "con_000006",
    email: "kim@example.com",
    name: "Kim Park",
    topics: ["Offers"],
    left: [],
    source: { type: "console", name: ME },
    created_at: "2026-11-28T15:40:00Z",
    time_zone: "Asia/Tokyo",
  },
  {
    id: "con_000007",
    email: "tomas@example.org",
    name: "Tomas Becker",
    topics: ["Product updates"],
    left: [],
    source: { type: "form", name: "Sign-up form" },
    created_at: "2026-04-02T08:30:00Z",
    time_zone: "Europe/Berlin",
    suppression: record("tomas@example.org", "manual", "2026-11-12T10:05:00Z", REVIEWER),
  },
];

type Kind =
  | "subscribed"
  | "unsubscribed"
  | Exclude<SuppressionReason, "soft_bounce" | "unsubscribe">;

const kindOf = (p: Person): Kind =>
  p.suppression
    ? (p.suppression.reason as Kind)
    : p.topics.length > 0
      ? "subscribed"
      : "unsubscribed";

function shuffled(n: number, salt: number) {
  const order = Array.from({ length: n }, (_, i) => i);
  for (let i = n - 1; i > 0; i -= 1) {
    const j = Math.floor(noise(i * 7919 + salt) * (i + 1));
    [order[i], order[j]] = [order[j] as number, order[i] as number];
  }
  return order;
}

function assignTopics(pool: string[][], counts: number[]) {
  const size = pool.length;
  let start = 0;
  TOPICS.forEach((topic, t) => {
    const count = Math.min(counts[t] ?? 0, size);
    for (let k = 0; k < count; k += 1) pool[(start + k) % size]?.push(topic.name);
    start = (start + count) % size;
  });
}

const FIRST_SEND = Date.parse("2026-09-01T00:00:00Z");
const START = Date.parse("2025-12-01T00:00:00Z");
const END = Date.parse("2026-11-29T18:00:00Z");

function generate(): Person[] {
  const written = WRITTEN.map((p) => structuredClone(p));
  const seen = new Set(written.map((p) => p.email));
  const sent = sentNewsletters().filter((n) => Date.parse(n.send_at) < END);
  const taken = (kind: Kind) => written.filter((p) => kindOf(p) === kind).length;
  const kinds: Kind[] = [];
  for (const kind of ["hard_bounce", "complaint", "manual", "unsubscribed", "subscribed"] as const)
    for (let k = taken(kind); k < PEOPLE[kind]; k += 1) kinds.push(kind);
  const order = shuffled(kinds.length, 17);
  const suppressedPool: string[][] = [];
  const subscribedPool: string[][] = [];
  const bulk: { person: Person; kind: Kind; seed: number }[] = [];

  kinds.forEach((kind, k) => {
    const seed = order[k] ?? k;
    const r = (salt: number) => noise(seed * 104_729 + salt * 15_485_863);
    const first = pick(FIRST, r(1));
    const last = pick(LAST, r(2));
    const shape = r(3);
    const local =
      shape < 0.55
        ? `${first}.${last}`
        : shape < 0.75
          ? `${first}${last}`
          : shape < 0.9
            ? `${first.charAt(0)}.${last}`
            : `${first}_${last}`;
    let email = `${local.toLowerCase()}@${pick(DOMAINS, r(4))}`;
    for (let n = 2; seen.has(email); n += 1) email = email.replace(/\d*@/, `${n}@`);
    seen.add(email);
    const early = kind !== "subscribed";
    const span = (early ? FIRST_SEND - 3 * DAY : END) - START;
    const created = START + Math.floor((1 - Math.sqrt(1 - r(5))) * span);
    const zone = zoneOf(r(8));
    const person: Person = {
      id: "",
      email,
      ...(r(6) < 0.92 ? { name: `${first} ${last}` } : {}),
      topics: [],
      left: [],
      source: pick(SOURCES, r(7)),
      created_at: isoOf(Math.floor(created / 60_000) * 60_000),
      ...(zone ? { time_zone: zone } : {}),
    };
    if (kind === "subscribed") subscribedPool.push(person.topics);
    else if (kind !== "unsubscribed") suppressedPool.push(person.topics);
    bulk.push({ person, kind, seed });
  });

  const inWritten = (topic: string, suppressed: boolean) =>
    written.filter((p) => !!p.suppression === suppressed && p.topics.includes(topic)).length;
  assignTopics(
    suppressedPool,
    TOPICS.map((t) => suppressedOn(t.subscribers) - inWritten(t.name, true)),
  );
  assignTopics(
    subscribedPool,
    TOPICS.map((t) => t.subscribers - suppressedOn(t.subscribers) - inWritten(t.name, false)),
  );

  for (const { person, kind, seed } of bulk) {
    if (kind === "subscribed") continue;
    const r = (salt: number) => noise(seed * 7_919 + salt * 104_729);
    const created = Date.parse(person.created_at);
    const after = (topics: string[]) =>
      sent.filter((n) => topics.includes(n.topic) && Date.parse(n.send_at) > created);
    if (kind === "unsubscribed") {
      const topic = pick(TOPICS, r(1)).name;
      const n = pick(after([topic]), r(2));
      if (!n) continue;
      const at = Date.parse(n.send_at) + Math.floor(r(3) * 20 * 3_600_000);
      person.left.push({ topic, left_at: isoOf(Math.floor(at / 1000) * 1000) });
      person.outcomes = { [n.id]: "unsubscribed" };
      continue;
    }
    const n = kind === "manual" ? undefined : pick(after(person.topics), r(1));
    let at = FIRST_SEND + Math.floor(r(2) * 80 * DAY);
    let evidence = kind === "manual" ? pick([ME, REVIEWER], r(3)) : "dsn:5.1.1";
    if (n) {
      const complaint = kind === "complaint";
      const delay = complaint ? 3_600_000 + r(2) * 30 * 3_600_000 : 60_000 + r(2) * 2_400_000;
      at = Date.parse(n.send_at) + Math.floor(delay);
      evidence = complaint
        ? pick(["fbl:yahoo", "fbl:outlook"], r(3))
        : pick(["dsn:5.1.1", "dsn:5.1.1", "dsn:5.1.10", "dsn:5.4.1"], r(3));
      person.outcomes = { [n.id]: complaint ? "complained" : "returned" };
    }
    person.suppression = record(person.email, kind, isoOf(Math.floor(at / 1000) * 1000), evidence);
  }

  const people = bulk.map((b) => b.person);
  [...people]
    .sort((a, b) => a.created_at.localeCompare(b.created_at) || a.email.localeCompare(b.email))
    .forEach((p, k) => {
      p.id = `con_${String(k + written.length + 1).padStart(6, "0")}`;
    });
  return [...written, ...people].sort(
    (a, b) => b.created_at.localeCompare(a.created_at) || b.id.localeCompare(a.id),
  );
}

let cache:
  | { people: Person[]; byEmail: Map<string, Person>; byId: Map<string, Person> }
  | undefined;

export function people() {
  if (!cache) {
    const list = generate();
    cache = {
      people: list,
      byEmail: new Map(list.map((p) => [p.email, p])),
      byId: new Map(list.map((p) => [p.id, p])),
    };
  }
  return cache;
}

export function peopleSuppressions(): Suppression[] {
  return people().people.flatMap((p) => (p.suppression ? [p.suppression] : []));
}
