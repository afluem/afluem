import { ApiError } from "../errors.ts";
import type {
  GetMessageQuery,
  ListMessagesQuery,
  Message,
  MessageDetail,
  MessageList,
} from "../types.ts";
import { bulkDetail, bulkList, bulkMessage, matchBulk } from "./bulk-messages.ts";
import type { Log } from "./engine.ts";
import { type JourneyMail, journeyIds, journeyMails } from "./journeys.ts";

function toMessage(m: JourneyMail): Message {
  const first = m.person.name?.split(" ")[0] ?? "there";
  return bulkMessage(
    {
      id: m.id,
      from: m.step.email?.from ?? "hello@example.net",
      to: m.person.email,
      subject: (m.step.email?.subject ?? "").replaceAll("{first_name}", first),
      source: { type: "journey", id: m.journey.id, name: m.journey.name },
      provider: { id: m.mail.provider.id, label: m.mail.provider.label },
    },
    m.mail.accepted,
    false,
  );
}

function known(id: string) {
  if (!journeyIds().includes(id)) throw new ApiError(404, `No journey ${id} has sent an email.`);
}

/** Every email of one journey, whatever the window: from and to bound its first and last. */
export function listJourneyMessages(log: Log, query: ListMessagesQuery): MessageList {
  const id = query.journey ?? "";
  known(id);
  const all = journeyMails(log, id);
  let from = Number.POSITIVE_INFINITY;
  let to = Number.NEGATIVE_INFINITY;
  for (const m of all) {
    from = Math.min(from, m.mail.accepted);
    to = Math.max(to, m.mail.accepted + 1000);
  }
  if (all.length === 0) {
    from = log.now * 1000;
    to = from;
  }
  return bulkList(matchBulk(all, toMessage, query), toMessage, from, to, query);
}

const ID = /^msg_JN(\d+)S(\d+)X([0-9A-Z]+)$/;

export const isJourneyMessage = (id: string) => ID.test(id);

/** One email of a journey, with its session and, within that journey, its neighbors. */
export function journeyMessageDetail(log: Log, id: string, query: GetMessageQuery): MessageDetail {
  const match = ID.exec(id);
  const journey = `jrn_${match?.[1] ?? ""}`;
  const mail = journeyIds().includes(journey)
    ? journeyMails(log, journey).find((m) => m.id === id)
    : undefined;
  if (!mail) throw new ApiError(404, `No message ${id}.`);
  const ids =
    query.journey === journey
      ? matchBulk(journeyMails(log, journey), toMessage, query).map((m) => m.id)
      : undefined;
  return bulkDetail(
    toMessage(mail),
    mail.mail.accepted,
    [24_000, 12_000],
    `journey ${mail.journey.name}`,
    ids,
  );
}
