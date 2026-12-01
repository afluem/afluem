import {
  Alert,
  AlertMark,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  Status,
  useLink,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, CloudOff, Mail } from "lucide-react";
import { useEffect, useState } from "react";
import {
  ApiError,
  api,
  type ContactDetail,
  type ContactReceived,
  type Suppression,
} from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { suppressionPath } from "../infrastructure/suppressions-model.ts";
import { contactQuery, topicsQuery } from "../queries.ts";
import { ContactStatusWord, TopicChoices } from "./contacts.tsx";
import { day, OUTCOME, sourceLine } from "./contacts-model.ts";
import { journeyPath } from "./journeys-model.ts";
import { CONTACTS_PATH, newsletterPath, when } from "./messaging-model.ts";

const RECEIVED_COLUMNS: Column<ContactReceived>[] = [
  {
    id: "name",
    header: "Email",
    cell: (r) => r.name,
    detail: (r) => (r.journey ? `Journey, ${r.journey.name}` : "Newsletter"),
  },
  { id: "topic", header: "Topic", width: 170, cell: (r) => r.topic ?? "-" },
  {
    id: "sent",
    header: "Sent, UTC",
    width: 130,
    align: "end",
    mono: true,
    cell: (r) => when(r.sent_at),
  },
  {
    id: "outcome",
    header: "Outcome",
    width: 160,
    cell: (r) => (
      <Status
        status={OUTCOME[r.outcome].kind}
        icon={OUTCOME[r.outcome].ban ? <Ban size={14} aria-hidden /> : undefined}
      >
        {OUTCOME[r.outcome].word}
      </Status>
    ),
  },
];

function SuppressedAlert({ c, record }: { c: ContactDetail; record: Suppression }) {
  const link = useLink();
  const on = day(record.occurred_at);
  const cause = c.received.find((r) => r.outcome === "returned" || r.outcome === "complained");
  const manual = record.reason === "manual";
  const facts = [cause?.name, manual ? undefined : record.evidence].filter(Boolean).join(", ");
  return (
    <Alert
      tone={manual ? "info" : record.reason === "complaint" ? "warn" : "fail"}
      title={
        manual ? (
          <>
            {record.evidence ?? "A person"} <AlertMark>stopped all mail</AlertMark> on {on}.
          </>
        ) : record.reason === "complaint" ? (
          <>
            {c.name ?? c.email} <AlertMark>marked spam</AlertMark> on {on}.
          </>
        ) : (
          <>
            {c.email} <AlertMark>bounced</AlertMark> on {on}.
          </>
        )
      }
    >
      {facts ? `${facts}. ` : null}
      Newsletters leave the address out while the record stands.{" "}
      {link({ href: suppressionPath(c.email), children: "Open in Infrastructure" })}
    </Alert>
  );
}

function Topics({ c, topics }: { c: ContactDetail; topics: string[] }) {
  const [picked, setPicked] = useState(c.topics);
  const queryClient = useQueryClient();
  const toast = useToast();
  useEffect(() => setPicked(c.topics), [c.topics]);
  const save = useMutation({
    mutationFn: () => api.updateContact(c.id, { topics: picked }),
    onSuccess: async (next) => {
      toast.add({ kind: "ok", title: `Saved the topics of ${next.name ?? next.email}` });
      queryClient.setQueryData(contactQuery(c.id).queryKey, next);
      await queryClient.invalidateQueries({ queryKey: ["contacts", "list"] });
      await queryClient.invalidateQueries({ queryKey: ["topics"] });
    },
  });
  const dirty =
    picked.length !== c.topics.length || picked.some((topic) => !c.topics.includes(topic));
  return (
    <Card
      title="Topics"
      padded
      aside={
        <Button size="sm" disabled={!dirty} loading={save.isPending} onClick={() => save.mutate()}>
          Save topics
        </Button>
      }
    >
      {save.isError ? (
        <Alert tone="fail" title="The topics were not saved.">
          {save.error.message}
        </Alert>
      ) : null}
      <TopicChoices
        topics={topics}
        checked={picked}
        onChange={setPicked}
        left={c.left_topics}
        hideLabel
      />
    </Card>
  );
}

export function ContactPage({ id }: { id: string }) {
  const detail = useQuery(contactQuery(id));
  const topics = useQuery(topicsQuery());
  const link = useLink();
  const c = detail.data;

  useEffect(() => {
    document.title = `${c?.name ?? c?.email ?? "Contact"} - Contacts - afluem`;
  }, [c?.name, c?.email]);

  if (detail.isError && !c) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Contacts" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This contact does not exist." : "The contact did not load."}
          description={notFound ? undefined : failure(detail.error)}
          action={
            <Button size="sm" render={(props) => link({ ...props, href: CONTACTS_PATH })}>
              All contacts
            </Button>
          }
        />
      </>
    );
  }

  const record = c?.suppressions.find((r) => r.topic === "*");
  return (
    <>
      <PageHeader
        crumbs="Contacts"
        title={c ? (c.name ?? c.email) : "-"}
        description={
          c ? (
            <>
              {c.name ? `${c.email} ` : null}
              <ContactStatusWord c={c} />
            </>
          ) : undefined
        }
      />
      {c && record ? <SuppressedAlert c={c} record={record} /> : null}
      <div className="af-split">
        <div className="af-stack af-stack--loose">
          {c ? (
            <Topics c={c} topics={(topics.data?.data ?? []).map((t) => t.name)} />
          ) : (
            <Card title="Topics" padded aria-busy="true" />
          )}
          <Card title="Received" aside={c ? <p>{c.received.length}</p> : undefined}>
            <DataTable
              bare
              label="Received"
              columns={RECEIVED_COLUMNS}
              rows={c?.received ?? []}
              rowKey={(r) => `${r.kind}|${r.id}`}
              rowHref={(r) =>
                r.journey ? journeyPath(r.journey.id, "report") : newsletterPath(r.id, "report")
              }
              empty={
                c ? (
                  <EmptyState icon={<Mail size={16} aria-hidden />} title="Nothing sent yet." />
                ) : undefined
              }
            />
          </Card>
        </div>
        <Panel label="Contact">
          <PanelSection title="Contact">
            <PanelRow label="Email">{c?.email ?? "-"}</PanelRow>
            <PanelRow label="Name">{c?.name ?? "-"}</PanelRow>
            <PanelRow label="Time zone">
              {c?.time_zone ? <span className="af-mono">{c.time_zone}</span> : "-"}
            </PanelRow>
            <PanelRow label="Added" note={c ? sourceLine(c.source) : undefined}>
              <span className="af-mono">{day(c?.created_at)}</span>
            </PanelRow>
            <PanelRow
              label="Last activity"
              note={c?.last_activity ? OUTCOME[c.last_activity].word : undefined}
            >
              <span className="af-mono">{day(c?.last_activity_at)}</span>
            </PanelRow>
          </PanelSection>
        </Panel>
      </div>
    </>
  );
}
