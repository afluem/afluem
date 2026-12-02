import {
  Alert,
  Button,
  Card,
  DnsRecord,
  EmptyState,
  Metric,
  Metrics,
  PageHeader,
  Receipt,
  type ReceiptLine,
  Toolbar,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CircleX, CloudOff, RefreshCw, Send } from "lucide-react";
import { ApiError, api, type DomainDetail } from "../api/index.ts";
import { domainQuery, domainsQuery, metricsQuery } from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { dmarcHref } from "./dmarc-model.ts";
import { RECORD_LABEL, RECORD_WORD } from "./domains-model.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount, formatPercent, metricPath, value } from "./metric-model.ts";

const time = (iso?: string) => (iso ? `${iso.slice(11, 19)} UTC` : "");

function checkLines(d: DomainDetail): ReceiptLine[] {
  return (d.last_check?.queries ?? []).flatMap((q) => {
    const r = d.dns_records.find((x) => x.kind === q.kind);
    const label = RECORD_LABEL[q.kind];
    const note =
      r?.state === "verified"
        ? { text: `${label} matches`, tone: "ok" as const }
        : r?.state === "missing"
          ? {
              text: `${label} missing`,
              tone: r.severity === "fail" ? ("fail" as const) : ("warn" as const),
            }
          : { text: `expected ${r?.expected ?? ""}`, tone: "fail" as const };
    return [
      { from: "C" as const, text: q.question },
      { from: "S" as const, text: q.answer, ms: q.ms, notes: [note] },
    ];
  });
}

/** One sending domain: the records to publish, what DNS returned, and the mail it sent. */
export function DomainPage({ id }: { id: string }) {
  const queryClient = useQueryClient();
  const domain = useQuery(domainQuery(id));
  const d = domain.data;
  const filter = d ? { sending_domain: [d.name] } : undefined;
  const stats = useQuery({
    ...metricsQuery(
      { window: "24h", metrics: ["sent", "delivered_rate", "returned_rate"], ...filter },
      true,
    ),
    enabled: Boolean(d),
  });
  const check = useMutation({
    mutationFn: () => api.checkDomain(id),
    onSuccess: (next) => {
      queryClient.setQueryData(domainQuery(id).queryKey, next);
      void queryClient.invalidateQueries({ queryKey: domainsQuery().queryKey });
    },
  });

  useTitle(`${d?.name ?? "Domain"}`);

  if (domain.isError && !d) {
    const missing = domain.error instanceof ApiError && domain.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Domains" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={missing ? "This domain is not on this instance." : "The domain did not load."}
          description={missing ? undefined : failure(domain.error)}
          action={
            <Button size="sm" render={<a href="/infrastructure/domains" />}>
              All domains
            </Button>
          }
        />
      </>
    );
  }

  const t = stats.data?.totals;
  const range = stringifySearch({ window: "24h", sending_domain: d?.name });
  return (
    <>
      <PageHeader
        crumbs="Domains"
        title={d?.name ?? "-"}
        mono
        actions={
          <>
            {d ? (
              <span className="af-mono af-muted">
                {d.checked_at ? `Checked ${time(d.checked_at)}` : "Not checked yet"}
              </span>
            ) : null}
            <Button render={<a href={dmarcHref({ domain: id })} />}>
              DMARC
              <ArrowRight size={16} aria-hidden />
            </Button>
            <Button render={<a href={`${MESSAGES_PATH}${range}`} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
            <Button
              variant="primary"
              loading={check.isPending}
              onClick={() => check.mutate()}
              disabled={!d}
            >
              <RefreshCw size={16} aria-hidden />
              Check DNS now
            </Button>
          </>
        }
      />
      {check.isError ? (
        <Alert tone="fail" title="The check did not run.">
          {check.error.message}
        </Alert>
      ) : null}
      <Metrics aria-busy={!stats.data}>
        <Metric
          href={`${metricPath("sent")}${range}`}
          icon={<Send size={16} aria-hidden />}
          label="Sent, 24h"
          value={formatCount(value(t, "sent"))}
        />
        <Metric
          href={`${metricPath("delivered")}${range}`}
          icon={<CircleCheck size={16} aria-hidden />}
          label="Delivered"
          value={formatPercent(value(t, "delivered_rate"))}
          unit={value(t, "delivered_rate") === null ? undefined : "%"}
        />
        <Metric
          href={`${metricPath("returned")}${range}`}
          icon={<CircleX size={16} aria-hidden />}
          label="Returned"
          value={formatPercent(value(t, "returned_rate"))}
          unit={value(t, "returned_rate") === null ? undefined : "%"}
        />
      </Metrics>
      <Card title="Records" aria-busy={!d || check.isPending}>
        {(d?.dns_records ?? []).map((r) => (
          <DnsRecord
            key={r.kind}
            name={RECORD_LABEL[r.kind]}
            host={`${r.type} ${r.host}`}
            expected={r.expected}
            found={r.state === "missing" ? "No record" : r.found}
            status={r.state === "pending" ? "info" : r.severity}
            word={RECORD_WORD[r.state]}
          />
        ))}
      </Card>
      {d?.last_check ? (
        <section className="af-stack" aria-labelledby="check-heading">
          <Toolbar>
            <h2 id="check-heading">Last check</h2>
          </Toolbar>
          <Receipt
            title="DNS check"
            target={`resolver ${d.last_check.resolver}`}
            lines={checkLines(d)}
          />
        </section>
      ) : null}
    </>
  );
}
