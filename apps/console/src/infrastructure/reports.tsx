import { Button, EmptyState, LinkList, PageHeader, Section, Tag } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ChartNoAxesColumn, CloudOff, Plus } from "lucide-react";
import { reportsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { formatCount } from "./metric-model.ts";
import { kindOf, NEW_REPORT, REPORT_GROUPS, reportLine, reportPath } from "./reports-model.ts";

/** The built-in reports, the ones shared with the instance and the user's own. */
export function Reports() {
  const reports = useQuery(reportsQuery());
  const data = reports.data?.data;

  useTitle("Reports");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Reports"
        description={
          data
            ? `Any metric of the instance, split and charted. ${formatCount(data.length)} ${data.length === 1 ? "report" : "reports"}.`
            : " "
        }
        actions={
          <>
            <ApiRequestButton requests={[read("/v1/reports"), write("POST", "/v1/reports")]} />
            <Button variant="primary" render={<a href={reportPath(NEW_REPORT)} />}>
              <Plus size={16} aria-hidden />
              New report
            </Button>
          </>
        }
      />
      {reports.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Reports did not load."
          description={failure(reports.error)}
        />
      ) : (
        REPORT_GROUPS.map((group) => {
          const rows = (data ?? []).filter((r) => kindOf(r) === group.kind);
          return (
            <Section key={group.kind} title={group.title} description={group.description}>
              {data && rows.length === 0 ? (
                <EmptyState
                  icon={<ChartNoAxesColumn size={16} aria-hidden />}
                  title={group.empty}
                />
              ) : (
                <LinkList
                  label={group.title}
                  aria-busy={!data}
                  rows={rows.map((r) => ({
                    id: r.id,
                    href: reportPath(r.id),
                    title: r.name,
                    detail: reportLine(r),
                    end: <Tag>{r.definition.dataset}</Tag>,
                  }))}
                />
              )}
            </Section>
          );
        })
      )}
    </>
  );
}
