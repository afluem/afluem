import { EmptyState, LinkList, PageHeader, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { Clock, CloudOff, Globe } from "lucide-react";
import { domainsQuery, useAdmin } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { DOMAIN_STATUS, domainPath, domainsSummary } from "./domains-model.ts";
import { AddDomain } from "./setup-actions.tsx";

/** Every domain the instance sends from and its status; each row opens the domain. */
export function Domains({ onAdded }: { onAdded?: (id: string) => void } = {}) {
  const admin = useAdmin();
  const domains = useQuery(domainsQuery());
  const data = domains.data?.data;

  useTitle("Domains");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Domains"
        description={data ? domainsSummary(data.map((d) => d.status)) : " "}
        actions={
          <>
            <ApiRequestButton requests={[read("/v1/domains"), write("POST", "/v1/domains")]} />
            {admin ? <AddDomain onAdded={onAdded} /> : null}
          </>
        }
      />
      {domains.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Domains did not load."
          description={failure(domains.error)}
        />
      ) : data && data.length === 0 ? (
        <EmptyState
          icon={<Globe size={16} aria-hidden />}
          title="No domains yet."
          description="Add the domain you send from; its page lists the DNS records to publish."
        />
      ) : (
        <LinkList
          label="Domains"
          aria-busy={!data}
          navigation
          rows={(data ?? []).map((d) => ({
            id: d.id,
            href: domainPath(d.id),
            title: d.name,
            mono: true,
            end: (
              <Status
                status={DOMAIN_STATUS[d.status].kind}
                icon={d.status === "pending" ? <Clock size={14} aria-hidden /> : undefined}
              >
                {DOMAIN_STATUS[d.status].word}
              </Status>
            ),
          }))}
        />
      )}
    </>
  );
}
