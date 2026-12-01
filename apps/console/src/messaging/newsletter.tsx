import { renderNewsletter } from "@afluem/email";
import {
  Alert,
  AuthorShare,
  Avatar,
  Button,
  type Check,
  Checkbox,
  Checklist,
  CodeBlock,
  Device,
  Dialog,
  EmailPreview,
  EmptyState,
  Field,
  Input,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  RadioGroup,
  Segmented,
  Status,
  Tabs,
  useLink,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CloudOff, Copy, Send } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import {
  ApiError,
  api,
  type NewsletterCheck,
  type NewsletterDetail,
  type NewsletterStatus,
} from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { DOMAIN_STATUS, domainPath } from "../infrastructure/domains-model.ts";
import { MESSAGES_PATH } from "../infrastructure/messages-model.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { brandQuery, newsletterChecksQuery, newsletterQuery, templatesQuery } from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { contactsHref } from "./contacts-model.ts";
import { EmailEditor, EmailFrame, INK, SURFACE, useRenderedEmail } from "./email-body.tsx";
import {
  authorParts,
  defaultSendAt,
  emailProps,
  hhmm,
  localSendsOf,
  NEWSLETTER_STATUS,
  NEWSLETTERS_PATH,
  type NewsletterTab,
  newsletterPath,
  parseSendAt,
  type RecipientsSearch,
  toImprove,
  when,
  whenMs,
} from "./messaging-model.ts";
import { Recipients } from "./newsletter-recipients.tsx";
import { Report } from "./newsletter-report.tsx";

type When = "now" | "schedule";

const REVIEW_STATE = {
  waiting: { kind: "info", word: "Waiting" },
  approved: { kind: "ok", word: "Approved" },
  changes_requested: { kind: "warn", word: "Changes requested" },
} as const;

const fixed = (s: NewsletterStatus) => s === "scheduled" || s === "sent";

function statusLine(n: NewsletterDetail, tab: NewsletterTab) {
  const people = `${formatCount(n.gets)} people, ${n.topic}`;
  if (n.status === "sent")
    return `Sent ${when(n.send_at)} UTC to ${formatCount(n.recipients)} people, ${n.topic}`;
  if (n.status === "scheduled" && n.local_time)
    return `${when(n.send_at)} in each person's time zone, ${people}`;
  if (n.status === "scheduled") return `${when(n.send_at)} UTC, ${people}`;
  if (tab === "checks") return people;
  return `Saved ${hhmm(n.updated_at)}`;
}

