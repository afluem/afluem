import {
  Card,
  type Column,
  CopyButton,
  DataTable,
  EmptyState,
  KeyValue,
  PageHeader,
  Status,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect } from "react";
import type { ListenerSettings } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { stamp } from "../infrastructure/messages-model.ts";
import { formatPercent } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { instanceSettingsQuery } from "../queries.ts";
import { day, duration, megabytes } from "./settings-model.ts";

const LISTENER: Record<ListenerSettings["name"], string> = {
  smtp: "SMTP",
  submission: "Submission",
  submissions: "Submissions",
};

const TLS: Record<ListenerSettings["tls"], string> = {
  starttls_optional: "STARTTLS offered",
  starttls_required: "STARTTLS required",
  implicit: "Implicit TLS",
};

const STATE = {
  listening: { kind: "ok", word: "Listening" },
  stopped: { kind: "unknown", word: "Stopped" },
  failed: { kind: "fail", word: "Failed" },
} as const;

const COLUMNS: Column<ListenerSettings>[] = [
  { id: "name", header: "Listener", width: 140, cell: (l) => LISTENER[l.name] },
  {
    id: "address",
    header: "Address",
    width: 150,
    mono: true,
    cell: (l) => `${l.address}:${l.port}`,
  },
  { id: "tls", header: "TLS", width: 170, cell: (l) => TLS[l.tls] },
  {
    id: "auth",
    header: "Authentication",
    width: 140,
    cell: (l) => (l.auth === "required" ? "Required" : "None"),
  },
  {
    id: "size",
    header: "Max message",
    width: 120,
    align: "end",
    mono: true,
    cell: (l) => megabytes(l.max_message_bytes),
  },
  {
    id: "state",
    header: "Status",
    cell: (l) => <Status status={STATE[l.state].kind}>{STATE[l.state].word}</Status>,
  },
];

/** How this instance is set up: its name, listeners, certificate, queue and storage. */
export function InstanceSettingsPage() {
  const settings = useQuery(instanceSettingsQuery());
  const s = settings.data;

  useEffect(() => {
    document.title = "Instance - afluem";
  }, []);

  if (settings.isError && !s) {
    return (
      <>
        <PageHeader crumbs="Settings" title="Instance" />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The instance settings did not load."
          description={failure(settings.error)}
        />
      </>
    );
  }

  const cert = s?.certificate;
  return (
    <>
      <PageHeader crumbs="Settings" title="Instance" />
      <div className="af-columns">
        <Card title="Instance" padded>
          <KeyValue
            wide
            items={[
              { label: "Hostname", value: s?.hostname ?? "-", mono: true },
              {
                label: "Version",
                value: s ? (
                  <>
                    <span className="af-mono">{s.version}</span>
                    {s.latest_version ? (
                      <>
                        {" "}
                        <Status status="info">{`${s.latest_version} available`}</Status>
                      </>
                    ) : null}
                  </>
                ) : (
                  "-"
                ),
              },
              { label: "Running since", value: s ? `${stamp(s.started_at)} UTC` : "-", mono: true },
            ]}
          />
        </Card>
        <Card
          title="Certificate"
          aside={
            cert ? (
              <Status status={cert.status}>
                {cert.status === "ok" ? "Valid" : "Expires soon"}
              </Status>
            ) : undefined
          }
          padded
        >
          <KeyValue
            wide
            items={
              cert
                ? [
                    { label: "Names", value: cert.names.join(", "), mono: true },
                    { label: "Issuer", value: cert.issuer },
                    { label: "Expires", value: day(cert.not_after), mono: true },
                  ]
                : [{ label: "TLS", value: s ? "No certificate" : "-" }]
            }
          />
        </Card>
      </div>
      <DataTable
        label="Listeners"
        columns={COLUMNS}
        rows={s?.listeners ?? []}
        rowKey={(l) => l.name}
        {...(s ? {} : placeholder(COLUMNS, 2))}
      />
      <Card
        title="SPF"
        aside={
          s ? (
            <Status status={s.spf.status}>{s.spf.status === "ok" ? "Published" : "Differs"}</Status>
          ) : undefined
        }
        padded
      >
        <KeyValue
          wide
          items={[
            { label: "Host", value: s?.spf.host ?? "-", mono: true },
            {
              label: "TXT",
              value: s ? (
                <span className="inline-flex items-center gap-2">
                  {s.spf.value}
                  <CopyButton value={s.spf.value} label="Copy SPF value" />
                </span>
              ) : (
                "-"
              ),
              mono: true,
            },
            { label: "Domains", value: s ? `include:${s.spf.host}` : "-", mono: true },
          ]}
        />
      </Card>
      <div className="af-columns">
        <Card title="Queue" padded>
          <KeyValue
            wide
            items={[
              {
                label: "Lifetime",
                value: s ? duration(s.queue.lifetime_seconds) : "-",
                mono: true,
              },
              {
                label: "First retry",
                value: s ? duration(s.queue.first_retry_seconds) : "-",
                mono: true,
              },
              {
                label: "Longest wait",
                value: s ? duration(s.queue.max_retry_seconds) : "-",
                mono: true,
              },
            ]}
          />
        </Card>
        <Card
          title="Storage"
          aside={
            s ? (
              <Status
                status={s.storage.status}
              >{`${formatPercent(s.storage.used_ratio)}% used`}</Status>
            ) : undefined
          }
          padded
        >
          <KeyValue wide items={[{ label: "Path", value: s?.storage.path ?? "-", mono: true }]} />
        </Card>
      </div>
    </>
  );
}
