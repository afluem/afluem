import {
  Alert,
  Attention,
  Button,
  Card,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  KeyValue,
  Metric,
  Metrics,
  PageHeader,
  Progress,
  Status,
  Timeline,
  type TimelineItem,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CircleX, Clock, CloudOff, RefreshCw, Send } from "lucide-react";
import { useState } from "react";
import { ApiError, api, type IpDetail } from "../api/index.ts";
import { findingsQuery, ipQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { MoveIp, PauseIp, ResumeIp } from "./ip-actions.tsx";
import { IPS_PATH, ipState } from "./ips.tsx";
import { listHref, stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";

type ProviderRow = IpDetail["providers"][number];
type WarmupDay = NonNullable<IpDetail["warmup_days"]>[number];
type Blocklist = IpDetail["blocklists"][number];
type Step = NonNullable<IpDetail["provisioning"]>[number];

const STEP: Record<Step["step"], string> = {
  allocate: "Allocate address",
  reverse_dns: "Set reverse DNS",
  spf: "Add to SPF",
  blocklists: "Check blocklists",
  warmup: "Start warm-up",
};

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
  time: s.finished_at ? s.finished_at.slice(11, 19) : undefined,
});

const total = (r: ProviderRow) => r.delivered + r.deferred + r.returned;
const share = (n: number, of: number) => (of === 0 ? "-" : `${formatPercent(n / of)}%`);