function SendTest({ n }: { n: NewsletterDetail }) {
  const [open, setOpen] = useState(false);
  const [to, setTo] = useState(n.last_test?.to.join(", ") ?? "ana@example.com");
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const send = useMutation({
    mutationFn: () =>
      api.sendNewsletterTest(n.id, {
        to: to
          .split(",")
          .map((a) => a.trim())
          .filter(Boolean),
      }),
    onSuccess: async (test) => {
      setOpen(false);
      toast.add({ kind: "ok", title: `Test sent to ${test.to.join(", ")}` });
      await queryClient.invalidateQueries({ queryKey: ["newsletters"] });
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) send.reset();
      }}
    >
      <Dialog.Trigger render={<Button />}>
        <Send size={16} aria-hidden />
        Send test
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            send.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Send test</Dialog.Title>
            {send.isError ? (
              <Alert tone="fail" title="The test was not sent.">
                {send.error.message}
              </Alert>
            ) : null}
            <Field label="To" help="Up to 5 addresses, separated by commas">
              <Input
                ref={first}
                mono
                required
                value={to}
                onChange={(event) => setTo(event.currentTarget.value)}
              />
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={send.isPending}>
              Send test
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

function ChangeTemplate({ n }: { n: NewsletterDetail }) {
  const [open, setOpen] = useState(false);
  const [picked, setPicked] = useState(n.template.id);
  const templates = useQuery({ ...templatesQuery(), enabled: open });
  const queryClient = useQueryClient();
  const change = useMutation({
    mutationFn: () => api.updateNewsletter(n.id, { template: picked }),
    onSuccess: async () => {
      setOpen(false);
      await queryClient.invalidateQueries({ queryKey: ["newsletters"] });
    },
  });
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Trigger render={<Button size="sm" />}>Change</Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body className="af-form">
          <Dialog.Title>Change template</Dialog.Title>
          {change.isError ? (
            <Alert tone="fail" title="The template was not changed.">
              {change.error.message}
            </Alert>
          ) : null}
          <RadioGroup
            label="Template"
            value={picked}
            onValueChange={setPicked}
            options={(templates.data?.data ?? []).map((t) => ({
              value: t.id,
              label: t.name,
              hint: t.hint,
            }))}
          />
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Button variant="primary" loading={change.isPending} onClick={() => change.mutate()}>
            Change template
          </Button>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

function Content({ n }: { n: NewsletterDetail }) {
  const brand = useQuery(brandQuery());
  const link = useLink();
  const from = n.from_status ? DOMAIN_STATUS[n.from_status] : undefined;
  return (
    <div className="af-split">
      <EmailEditor n={n} brand={brand.data} />
      <Panel label="Newsletter settings">
        {n.status === "sent" ? (
          <PanelSection title="To">
            <PanelRow label="Topic">{n.topic}</PanelRow>
            <PanelRow label="Sent to">
              {link({
                href: newsletterPath(n.id, "recipients"),
                children: <span className="af-mono">{formatCount(n.recipients)}</span>,
              })}
            </PanelRow>
          </PanelSection>
        ) : (
          <PanelSection title="To">
            <PanelRow label="Subscribed" note={n.topic}>
              {link({
                href: contactsHref({ topic: n.topic }),
                children: <span className="af-mono">{formatCount(n.subscribers)}</span>,
              })}
            </PanelRow>
            <PanelRow label="Suppressed, left out">
              {link({
                href: contactsHref({ topic: n.topic, status: "suppressed" }),
                children: <span className="af-mono">{formatCount(n.suppressed)}</span>,
              })}
            </PanelRow>
            <PanelRow label="Outside the segment" note={n.segment}>
              <span className="af-mono">{formatCount(n.outside_segment)}</span>
            </PanelRow>
            <PanelRow label={<b className="af-strong">Gets it</b>}>
              <b className="af-mono">{formatCount(n.gets)}</b>
            </PanelRow>
          </PanelSection>
        )}
        <PanelSection title="From">
          <PanelRow label={<span className="af-mono">{n.from}</span>}>
            {from ? <Status status={from.kind}>{from.word}</Status> : null}
          </PanelRow>
        </PanelSection>
        <PanelSection title="Template">
          <PanelRow label={n.template.name}>
            {fixed(n.status) ? null : <ChangeTemplate n={n} />}
          </PanelRow>
        </PanelSection>
        <PanelSection title="Who wrote it">
          <AuthorShare parts={authorParts(n.blocks)} />
        </PanelSection>
      </Panel>
    </div>
  );
}

function CheckActionButton({
  n,
  check,
  onNavigate,
}: {
  n: NewsletterDetail;
  check: NewsletterCheck;
  onNavigate: (href: string) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const action = check.action;
  const run = useMutation({
    mutationFn: async () => {
      if (!action) return;
      if (action.kind === "add_domain") {
        const d = await api.addDomain(action.value);
        toast.add({ kind: "ok", title: `Added ${d.name}` });
        onNavigate(domainPath(d.id));
        return;
      }
      await api.updateNewsletter(n.id, { fallbacks: { [action.value]: "there" } });
      await queryClient.invalidateQueries({ queryKey: ["newsletters"] });
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: `${action?.label ?? "The action"} did not run.`,
        description: error.message,
      }),
  });
  if (!action || fixed(n.status)) return null;
  return (
    <Button size="sm" loading={run.isPending} onClick={() => run.mutate()}>
      {action.label}
    </Button>
  );
}

function LocalSends({
  first,
  last,
  zoneless,
  clock,
}: {
  first: { at: number; zone: string };
  last: { at: number; zone: string };
  zoneless: number;
  clock: string;
}) {
  return (
    <>
      <PanelRow label="First send" note={first.zone}>
        <span className="af-mono">{`${whenMs(first.at)} UTC`}</span>
      </PanelRow>
      <PanelRow label="Last send" note={last.zone}>
        <span className="af-mono">{`${whenMs(last.at)} UTC`}</span>
      </PanelRow>
      <PanelRow label="No time zone" note={`At ${clock} UTC`}>
        <span className="af-mono">{formatCount(zoneless)}</span>
      </PanelRow>
    </>
  );
}

function Checks({
  n,
  mode,
  at,
  atError,
  local,
  onModeChange,
  onAtChange,
  onLocalChange,
  onNavigate,
}: {
  n: NewsletterDetail;
  mode: When;
  at: string;
  atError?: string;
  local: boolean;
  onModeChange: (mode: When) => void;
  onAtChange: (at: string) => void;
  onLocalChange: (local: boolean) => void;
  onNavigate: (href: string) => void;
}) {
  const sendAt = mode === "schedule" && local ? parseSendAt(at) : null;
  const planned = sendAt ? localSendsOf(n, sendAt) : undefined;
  const scheduled =
    n.status === "scheduled" && n.local_time && n.send_at ? localSendsOf(n, n.send_at) : undefined;
  const checks = useQuery(newsletterChecksQuery(n.id));
  const c = checks.data;
  const groups = c
    ? toImprove(c.groups).map((g) => ({
        id: g.id,
        title: g.title,
        checks: g.checks.map(
          (check): Check => ({
            id: check.id,
            status: check.status,
            title: check.title,
            detail: check.detail,
            value: check.value,
            action: <CheckActionButton n={n} check={check} onNavigate={onNavigate} />,
          }),
        ),
      }))
    : [];
  const review = n.review;
  return (
    <div className="af-split">
      {checks.isError && !c ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The checks did not run."
          description={failure(checks.error)}
        />
      ) : (
        <Checklist
          label="Checks"
          aria-busy={!c || checks.isFetching}
          groups={groups}
          meta={c ? `Version ${c.version}, checked ${when(c.checked_at)} UTC` : "-"}
          action={
            <Button size="sm" loading={checks.isFetching} onClick={() => void checks.refetch()}>
              Run again
            </Button>
          }
        />
      )}
      <Panel label="Approval and sending">
        <PanelSection title="Approval">
          {review ? (
            <>
              <PanelRow
                label={
                  <span className="af-author">
                    <Avatar kind="person" name={review.reviewer} />
                    <b>{review.reviewer}</b> reviewer
                  </span>
                }
              >
                <Status status={REVIEW_STATE[review.state].kind}>
                  {REVIEW_STATE[review.state].word}
                </Status>
              </PanelRow>
              <PanelRow
                label={
                  <span className="af-author">
                    <Avatar kind="person" name={review.requested_by} />
                    <b>{review.requested_by}</b> {`requested, ${hhmm(review.requested_at)}`}
                  </span>
                }
              />
            </>
          ) : (
            <PanelRow label="Review">Not requested</PanelRow>
          )}
          {n.drafted_from ? (
            <PanelRow
              label={
                <span className="af-author">
                  <Avatar kind="agent" />
                  {`Agent drafted it from ${n.drafted_from}`}
                </span>
              }
            />
          ) : null}
        </PanelSection>
        {scheduled && n.send_at ? (
          <PanelSection title="When">
            <PanelRow label="Each person's time zone">
              <span className="af-mono">{when(n.send_at)}</span>
            </PanelRow>
            <LocalSends
              first={scheduled.first}
              last={scheduled.last}
              zoneless={n.without_time_zone}
              clock={hhmm(n.send_at)}
            />
          </PanelSection>
        ) : fixed(n.status) ? null : (
          <PanelSection title="When">
            <div className="af-form">
              <Segmented
                label="When"
                value={mode}
                onValueChange={onModeChange}
                options={[
                  { value: "now", label: "Send now" },
                  { value: "schedule", label: "Schedule" },
                ]}
              />
              {mode === "schedule" ? (
                <>
                  <Field
                    label={local ? "Date and time, local" : "Date and time, UTC"}
                    error={atError}
                  >
                    <Input
                      mono
                      value={at}
                      onChange={(event) => onAtChange(event.currentTarget.value)}
                    />
                  </Field>
                  <Checkbox
                    label="In each person's time zone"
                    checked={local}
                    onChange={(event) => onLocalChange(event.currentTarget.checked)}
                  />
                </>
              ) : null}
            </div>
          </PanelSection>
        )}
        <PanelSection title="Summary">
          <PanelRow label="Gets it">
            <b className="af-mono">{formatCount(n.gets)}</b>
          </PanelRow>
          {planned && sendAt ? (
            <LocalSends
              first={planned.first}
              last={planned.last}
              zoneless={n.without_time_zone}
              clock={hhmm(sendAt)}
            />
          ) : null}
          <PanelRow label="Topic">{n.topic}</PanelRow>
          <PanelRow label="From">
            <span className="af-mono">{n.from}</span>
          </PanelRow>
          <PanelRow label="IP pool">
            <span className="af-mono">{n.ip_pool}</span>
          </PanelRow>
        </PanelSection>
      </Panel>
    </div>
  );
}

function Body({ n, tab }: { n: NewsletterDetail; tab: NewsletterTab }) {
  const brand = useQuery(brandQuery());
  const email = useRenderedEmail(n, brand.data).data;
  if (tab === "preview") {
    return (
      <EmailPreview>
        <Device label="Desktop, 600 px" width={600} surface={SURFACE} ink={INK}>
          {email ? <EmailFrame html={email.html} title="The email on a desktop" /> : null}
        </Device>
        <Device label="Phone, 375 px" width={375} phone surface={SURFACE} ink={INK}>
          {email ? <EmailFrame html={email.html} title="The email on a phone" /> : null}
        </Device>
      </EmailPreview>
    );
  }
  if (tab === "plain-text") {
    return <CodeBlock title="Plain text" code={email?.text ?? ""} copy />;
  }
  return <CodeBlock title="HTML" code={email?.html ?? ""} copy />;
}

export interface NewsletterPageProps {
  id: string;
  tab: NewsletterTab;
  onNavigate: (href: string) => void;
  search?: RecipientsSearch;
  onSearchChange?: (next: RecipientsSearch) => void;
}

export function NewsletterPage({
  id,
  tab,
  onNavigate,
  search = {},
  onSearchChange = () => {},
}: NewsletterPageProps) {
  const newsletter = useQuery(newsletterQuery(id));
  const n = newsletter.data;
  const sent = n?.status === "sent";
  const checks = useQuery({ ...newsletterChecksQuery(id), enabled: Boolean(n) && !sent });
  const queryClient = useQueryClient();
  const toast = useToast();
  const [mode, setMode] = useState<When>("schedule");
  const [at, setAt] = useState(() => defaultSendAt(new Date()));
  const [local, setLocal] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["newsletters"] });

  const update = useMutation({
    mutationFn: (status: "draft" | "in_review") => api.updateNewsletter(id, { status }),
    onSuccess: (next) => {
      toast.add({
        kind: "ok",
        title: next.status === "in_review" ? "Review requested" : "Changes requested",
      });
      return refresh();
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: "The newsletter did not change.",
        description: error.message,
      }),
  });

  const sendAt = mode === "schedule" ? parseSendAt(at) : null;
  const atError = mode === "schedule" && !sendAt ? "Write it as 2026-12-02 09:00" : undefined;
  const approve = useMutation({
    mutationFn: async () => {
      if (!n) throw new Error("The newsletter did not load.");
      const brand = await queryClient.fetchQuery(brandQuery());
      const { html, text } = await renderNewsletter(emailProps(n, brand));
      return api.approveNewsletter(id, {
        ...(sendAt ? { send_at: sendAt, ...(local ? { local_time: true } : {}) } : {}),
        version: n.version,
        html,
        text,
      });
    },
    onSuccess: async (next) => {
      setConfirming(false);
      toast.add({
        kind: "ok",
        title:
          next.status === "sent"
            ? `Sent to ${formatCount(next.recipients)} people`
            : next.local_time
              ? `Scheduled for ${when(next.send_at)} in each person's time zone`
              : `Scheduled for ${when(next.send_at)} UTC`,
      });
      await refresh();
      onNavigate(newsletterPath(id, next.status === "sent" ? "report" : "content"));
    },
    onError: (error: Error) => {
      setConfirming(false);
      toast.add({
        kind: "fail",
        title: "The newsletter was not approved.",
        description: error.message,
      });
    },
  });

  const duplicate = useMutation({
    mutationFn: async (from: NewsletterDetail) => {
      const copy = await api.createNewsletter({ template: from.template.id, topic: from.topic });
      return api.updateNewsletter(copy.id, {
        name: `${from.name} (copy)`,
        subject: from.subject,
        preview_text: from.preview_text,
        blocks: from.blocks,
      });
    },
    onSuccess: async (copy) => {
      await refresh();
      onNavigate(newsletterPath(copy.id));
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: "The newsletter was not copied.",
        description: error.message,
      }),
  });

  useEffect(() => {
    document.title = `${n?.name ?? "Newsletter"} - afluem`;
  }, [n?.name]);

  if (newsletter.isError && !n) {
    const missing = newsletter.error instanceof ApiError && newsletter.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Newsletters" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            missing ? "This newsletter is not in this workspace." : "The newsletter did not load."
          }
          description={missing ? undefined : failure(newsletter.error)}
          action={
            <Button size="sm" render={<a href={NEWSLETTERS_PATH} />}>
              All newsletters
            </Button>
          }
        />
      </>
    );
  }

  const results = checks.data?.groups.flatMap((g) => g.checks.map((c) => c.status)) ?? [];
  const failed = results.includes("fail");
  const shown: NewsletterTab =
    sent && tab === "checks"
      ? "report"
      : !sent && (tab === "report" || tab === "recipients")
        ? "content"
        : tab;

  let actions: ReactNode = null;
  if (n && sent) {
    actions = (
      <>
        <Button loading={duplicate.isPending} onClick={() => duplicate.mutate(n)}>
          <Copy size={16} aria-hidden />
          Duplicate
        </Button>
        <Button render={<a href={`${MESSAGES_PATH}${stringifySearch({ newsletter: id })}`} />}>
          Messages
          <ArrowRight size={16} aria-hidden />
        </Button>
      </>
    );
  } else if (n && shown === "checks") {
    actions =
      n.status === "in_review" ? (
        <>
          <Button loading={update.isPending} onClick={() => update.mutate("draft")}>
            Request changes
          </Button>
          <Button
            variant="primary"
            disabled={failed || !checks.data || Boolean(atError)}
            loading={approve.isPending}
            onClick={() => (mode === "now" ? setConfirming(true) : approve.mutate())}
          >
            {mode === "now" ? "Approve and send" : "Approve and schedule"}
          </Button>
        </>
      ) : n.status === "draft" ? (
        <Button
          variant="primary"
          loading={update.isPending}
          onClick={() => update.mutate("in_review")}
        >
          Request review
        </Button>
      ) : null;
  } else if (n) {
    actions = (
      <>
        {fixed(n.status) ? null : <SendTest n={n} />}
        <Button render={<a href={newsletterPath(id, "preview")} />}>Preview</Button>
        {fixed(n.status) ? null : (
          <Button variant="primary" render={<a href={newsletterPath(id, "checks")} />}>
            Review
          </Button>
        )}
      </>
    );
  }

  const toImproveCount = results.filter((s) => s !== "ok").length;
  const tabs = sent
    ? [
        { id: "report", label: "Report", href: newsletterPath(id, "report") },
        { id: "recipients", label: "Recipients", href: newsletterPath(id, "recipients") },
        { id: "content", label: "Content", href: newsletterPath(id) },
      ]
    : [
        { id: "content", label: "Content", href: newsletterPath(id) },
        {
          id: "checks",
          label: "Checks",
          href: newsletterPath(id, "checks"),
          count: toImproveCount,
        },
      ];

  return (
    <>
      <PageHeader
        crumbs="Newsletters"
        title={n?.name ?? "-"}
        description={
          n ? (
            <>
              {statusLine(n, shown)}{" "}
              <Status status={NEWSLETTER_STATUS[n.status].kind}>
                {NEWSLETTER_STATUS[n.status].word}
              </Status>
            </>
          ) : undefined
        }
        actions={actions}
      />
      <Tabs
        label="Newsletter"
        current={shown}
        tabs={[
          ...tabs,
          { id: "preview", label: "Preview", href: newsletterPath(id, "preview") },
          { id: "plain-text", label: "Plain text", href: newsletterPath(id, "plain-text") },
          { id: "html", label: "HTML", href: newsletterPath(id, "html") },
        ]}
      />
      {!n ? (
        <div aria-busy="true" className="af-split" />
      ) : shown === "content" ? (
        <Content n={n} />
      ) : shown === "checks" ? (
        <Checks
          n={n}
          mode={mode}
          at={at}
          atError={atError}
          local={local}
          onModeChange={setMode}
          onAtChange={setAt}
          onLocalChange={setLocal}
          onNavigate={onNavigate}
        />
      ) : shown === "report" ? (
        <Report id={id} />
      ) : shown === "recipients" ? (
        <Recipients id={id} search={search} onSearchChange={onSearchChange} />
      ) : (
        <Body n={n} tab={shown} />
      )}
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Popup>
          <Dialog.Body className="af-form">
            <Dialog.Title>{`Send to ${n ? formatCount(n.gets) : "-"} people now?`}</Dialog.Title>
            <Dialog.Description>Sending cannot be undone.</Dialog.Description>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" loading={approve.isPending} onClick={() => approve.mutate()}>
              Send now
            </Button>
          </Dialog.Footer>
        </Dialog.Popup>
      </Dialog.Root>
    </>
  );
}
