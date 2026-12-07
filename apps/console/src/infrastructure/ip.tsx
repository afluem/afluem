import {
  Alert,
  Attention,
  Button,
  type Column,
  DataTable,
  Dialog,
  DisclosureList,
  EmptyState,
  KeyValue,
  Metric,
  Metrics,
  PageHeader,
  Progress,
  Section,
  Status,
  Timeline,
  type TimelineItem,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Clock, CloudOff, RefreshCw, Send } from "lucide-react";
import { useState } from "react";
import { ApiError, api, type IpDetail } from "../api/index.ts";
import { findingsQuery, ipQuery, nodesQuery, useAdmin } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { MoveIp, PauseIp, ResumeIp } from "./ip-actions.tsx";
import { IpStatus } from "./ips.tsx";
import { IPS_PATH, nodeOf, STEP, warmupEnds } from "./ips-model.ts";
import { listHref, stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import { when } from "./when.tsx";

type MailboxRow = IpDetail["mailboxes"][number];
type WarmupDay = NonNullable<IpDetail["warmup_days"]>[number];
type Step = NonNullable<IpDetail["provisioning"]>[number];

const stepDetail = (s: Step, d: IpDetail) => {
  if (s.state === "running") return s.detail;
  if (s.state !== "done") return undefined;
  if (s.step === "allocate") return d.address;
  if (s.step === "reverse_dns") return `PTR ${d.ptr ?? "-"}`;
  if (s.step === "spf") return `ip4:${d.address} in the SPF record`;
  if (s.step === "blocklists") return "Not listed";
  return d.warmup
    ? `Day ${d.warmup.day} of ${d.warmup.days}, ${d.warmup.daily_limit.toLocaleString("en-US")} a day`
    : "Started";
};

const stepItem = (s: Step, d: IpDetail): TimelineItem => ({
  id: s.step,
  status: s.state === "done" ? "ok" : s.state === "running" ? "waiting" : "pending",
  title: STEP[s.step],
  detail: stepDetail(s, d),
  time: s.finished_at ? when(s.finished_at, s.finished_at.slice(11, 19)) : undefined,
});

const total = (r: MailboxRow) => r.delivered + r.deferred + r.returned;
const share = (n: number, of: number) => (of === 0 ? "-" : `${formatPercent(n / of)}%`);

const MAILBOX_COLUMNS: Column<MailboxRow>[] = [
  { id: "mailbox", header: "Mailbox", cell: (r) => r.mailbox.label },
  {
    id: "sent",
    header: "Sent",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => formatCount(total(r)),
  },
  {
    id: "delivered",
    header: "Delivered",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => share(r.delivered, total(r)),
  },
  {
    id: "deferred",
    header: "Deferred",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => share(r.deferred, total(r)),
  },
  {
    id: "returned",
    header: "Returned",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => share(r.returned, total(r)),
  },
];

const DAY_COLUMNS: Column<WarmupDay>[] = [
  { id: "day", header: "Day", width: 70, mono: true, cell: (d) => d.day },
  { id: "date", header: "Date", width: 130, mono: true, cell: (d) => d.date },
  {
    id: "limit",
    header: "Limit",
    align: "end",
    mono: true,
    cell: (d) => formatCount(d.daily_limit),
  },
  {
    id: "sent",
    header: "Sent",
    width: 110,
    align: "end",
    mono: true,
    cell: (d) => formatCount(d.sent),
  },
];

const BLOCKLIST_COLUMNS: Column<IpDetail["blocklists"][number]>[] = [
  { id: "zone", header: "Zone", mono: true, cell: (b) => b.zone },
  {
    id: "listed",
    header: "Status",
    width: 140,
    cell: (b) =>
      b.listed ? <Status status="fail">Listed</Status> : <Status status="ok">Not listed</Status>,
  },
];

/** Whether the instance can still give the address back: it allocated it and its reverse DNS was not requested. */
export const replaceable = (d: IpDetail) =>
  d.managed_by !== "external" &&
  (d.provisioning?.some((s) => s.step === "reverse_dns" && s.state !== "done") ?? false);

/** Replace: releases the address and allocates another in its pool, after confirming. */
function ReplaceIp({ d, onReplaced }: { d: IpDetail; onReplaced?: (address: string) => void }) {
  const [open, setOpen] = useState(false);
  const toast = useToast();
  const queryClient = useQueryClient();
  const replace = useMutation({
    mutationFn: () => api.replaceIp(d.address),
    onSuccess: async (ip) => {
      setOpen(false);
      toast.add({ kind: "ok", title: `Replaced ${d.address} with ${ip.address}` });
      await queryClient.invalidateQueries({ queryKey: ["ip-pools"] });
      onReplaced?.(ip.address);
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) replace.reset();
      }}
    >
      <Dialog.Trigger render={<Button />}>
        <RefreshCw size={16} aria-hidden />
        Replace
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body className="af-form">
          <Dialog.Title>{`Replace ${d.address}?`}</Dialog.Title>
          <Dialog.Description>
            {`Afluem releases this Elastic IP to Amazon EC2 and allocates another in ${d.ip_pool}. The address does not come back. Replace works only until its reverse DNS is requested.`}
          </Dialog.Description>
          {replace.isError ? (
            <Alert tone="fail" title="The address was not replaced.">
              {errorText(replace.error)}
            </Alert>
          ) : null}
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Button variant="danger" loading={replace.isPending} onClick={() => replace.mutate()}>
            Replace address
          </Button>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

/** The state of the reverse DNS: whether the PTR of the address returns its HELO name. */
function ptrStatus(d: IpDetail) {
  if (d.ptr_state === "matches") return <Status status="ok">Matches</Status>;
  if (d.state === "provisioning")
    return (
      <Status status="info" icon={<Clock size={14} aria-hidden />}>
        Waiting
      </Status>
    );
  return <Status status="warn">{d.ptr_state === "missing" ? "Missing" : "Mismatch"}</Status>;
}

function blocklistStatus(d: IpDetail) {
  const listed = d.blocklists.filter((b) => b.listed).length;
  if (d.blocklists.length === 0)
    return (
      <Status status="unknown" icon={<Clock size={14} aria-hidden />}>
        Not checked
      </Status>
    );
  return listed > 0 ? (
    <Status status="fail">{`Listed on ${listed}`}</Status>
  ) : (
    <Status status="ok">Not listed</Status>
  );
}

/** What an IP's page reads, then what its actions write. */
export const ipRequests = (address: string, d?: IpDetail) => {
  const at = `/v1/ips/${segment(address)}`;
  return [
    read(at),
    read("/v1/findings"),
    read("/v1/nodes"),
    ...(d && d.state !== "provisioning"
      ? [write("POST", `${at}/${d.paused_at ? "resume" : "pause"}`)]
      : []),
    write("POST", `${at}/move`),
    ...(d && replaceable(d) ? [write("POST", `${at}/replace`)] : []),
  ];
};

/** One sending address: its warm-up, its reputation and DNS, and what each mailbox did with its mail. */
export function IpPage({
  address,
  onReplaced,
}: {
  address: string;
  onReplaced?: (address: string) => void;
}) {
  const ip = useQuery(ipQuery(address));
  const findings = useQuery(findingsQuery());
  const nodes = useQuery(nodesQuery());
  const admin = useAdmin();
  const d = ip.data;
  const node = d ? nodeOf(d, nodes.data?.data) : undefined;
  const notes = (findings.data?.data ?? []).filter(
    (f) => f.subject.type === "ip" && f.subject.name === address,
  );
  const rows = d?.mailboxes ?? [];
  const all = rows.reduce((n, r) => n + total(r), 0);
  const sum = (k: "delivered" | "deferred" | "returned") => rows.reduce((n, r) => n + r[k], 0);
  const back = { label: "IPs and pools", href: IPS_PATH };
  const ends = d ? warmupEnds(d) : undefined;
  const today = d?.warmup_days?.at(-1);
  const rate = (n: number) => (d && all ? formatPercent(n / all) : "-");
  const unit = d && all ? "%" : undefined;

  useTitle(`${address}`);

  if (ip.isError && !d) {
    const notFound = ip.error instanceof ApiError && ip.error.status === 404;
    return (
      <>
        <PageHeader
          back={back}
          title={address}
          mono
          actions={<ApiRequestButton requests={ipRequests(address)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This IP is not on this instance." : "The IP did not load."}
          description={notFound ? undefined : failure(ip.error)}
          action={
            <Button size="sm" render={<a href={IPS_PATH} />}>
              All IPs
            </Button>
          }
        />
      </>
    );
  }

  const provisioning = d?.state === "provisioning";
  const checked = d?.blocklists[0]?.checked_at;

  return (
    <>
      <PageHeader
        back={back}
        title={address}
        mono
        sticky
        status={d ? <IpStatus ip={d} /> : null}
        description={
          d
            ? `In pool ${d.ip_pool}, ${d.node ? `on node ${d.node}` : "on no node yet"}, ${
                d.managed_by === "external"
                  ? "adopted, released only by its owner"
                  : "allocated by Afluem"
              }`
            : "\u00a0"
        }
        actions={
          <>
            <ApiRequestButton requests={ipRequests(address, d)} />
            {admin && d && replaceable(d) ? <ReplaceIp d={d} onReplaced={onReplaced} /> : null}
            {admin && d ? <MoveIp ip={d} pool={d.ip_pool} /> : null}
            {admin && d && !provisioning ? (
              d.paused_at ? (
                <ResumeIp ip={d} />
              ) : (
                <PauseIp ip={d} />
              )
            ) : null}
            <Button render={<a href={listHref({ window: "24h", ip: [address] })} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
          </>
        }
      />
      {d && node?.kind === "fail" ? (
        <Alert tone="warn" title={`${address} sends nothing while its node is stopped.`}>
          {`Node ${node.word}. Start it again, or start another delivery node on its network interface.`}
        </Alert>
      ) : null}
      {d?.paused_at ? (
        <Alert tone="info" title={`${address} sends nothing until it is resumed.`}>
          {`Paused ${stamp(d.paused_at)} UTC${d.pause_reason ? `, ${d.pause_reason}` : ""}`}
        </Alert>
      ) : null}
      {notes.length > 0 ? (
        <Attention
          items={notes.map((f) => ({
            id: f.id,
            tone: f.severity,
            title: f.title,
            detail: f.detail,
          }))}
        />
      ) : null}
      {provisioning && d?.provisioning ? (
        <Section
          title="Provisioning"
          description="Afluem prepares the address before it sends. Replace works until reverse DNS is requested."
        >
          <Timeline items={d.provisioning.map((step) => stepItem(step, d))} />
        </Section>
      ) : (
        <Metrics aria-busy={ip.isPending}>
          <Metric label="Sent, 24h" value={formatCount(d?.sent_24h)} />
          <Metric label="Delivered" value={rate(sum("delivered"))} unit={unit} />
          <Metric
            label="Deferred, of attempts"
            value={
              d && all && d.deferred_rate_24h !== undefined
                ? formatPercent(d.deferred_rate_24h)
                : "-"
            }
            unit={d && all && d.deferred_rate_24h !== undefined ? "%" : undefined}
          />
          <Metric label="Returned" value={rate(sum("returned"))} unit={unit} />
        </Metrics>
      )}
      {d?.warmup && d.warmup_days ? (
        <Section
          title="Warm-up"
          description="A new address sends a little more each day, so receivers learn to trust it."
          aside={`Day ${d.warmup.day} of ${d.warmup.days}`}
        >
          <Progress label="Warm-up" value={d.warmup.day} max={d.warmup.days} />
          <KeyValue
            wide
            items={[
              {
                label: "Today",
                value: `${formatCount(today?.sent ?? d.sent_24h)} of ${formatCount(d.warmup.daily_limit)}`,
                mono: true,
              },
              ...(ends ? [{ label: "Ends", value: ends, mono: true }] : []),
            ]}
          />
          <DisclosureList
            items={[
              {
                id: "days",
                title: `Last ${d.warmup_days.length} ${d.warmup_days.length === 1 ? "day" : "days"}`,
                detail: "What it sent against each day's limit",
                children: (
                  <DataTable
                    bare
                    label={`Warm-up of ${address} by day`}
                    columns={DAY_COLUMNS}
                    rows={d.warmup_days}
                    rowKey={(day) => day.date}
                  />
                ),
              },
            ]}
          />
        </Section>
      ) : null}
      {d ? (
        <Section
          title="Reputation and DNS"
          description="Receivers check these before they trust mail from the address."
        >
          <DisclosureList
            items={[
              {
                id: "blocklists",
                title: "Blocklists",
                detail: checked
                  ? `${d.blocklists.length} lists, checked ${stamp(checked).slice(6, 11)} UTC`
                  : "Checked during provisioning",
                end: blocklistStatus(d),
                defaultOpen: d.blocklists.some((b) => b.listed),
                children: (
                  <DataTable
                    bare
                    label={`Blocklists for ${address}`}
                    columns={BLOCKLIST_COLUMNS}
                    rows={d.blocklists}
                    rowKey={(b) => b.zone}
                  />
                ),
              },
              {
                id: "ptr",
                title: "Reverse DNS and HELO",
                detail: "The PTR of the address must return its HELO name",
                end: ptrStatus(d),
                defaultOpen: d.ptr_state !== "matches" && !provisioning,
                children: (
                  <KeyValue
                    wide
                    items={[
                      {
                        label: "PTR",
                        value: d.ptr ?? "Nothing for this address",
                        mono: Boolean(d.ptr),
                        copy: Boolean(d.ptr),
                      },
                      { label: "HELO", value: d.helo, mono: true, copy: true },
                      ...(d.ptr_state === "matches" || provisioning
                        ? []
                        : [{ label: "Set PTR to", value: d.helo, mono: true, copy: true }]),
                    ]}
                  />
                ),
              },
            ]}
          />
        </Section>
      ) : null}
      {provisioning ? null : (
        <Section
          title="By mailbox"
          description="What each mailbox did with mail from this address in the last 24 hours."
        >
          <DataTable
            label={`Mail from ${address} by mailbox`}
            columns={MAILBOX_COLUMNS}
            rows={rows}
            rowKey={(r) => r.mailbox.id}
            {...(d ? {} : placeholder(MAILBOX_COLUMNS, 5))}
            empty={
              d ? (
                <EmptyState
                  icon={<Send size={16} aria-hidden />}
                  title="Nothing sent in 24 hours."
                />
              ) : undefined
            }
          />
        </Section>
      )}
    </>
  );
}
