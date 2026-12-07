import {
  type Column,
  DataTable,
  EmptyState,
  LinkList,
  PageHeader,
  Section,
  Status,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff, Flame, LoaderCircle, Pause, Server } from "lucide-react";
import type { ReactNode } from "react";
import type { IpAddress, IpPool, Node } from "../api/index.ts";
import { ipPoolsQuery, nodesQuery, useAdmin } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { DeletePool, NewPool } from "./ip-actions.tsx";
import {
  deletable,
  ipLine,
  ipPath,
  ipState,
  ipsSummary,
  nodeSettingsLine,
  poolLine,
} from "./ips-model.ts";
import { stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { AddIp, AdoptIp } from "./setup-actions.tsx";

const STATE_ICON: Partial<Record<IpAddress["state"], ReactNode>> = {
  paused: <Pause size={14} aria-hidden />,
  provisioning: <LoaderCircle size={14} aria-hidden />,
  warming: <Flame size={14} aria-hidden />,
};

/** The state of an address as a status: a missing PTR wins over warming. */
export function IpStatus({ ip }: { ip: IpAddress }) {
  const s = ipState(ip);
  return (
    <Status status={s.kind} icon={s.kind === "warn" ? undefined : STATE_ICON[ip.state]}>
      {s.word}
    </Status>
  );
}

function Pool({ pool }: { pool: IpPool }) {
  const admin = useAdmin();
  const sent = pool.ips.reduce((n, ip) => n + ip.sent_24h, 0);
  return (
    <Section
      title={<span className="af-mono">{pool.name}</span>}
      description={poolLine(pool)}
      aside={pool.ips.length > 0 ? `${formatCount(sent)} sent, 24h` : undefined}
    >
      {pool.ips.length === 0 ? (
        <EmptyState
          icon={<Server size={16} aria-hidden />}
          title="No addresses in this pool."
          description="Add, adopt or move an address into it."
          action={admin && deletable(pool) ? <DeletePool pool={pool} /> : undefined}
        />
      ) : (
        <LinkList
          label={`IPs in ${pool.name}`}
          rows={pool.ips.map((ip) => ({
            id: ip.address,
            href: ipPath(ip.address),
            title: ip.address,
            mono: true,
            detail: ipLine(ip),
            end: <IpStatus ip={ip} />,
          }))}
        />
      )}
    </Section>
  );
}

const NODE_COLUMNS: Column<Node>[] = [
  { id: "node", header: "Node", width: 120, mono: true, cell: (n) => n.id },
  {
    id: "state",
    header: "State",
    width: 200,
    cell: (n) =>
      n.live ? (
        <Status status="ok">Live</Status>
      ) : (
        <Status status={n.addresses > 0 ? "fail" : "unknown"}>
          {`Last seen ${stamp(n.last_seen_at).slice(0, 11)} UTC`}
        </Status>
      ),
  },
  {
    id: "addresses",
    header: "Addresses",
    width: 100,
    align: "end",
    mono: true,
    cell: (n) => formatCount(n.addresses),
  },
  { id: "settings", header: "Settings", width: 420, cell: (n) => nodeSettingsLine(n) },
];

/** The delivery nodes: each owns the addresses on its network interface and sends from them. */
function Nodes() {
  const nodes = useQuery(nodesQuery());
  const data = nodes.data?.data;
  return (
    <Section
      title="Delivery nodes"
      description="Each node owns the addresses on its network interface. An address sends only while its node is live."
    >
      {nodes.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The delivery nodes did not load."
          description={failure(nodes.error)}
        />
      ) : data && data.length === 0 ? (
        <EmptyState
          icon={<Server size={16} aria-hidden />}
          title="No delivery node has started."
          description="A process started with delivery in AFLUEM_MODES appears here once it beats."
        />
      ) : (
        <DataTable
          label="Delivery nodes"
          columns={NODE_COLUMNS}
          rows={data ?? []}
          rowKey={(n) => n.id}
        />
      )}
    </Section>
  );
}

/** The pools the instance sends through, each with its addresses; each address opens its page. */
export function Ips({ onAdded }: { onAdded?: (address: string) => void } = {}) {
  const pools = useQuery(ipPoolsQuery());
  const data = pools.data?.data;
  const admin = useAdmin();

  useTitle("IPs and pools");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="IPs and pools"
        description={data ? ipsSummary(data) : " "}
        actions={
          <>
            <ApiRequestButton
              requests={[read("/v1/ip-pools"), read("/v1/nodes"), write("POST", "/v1/ip-pools")]}
            />
            {admin ? (
              <>
                <NewPool />
                <AdoptIp onAdopted={onAdded} />
                <AddIp onAdded={onAdded} />
              </>
            ) : null}
          </>
        }
      />
      {pools.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="IPs and pools did not load."
          description={failure(pools.error)}
        />
      ) : data ? (
        data.map((pool) => <Pool key={pool.name} pool={pool} />)
      ) : (
        <LinkList label="IPs" aria-busy rows={[]} />
      )}
      <Nodes />
    </>
  );
}