const PROVIDER_COLUMNS: Column<ProviderRow>[] = [
  { id: "provider", header: "Provider", cell: (r) => r.provider.label },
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

const BLOCKLIST_COLUMNS: Column<Blocklist>[] = [
  { id: "zone", header: "Zone", mono: true, cell: (b) => b.zone },
  {
    id: "listed",
    header: "Status",
    width: 120,
    cell: (b) =>
      b.listed ? <Status status="fail">Listed</Status> : <Status status="ok">Not listed</Status>,
  },
  {
    id: "checked",
    header: "Checked, UTC",
    width: 150,
    align: "end",
    mono: true,
    cell: (b) => stamp(b.checked_at),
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
            {`Afluem releases this Elastic IP to Amazon EC2 and allocates another in ${d.pool.name}. The address does not come back. Replace works only until its reverse DNS is requested.`}
          </Dialog.Description>
          {replace.isError ? (
            <Alert tone="fail" title="The address was not replaced.">
              {replace.error.message}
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

/** One sending address: its DNS, warm-up, what each provider did with its mail, and the blocklists. */
export function IpPage({
  address,
  onReplaced,
}: {
  address: string;
  onReplaced?: (address: string) => void;
}) {
  const ip = useQuery(ipQuery(address));
  const findings = useQuery(findingsQuery());
  const d = ip.data;
  const notes = (findings.data?.data ?? []).filter(
    (f) => f.subject.type === "ip" && f.subject.name === address,
  );
  const rows = d?.providers ?? [];
  const all = rows.reduce((n, r) => n + total(r), 0);
  const sum = (k: "delivered" | "deferred" | "returned") => rows.reduce((n, r) => n + r[k], 0);
  const state = d ? ipState(d) : undefined;

  useTitle(`${address}`);

  if (ip.isError && !d) {
    const notFound = ip.error instanceof ApiError && ip.error.status === 404;
    return (
      <>
        <PageHeader crumbs="IPs and pools" title={address} mono />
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

  return (
    <>
      <PageHeader
        crumbs="IPs and pools"
        title={address}
        mono
        actions={
          <>
            {d && replaceable(d) ? <ReplaceIp d={d} onReplaced={onReplaced} /> : null}
            {d ? <MoveIp ip={d} pool={d.pool.id} /> : null}
            {d ? d.paused ? <ResumeIp ip={d} /> : <PauseIp ip={d} /> : null}
            <Button render={<a href={listHref({ window: "24h", ip: [address] })} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
          </>
        }
      />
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
      <Metrics aria-busy={ip.isPending}>
        <Metric
          icon={<Send size={16} aria-hidden />}
          label="Sent, 24h"
          value={formatCount(d?.sent_24h)}
          detail={<>&nbsp;</>}
        />
        <Metric
          icon={<CircleCheck size={16} aria-hidden />}
          label="Delivered"
          value={d && all ? formatPercent(sum("delivered") / all) : "-"}
          unit={d && all ? "%" : undefined}
          detail={<>&nbsp;</>}
        />
        <Metric
          icon={<Clock size={16} aria-hidden />}
          label="Deferred"
          value={
            d && all && d.deferred_rate_24h !== undefined ? formatPercent(d.deferred_rate_24h) : "-"
          }
          unit={d && all && d.deferred_rate_24h !== undefined ? "%" : undefined}
          detail="of attempts"
        />
        <Metric
          icon={<CircleX size={16} aria-hidden />}
          label="Returned"
          value={d && all ? formatPercent(sum("returned") / all) : "-"}
          unit={d && all ? "%" : undefined}
          detail={<>&nbsp;</>}
        />
      </Metrics>
      {d?.provisioning ? (
        <Card
          className="af-paper"
          title="Provisioning"
          aside={<Status status="info">Provisioning</Status>}
        >
          <Timeline items={d.provisioning.map((step) => stepItem(step, d))} />
        </Card>
      ) : null}
      <div className="af-columns">
        <Card
          title="Address"
          aside={state ? <Status status={state.kind}>{state.word}</Status> : undefined}
          padded
        >
          <KeyValue
            wide
            items={[
              { label: "Pool", value: d?.pool.name ?? "-", mono: true },
              { label: "PTR", value: d?.ptr ?? "None", mono: true },
              { label: "HELO", value: d?.helo ?? "-", mono: true },
              ...(d?.paused
                ? [
                    {
                      label: "Paused",
                      value: `${stamp(d.paused.at)} UTC${d.paused.reason ? `, ${d.paused.reason}` : ""}`,
                    },
                  ]
                : []),
              {
                label: "Managed by",
                value:
                  d?.managed_by === "external"
                    ? "Adopted, released only by its owner"
                    : d
                      ? "Afluem"
                      : "-",
              },
            ]}
          />
        </Card>
        <Card title="Blocklists">
          <DataTable
            bare
            label={`Blocklists for ${address}`}
            columns={BLOCKLIST_COLUMNS}
            rows={d?.blocklists ?? []}
            rowKey={(b) => b.zone}
            {...(d ? {} : placeholder(BLOCKLIST_COLUMNS, 3))}
            empty={
              d ? (
                <EmptyState icon={<Clock size={16} aria-hidden />} title="Not checked yet." />
              ) : undefined
            }
          />
        </Card>
      </div>
      {d?.warmup && d.warmup_days ? (
        <Card title="Warm-up" aside={<p>{`Day ${d.warmup.day} of ${d.warmup.days}`}</p>}>
          <div className="af-stack px-4 pt-4">
            <Progress label="Warm-up" value={d.warmup.day} max={d.warmup.days} />
          </div>
          <DataTable
            bare
            label={`Warm-up of ${address} by day`}
            columns={DAY_COLUMNS}
            rows={d.warmup_days}
            rowKey={(day) => day.date}
          />
        </Card>
      ) : null}
      <Card title="By provider" aside={<p>Last 24 hours</p>}>
        <DataTable
          bare
          label={`Mail from ${address} by provider`}
          columns={PROVIDER_COLUMNS}
          rows={rows}
          rowKey={(r) => r.provider.id}
          {...(d ? {} : placeholder(PROVIDER_COLUMNS, 5))}
          empty={
            d ? (
              <EmptyState icon={<Send size={16} aria-hidden />} title="Nothing sent in 24 hours." />
            ) : undefined
          }
        />
      </Card>
    </>
  );
}
