import { type Column, DataTable, EmptyState, PageHeader, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { Clock, CloudOff, Globe } from "lucide-react";
import type { Domain } from "../api/index.ts";
import { domainsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { DOMAIN_STATUS, domainPath } from "./domains-model.ts";
import { formatCount } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import { AddDomain } from "./setup-actions.tsx";

const COLUMNS: Column<Domain>[] = [
  { id: "name", header: "Domain", mono: true, cell: (d) => d.name },
  {
    id: "status",
    header: "Status",
    width: 180,
    align: "end",
    cell: (d) => (
      <Status
        status={DOMAIN_STATUS[d.status].kind}
        icon={d.status === "pending" ? <Clock size={14} aria-hidden /> : undefined}
      >
        {DOMAIN_STATUS[d.status].word}
      </Status>
    ),
  },
];

/** Every domain the instance sends from and its status; each row opens the domain. */
export function Domains({ onAdded }: { onAdded?: (id: string) => void } = {}) {
  const domains = useQuery(domainsQuery());
  const data = domains.data?.data;

  useTitle("Domains");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Domains"
        count={data ? formatCount(data.length) : <span className="invisible">0</span>}
        actions={<AddDomain onAdded={onAdded} />}
      />
      {domains.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Domains did not load."
          description={failure(domains.error)}
        />
      ) : (
        <DataTable
          label="Domains"
          columns={COLUMNS}
          rows={data ?? []}
          rowKey={(d) => d.id}
          rowHref={(d) => domainPath(d.id)}
          rowNavigation
          {...(data ? {} : placeholder(COLUMNS, 4))}
          empty={
            data ? (
              <EmptyState icon={<Globe size={16} aria-hidden />} title="No domains yet." />
            ) : undefined
          }
        />
      )}
    </>
  );
}
