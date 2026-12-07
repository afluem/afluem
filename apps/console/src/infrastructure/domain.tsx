import {
  Alert,
  Button,
  DisclosureList,
  EmptyState,
  KeyValue,
  Metric,
  Metrics,
  PageHeader,
  Receipt,
  type ReceiptLine,
  Section,
  Status,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CircleX, Clock, CloudOff, RefreshCw, Send } from "lucide-react";
import { ApiError, api, type DnsRecordCheck, type DomainDetail } from "../api/index.ts";
import { domainQuery, domainsQuery, metricsQuery } from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { dmarcHref } from "./dmarc-model.ts";
import { DomainTracking } from "./domain-tracking.tsx";
import {
  DOMAIN_STATUS,
  DOMAINS_PATH,
  domainIssue,
  RECORD_GROUPS,
  RECORD_LABEL,
  RECORD_PURPOSE,
  RECORD_WORD,
} from "./domains-model.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount, formatPercent, metricPath, value } from "./metric-model.ts";
import { when } from "./when.tsx";

const STATS = { window: "24h", metrics: ["sent", "delivered_rate", "returned_rate"] } as const;

/** What a domain's page reads, then what its check writes. */
export const domainRequests = (id: string, name?: string) => [
  read(`/v1/domains/${segment(id)}`),
  ...(name ? [read("/v1/stats/metrics", { ...STATS, sending_domain: name })] : []),
  write("POST", `/v1/domains/${segment(id)}/check`),
  write("PATCH", `/v1/domains/${segment(id)}`),
];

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

const pendingIcon = <Clock size={14} aria-hidden />;

function recordStatus(r: DnsRecordCheck) {
  if (r.state === "pending") {
    return (
      <Status status="info" icon={pendingIcon}>
        {RECORD_WORD.pending}
      </Status>
    );
  }
  return <Status status={r.severity}>{RECORD_WORD[r.state]}</Status>;
}

const long = (value: string) => <span className="whitespace-normal break-all">{value}</span>;

function recordFacts(r: DnsRecordCheck) {
  return (
    <KeyValue
      wide
      items={[
        { label: "Type", value: r.type, mono: true },
        { label: "Host", value: long(r.host), mono: true, copy: r.host },
        { label: "Value", value: long(r.expected), mono: true, copy: r.expected },
        ...(r.state === "mismatch" && r.found
          ? [{ label: "Found", value: <span className="text-fail">{r.found}</span>, mono: true }]
          : []),
        ...(r.state === "missing"
          ? [{ label: "Found", value: <span className="text-fail">Nothing at this host</span> }]
          : []),
      ]}
    />
  );
}

/** One sending domain: the records to publish, what DNS returned, and the mail it sent. */
export function DomainPage({ id }: { id: string }) {
  const queryClient = useQueryClient();
  const domain = useQuery(domainQuery(id));
  const d = domain.data;
  const filter = d ? { sending_domain: [d.name] } : undefined;
  const stats = useQuery({
    ...metricsQuery({ ...STATS, metrics: [...STATS.metrics], ...filter }, true),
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
        <PageHeader
          back={{ label: "Domains", href: DOMAINS_PATH }}
          title={id}
          mono
          actions={<ApiRequestButton requests={domainRequests(id)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={missing ? "This domain is not on this instance." : "The domain did not load."}
          description={missing ? undefined : failure(domain.error)}
          action={
            <Button size="sm" render={<a href={DOMAINS_PATH} />}>
              All domains
            </Button>
          }
        />
      </>
    );
  }

  const t = stats.data?.totals;
  const range = stringifySearch({ window: "24h", sending_domain: d?.name });
  const issue = d ? domainIssue(d) : null;
  return (
    <>
      <PageHeader
        back={{ label: "Domains", href: DOMAINS_PATH }}
        title={d?.name ?? id}
        mono
        sticky
        stickyAction={
          <Button
            size="sm"
            variant="primary"
            loading={check.isPending}
            onClick={() => check.mutate()}
            disabled={!d}
          >
            Check DNS now
          </Button>
        }
        status={
          d ? (
            <Status
              status={DOMAIN_STATUS[d.status].kind}
              icon={d.status === "pending" ? pendingIcon : undefined}
            >
              {DOMAIN_STATUS[d.status].word}
            </Status>
          ) : null
        }
        description={
          d ? (
            d.checked_at ? (
              <>Checked {when(d.checked_at, `${d.checked_at.slice(11, 19)} UTC`)}</>
            ) : (
              "Not checked yet"
            )
          ) : (
            "\u00a0"
          )
        }
        actions={
          <>
            <ApiRequestButton requests={domainRequests(id, d?.name)} />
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
          {errorText(check.error)}
        </Alert>
      ) : null}
      {issue ? (
        <Alert tone={issue.tone} title={issue.title}>
          {issue.text}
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
      {RECORD_GROUPS.map((group) => {
        const records = (d?.dns_records ?? []).filter((r) => group.kinds.includes(r.kind));
        if (d && records.length === 0) return null;
        return (
          <Section
            key={group.title}
            title={group.title}
            description={group.description}
            aria-busy={!d || check.isPending}
          >
            <DisclosureList
              items={records.map((r) => ({
                id: r.kind,
                title: RECORD_LABEL[r.kind],
                detail: RECORD_PURPOSE[r.kind],
                end: recordStatus(r),
                defaultOpen: r.state !== "verified",
                children: recordFacts(r),
              }))}
            />
          </Section>
        );
      })}
      {d ? <DomainTracking domain={d} /> : null}
      {d?.last_check ? (
        <Section
          title="Last check"
          description={`What the resolver at ${d.last_check.resolver} answered.`}
        >
          <Receipt
            title="DNS check"
            target={`resolver ${d.last_check.resolver}`}
            lines={checkLines(d)}
          />
        </Section>
      ) : null}
    </>
  );
}
