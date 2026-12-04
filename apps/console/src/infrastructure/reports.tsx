import { Button, type Column, DataTable, EmptyState, PageHeader, Tag } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff, Plus } from "lucide-react";
import type { SavedReport } from "../api/index.ts";
import { reportsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { dash, placeholder } from "./placeholder.tsx";
import { KIND_LABEL, kindOf, NEW_REPORT, reportPath } from "./reports-model.ts";

const COLUMNS: Column<SavedReport>[] = [
  { id: "name", header: "Report", width: 240, cell: (r) => r.name },
  { id: "description", header: "Description", cell: (r) => r.description || dash },
  { id: "dataset", header: "Dataset", width: 120, mono: true, cell: (r) => r.definition.dataset },
  { id: "kind", header: "Visibility", width: 110, cell: (r) => <Tag>{KIND_LABEL[kindOf(r)]}</Tag> },
  { id: "author", header: "Author", width: 140, cell: (r) => r.author ?? dash },
  {
    id: "updated",
    header: "Changed, UTC",
    width: 160,
    align: "end",
    mono: true,
    cell: (r) => (r.updated_at ? stamp(r.updated_at) : dash),
  },
];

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
        count={data ? formatCount(data.length) : undefined}
        actions={
          <Button variant="primary" render={<a href={reportPath(NEW_REPORT)} />}>
            <Plus size={16} aria-hidden />
            New report
          </Button>
        }
      />
      {reports.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Reports did not load."
          description={failure(reports.error)}
        />
      ) : (
        <DataTable
          label="Reports"
          columns={COLUMNS}
          rows={data ?? []}
          rowKey={(r) => r.id}
          rowHref={(r) => reportPath(r.id)}
          {...(data ? {} : placeholder(COLUMNS, 6))}
        />
      )}
    </>
  );
}
