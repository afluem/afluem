import { type Column, DataTable, EmptyState, PageHeader, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect } from "react";
import { ApiError, type Webhook } from "../api/index.ts";
import { webhooksQuery } from "../queries.ts";
import { stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import { webhookPath } from "./webhooks-model.ts";

const dash = <span className="af-muted">-</span>;

const COLUMNS: Column<Webhook>[] = [
  {
    id: "url",
    header: "Endpoint",
    mono: true,
    cell: (w) => w.url,
  },
  {
    id: "status",
    header: "Status",
    width: 120,
    cell: (w) =>
      w.status === "enabled" ? (
        <Status status="ok">Enabled</Status>
      ) : (
        <Status status="fail">Disabled</Status>
      ),
  },
  { id: "events", header: "Events", width: 260, mono: true, cell: (w) => w.events.join(", ") },
  {
    id: "deliveries",
    header: "Deliveries, 24h",
    width: 130,
    align: "end",
    mono: true,
    cell: (w) => formatCount(w.deliveries_24h),
  },
  {
    id: "success",
    header: "Success, 24h",
    width: 120,
    align: "end",
    mono: true,
    cell: (w) =>
      w.success_rate_24h === undefined ? dash : `${formatPercent(w.success_rate_24h)}%`,
  },
  {
    id: "last",
    header: "Last delivery, UTC",
    width: 160,
    align: "end",
    mono: true,
    cell: (w) => (w.last_delivery_at ? stamp(w.last_delivery_at) : dash),
  },
];

/** The endpoints that receive the instance's events, and how their deliveries went. */
export function Webhooks() {
  const hooks = useQuery(webhooksQuery());
  const data = hooks.data?.data;

  useEffect(() => {
    document.title = "Webhooks - afluem";
  }, []);

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Webhooks"
        count={data ? formatCount(data.length) : undefined}
      />
      {hooks.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Webhooks did not load."
          description={`Nothing was changed. ${hooks.error instanceof ApiError ? `The API answered ${hooks.error.status}: ` : ""}${hooks.error.message}`}
        />
      ) : (
        <DataTable
          label="Webhooks"
          columns={COLUMNS}
          rows={data ?? []}
          rowKey={(w) => w.id}
          rowHref={(w) => webhookPath(w.id)}
          rowNavigation
          {...(data ? {} : placeholder(COLUMNS, 2))}
          empty={
            data ? (
              <EmptyState icon={<CloudOff size={16} aria-hidden />} title="No webhook is set up." />
            ) : undefined
          }
        />
      )}
    </>
  );
}
