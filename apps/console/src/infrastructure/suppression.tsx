import {
  Button,
  DisclosureList,
  EmptyState,
  KeyValue,
  PageHeader,
  Section,
  Status,
  useLink,
} from "@afluem/react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { ArrowRight, CloudOff } from "lucide-react";
import { ApiError, type Suppression, type SuppressionDetail } from "../api/index.ts";
import { messagesQuery, suppressionQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure, namedByPeople } from "./copy.ts";
import { listHref, type MessagesSearch, messageHref, stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { RemoveSuppression } from "./suppression-actions.tsx";
import { ReasonStatus } from "./suppressions.tsx";
import { evidenceText, SUPPRESSIONS_PATH, topicLabel } from "./suppressions-model.ts";

/** Whether a message of each kind would go out now, and until when it would not. */
function nextMessage(d: SuppressionDetail) {
  const until = (topics: string[]) =>
    d.records
      .filter((r) => topics.includes(r.topic))
      .map((r) => r.expires_at)
      .reduce<string | null | undefined>(
        (last, at) => (last === null || at === undefined ? null : !last || at > last ? at : last),
        undefined,
      );
  const word = (value: "suppressed" | "not_suppressed", end: string | null | undefined) =>
    value === "not_suppressed" ? (
      <Status status="ok">Sent</Status>
    ) : (
      <Status status="fail">
        {end ? `Not sent until ${stamp(end).slice(0, 11)} UTC` : "Not sent"}
      </Status>
    );
  return [
    { label: "Transactional", value: word(d.transactional, until(["*"])) },
    { label: "Marketing", value: word(d.marketing, until(["*", "*marketing"])) },
  ];
}

/** The state beside the address: all mail stopped, only marketing, or nothing now. */
function overall(d: SuppressionDetail) {
  if (d.transactional === "suppressed") return <Status status="fail">Suppressed</Status>;
  if (d.marketing === "suppressed") return <Status status="warn">Marketing only</Status>;
  return <Status status="ok">Not suppressed</Status>;
}

function Why({ record }: { record: Suppression }) {
  const why = evidenceText(record.evidence);
  return (
    <>
      {why.text}
      {why.code ? <span className="af-mono ml-2">{why.code}</span> : null}
    </>
  );
}

/** One suppressed address: what a message to it would do now, and each record that stops mail to it. */
export function SuppressionPage({ recipient }: { recipient: string }) {
  const detail = useQuery(suppressionQuery(recipient));
  const d = detail.data;
  const link = useLink();
  const list: MessagesSearch = { window: "7d", q: recipient };
  const messages = useInfiniteQuery(messagesQuery(list));
  const sent = messages.data?.pages[0]?.total;
  const back = { label: "Suppressions", href: SUPPRESSIONS_PATH };

  useTitle(`${recipient} - Suppressions`);

  if (detail.isError && !d) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
    return (
      <>
        <PageHeader back={back} title={recipient} />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This address is not suppressed." : "The address did not load."}
          description={notFound ? undefined : failure(detail.error)}
          action={
            <Button size="sm" render={<a href={SUPPRESSIONS_PATH} />}>
              All suppressions
            </Button>
          }
        />
      </>
    );
  }

  const facts = (r: Suppression) => [
    ...(r.message_id
      ? [
          {
            label: "Message",
            value: link({
              href: messageHref(r.message_id, { window: "7d" }),
              className: "af-link af-mono",
              children: r.message_id,
            }),
          },
        ]
      : []),
    ...(r.origin
      ? [
          {
            label: "Source",
            value: r.origin.name,
            mono: !namedByPeople(r.origin.type),
          },
        ]
      : []),
    { label: "Added", value: `${stamp(r.created_at)} UTC`, mono: true },
    {
      label: "Expires",
      value: r.expires_at ? `${stamp(r.expires_at)} UTC` : "Never",
      mono: Boolean(r.expires_at),
    },
  ];

  return (
    <>
      <PageHeader
        back={back}
        title={recipient}
        status={d ? overall(d) : null}
        description={
          sent === undefined
            ? " "
            : sent === 0
              ? "No message to this address in 7 days"
              : `${formatCount(sent)} ${sent === 1 ? "message" : "messages"} to this address in 7 days`
        }
        actions={
          <Button render={<a href={listHref(list)} />}>
            Messages
            <ArrowRight size={16} aria-hidden />
          </Button>
        }
      />
      <Section
        title="Next message"
        description="What a message sent to this address now would do."
        aria-busy={!d}
      >
        <KeyValue wide items={d ? nextMessage(d) : []} />
      </Section>
      <Section
        title="Why"
        description="Each record stops some mail to this address. Removing one lets that mail through again."
        aria-busy={!d}
      >
        <DisclosureList
          items={(d?.records ?? []).map((r) => ({
            id: r.topic,
            title: topicLabel(r.topic),
            detail: <Why record={r} />,
            end: <ReasonStatus reason={r.reason} />,
            defaultOpen: true,
            children: (
              <>
                <KeyValue wide items={facts(r)} />
                <div>
                  <RemoveSuppression record={r} />
                </div>
              </>
            ),
          }))}
        />
      </Section>
    </>
  );
}
