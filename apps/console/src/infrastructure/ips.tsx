import {
  Card,
  type Column,
  DataTable,
  EmptyState,
  KeyValue,
  PageHeader,
  Progress,
  Status,
  type StatusKind,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import type { IpAddress, IpPool } from "../api/index.ts";
import { ipPoolsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { DeletePool, NewPool } from "./ip-actions.tsx";
import { formatCount, formatPercent } from "./metric-model.ts";
import { dash, placeholder } from "./placeholder.tsx";
import { AddIp, AdoptIp } from "./setup-actions.tsx";

export const IPS_PATH = "/infrastructure/ips";

export const ipPath = (address: string) => `${IPS_PATH}/${address}`;

type Row = IpAddress & { pool: string };

export function ipState(ip: IpAddress): { kind: StatusKind; word: string } {
  if (ip.state === "paused") return { kind: "unknown", word: "Paused" };
  if (ip.state === "provisioning") return { kind: "info", word: "Provisioning" };
  if (ip.ptr_state === "missing") return { kind: "warn", word: "No PTR" };
  if (ip.ptr_state === "mismatch") return { kind: "warn", word: "PTR mismatch" };
  if (ip.state === "warming") return { kind: "info", word: "Warming" };
  return { kind: "ok", word: "Active" };
}

const COLUMNS: Column<Row>[] = [
  { id: "address", header: "IP", width: 160, mono: true, cell: (r) => r.address },
  { id: "pool", header: "Pool", width: 140, mono: true, cell: (r) => r.pool },
  { id: "ptr", header: "PTR", mono: true, cell: (r) => r.ptr ?? dash },
  {
    id: "status",
    header: "Status",
    width: 140,
    cell: (r) => {
      const s = ipState(r);
      return <Status status={s.kind}>{s.word}</Status>;
    },
  },
  {
    id: "sent",
    header: "Sent, 24h",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.sent_24h),
  },
  {
    id: "deferred",
    header: "Deferred",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) =>
      r.deferred_rate_24h === undefined ? dash : `${formatPercent(r.deferred_rate_24h)}%`,
  },
];

function PoolCard({ pool }: { pool: IpPool }) {
  const warming = pool.ips.find((ip) => ip.warmup);
  const sent = pool.ips.reduce((n, ip) => n + ip.sent_24h, 0);
  return (
    <Card
      title={pool.name}
      mono
      aside={
        warming?.warmup ? (
          <Status status="info">{`Warming, day ${warming.warmup.day} of ${warming.warmup.days}`}</Status>
        ) : (
          <p>{`${pool.ips.length} IPs`}</p>
        )
      }
      padded
    >
      {warming?.warmup ? (
        <Progress label="Warm-up" value={warming.warmup.day} max={warming.warmup.days} />
      ) : null}
      <KeyValue
        wide
        items={[
          { label: "Sent, 24h", value: formatCount(sent), mono: true },
          ...(warming?.warmup
            ? [
                {
                  label: "Warming IP",
                  value: `${formatCount(warming.sent_24h)} of ${formatCount(warming.warmup.daily_limit)}`,
                  mono: true,
                },
              ]
            : []),
          { label: "Sources", value: pool.sources.map((s) => s.name).join(", ") || "-" },
        ]}
      />
      {pool.ips.length === 0 && pool.sources.length === 0 && pool.name !== "default" ? (
        <div>
          <DeletePool pool={pool} />
        </div>
      ) : null}
    </Card>
  );
}

/** The pools the instance sends through and each address in them. */
export function Ips({ onAdded }: { onAdded?: (address: string) => void } = {}) {
  const pools = useQuery(ipPoolsQuery());
  const data = pools.data?.data;
  const rows: Row[] = (data ?? []).flatMap((pool) =>
    pool.ips.map((ip) => ({ ...ip, pool: pool.name })),
  );

  useTitle("IPs and pools");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="IPs and pools"
        actions={
          <>
            <NewPool />
            <AdoptIp onAdopted={onAdded} />
            <AddIp onAdded={onAdded} />
          </>
        }
      />
      {pools.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="IPs and pools did not load."
          description={failure(pools.error)}
        />
      ) : (
        <>
          <div className="af-columns">
            {(data ?? []).map((pool) => (
              <PoolCard key={pool.id} pool={pool} />
            ))}
          </div>
          <DataTable
            label="IPs"
            columns={COLUMNS}
            rows={rows}
            rowKey={(r) => r.address}
            rowHref={(r) => ipPath(r.address)}
            rowNavigation
            {...(data ? {} : placeholder(COLUMNS, 4))}
          />
        </>
      )}
    </>
  );
}
