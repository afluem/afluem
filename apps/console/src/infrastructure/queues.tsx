import {
  AgeMatrix,
  Attention,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  ShareBar,
  useLink,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, Clock, CloudOff, Hourglass, Layers, Send } from "lucide-react";
import { useEffect } from "react";
import type { QueueProviderRow } from "../api/index.ts";
import { findingsQuery, queueQuery } from "../queries.ts";
import { failure } from "./copy.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge } from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";

export const QUEUES_PATH = "/infrastructure/queues";

export const queuePath = (provider: string) => `${QUEUES_PATH}/${provider}`;

const LIMIT_COLUMNS: Column<QueueProviderRow>[] = [
  {
    id: "provider",
    header: "Provider",
    width: 180,
    cell: (r) =>
      r.paused_at ? (
        <>
          {r.provider.label} <span className="af-muted">paused</span>
        </>
      ) : (
        r.provider.label
      ),
  },
  {
    id: "share",
    header: "Rate",
    cell: (r) => {
      const share = r.rate_per_minute / (r.limit_per_minute ?? 1);
      return (
        <ShareBar value={share} tone={share > 0.85 ? "warn" : "neutral"}>
          {`${Math.round(share * 100)}%`}
        </ShareBar>
      );
    },
  },
  {
    id: "rate",
    header: "Per minute",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => r.rate_per_minute.toFixed(1),
  },
  {
    id: "limit",
    header: "Limit",
    width: 90,
    align: "end",
    mono: true,
    cell: (r) => r.limit_per_minute,
  },
];

const time = (iso: string) => iso.slice(11, 19);

/** What waits in the queue now: how much, how old, where, and how fast it may go out. */
export function Queues() {
  const queue = useQuery(queueQuery({}));
  const findings = useQuery(findingsQuery());
  const q = queue.data;
  const link = useLink();
  const providerFindings = (findings.data?.data ?? []).filter((f) => f.subject.type === "provider");
  const waiting = (q?.providers ?? []).filter((row) => row.total > 0);
  const limited = (q?.providers ?? []).filter((row) => row.limit_per_minute !== undefined);

  useEffect(() => {
    document.title = "Queues - afluem";
  }, []);

  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="Queues"
      actions={
        <>
          {q ? <LiveState state={queue.error ? "stale" : "live"} at={time(q.as_of)} /> : null}
          <Button render={<a href={`${MESSAGES_PATH}?window=7d&status=deferred`} />}>
            Messages
            <ArrowRight size={16} aria-hidden />
          </Button>
        </>
      }
    />
  );

  if (queue.isError && !q) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Queues did not load."
          description={failure(queue.error)}
        />
      </>
    );
  }

  return (
    <>
      {header}
      {providerFindings.length > 0 ? (
        <Attention
          items={providerFindings.map((f) => ({
            id: f.id,
            tone: f.severity,
            title: f.title,
            detail: f.detail,
          }))}
        />
      ) : null}
      <Metrics aria-busy={queue.isPending}>
        <Metric
          icon={<Layers size={16} aria-hidden />}
          label="In queue"
          value={formatCount(q?.total)}
          detail={q ? `${waiting.length} providers` : <>&nbsp;</>}
        />
        <Metric
          icon={<Clock size={16} aria-hidden />}
          label="Oldest"
          value={q && q.oldest_seconds > 0 ? formatAge(q.oldest_seconds) : "-"}
          detail={<>&nbsp;</>}
        />
        <Metric
          icon={<Send size={16} aria-hidden />}
          label="Not attempted yet"
          value={formatCount(q?.never_attempted)}
          detail={q ? `${formatCount(q.retrying)} retrying` : <>&nbsp;</>}
        />
        <Metric
          icon={<Hourglass size={16} aria-hidden />}
          label="Expire within 24h"
          value={formatCount(q?.expiring_24h)}
          detail="then returned as 5.4.7"
        />
      </Metrics>
      <Card title="Age by provider" aside={<p>Now</p>}>
        {q && q.total === 0 ? (
          <EmptyState icon={<CircleCheck size={16} aria-hidden />} title="Nothing is waiting." />
        ) : (
          <AgeMatrix
            label="Messages in queue by provider and age"
            rowHeader="Provider"
            columns={(q?.age_buckets ?? []).map((b) => b.label)}
            rows={waiting.map((row) => ({
              id: row.provider.id,
              label: link({
                href: queuePath(row.provider.id),
                children: row.paused_at ? `${row.provider.label}, paused` : row.provider.label,
              }),
              values: row.counts,
            }))}
            total
          />
        )}
      </Card>
      <Card title="Rate against provider limit" aside={<p>Last 10 minutes</p>}>
        <DataTable
          bare
          label="Sending rate against provider limit"
          columns={LIMIT_COLUMNS}
          rows={limited}
          rowKey={(r) => r.provider.id}
          rowHref={(r) => queuePath(r.provider.id)}
          {...(q ? {} : placeholder(LIMIT_COLUMNS, 4))}
        />
      </Card>
    </>
  );
}
