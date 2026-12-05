import {
  Alert,
  BarChart,
  Button,
  Checkbox,
  type Column,
  DataTable,
  Delta,
  Dialog,
  EmptyState,
  Field,
  FilterChip,
  Input,
  Legend,
  Metric,
  MetricHero,
  Metrics,
  PageHeader,
  Panel,
  PanelSection,
  Segmented,
  Select,
  Switch,
  TimeSeriesChart,
  Toolbar,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChartNoAxesColumn,
  CloudOff,
  Copy,
  Download,
  Plus,
  Save,
  Settings2,
  Trash2,
} from "lucide-react";
import { useEffect, useState } from "react";
import {
  ApiError,
  api,
  apiSource,
  type ReportDataset,
  type ReportQuery,
  type ReportResult,
  type ReportRow,
  type SavedReport,
} from "../api/index.ts";
import { reportCatalogQuery, reportQuery, reportRunQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { failure } from "./copy.ts";
import {
  addFilter,
  bucketText,
  cellText,
  changeDataset,
  DEFAULT_DEFINITION,
  datasetOf,
  exportHref,
  formatValue,
  type Granularity,
  granularitiesOf,
  headerOf,
  heroValue,
  KIND_LABEL,
  kindOf,
  MAX_DIMENSIONS,
  NEW_REPORT,
  REPORT_WINDOWS,
  REPORTS_PATH,
  type ReportWindow,
  removeFilter,
  reportChart,
  reportColumns,
  rowKey,
  sameDefinition,
  setDimension,
  toggleMetric,
  totalChange,
  totalText,
} from "./reports-model.ts";

export interface ReportPageProps {
  /** A saved or built-in report's id, or new. */
  id: string;
  /** Called with the id of a report once it is saved, to open its page. */
  onSaved: (id: string) => void;
  /** Called once the report is deleted, to leave its page. */
  onRemoved: () => void;
}

interface Details {
  name: string;
  description: string;
  shared: boolean;
}

interface SaveDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  submit: string;
  initial: Details;
  pending: boolean;
  error: Error | null;
  onSubmit: (details: Details) => void;
}

function SaveForm({
  title,
  submit,
  initial,
  pending,
  error,
  onSubmit,
}: Omit<SaveDialogProps, "open" | "onOpenChange">) {
  const [details, setDetails] = useState(initial);
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        onSubmit(details);
      }}
    >
      <Dialog.Body className="af-form">
        <Dialog.Title>{title}</Dialog.Title>
        {error ? (
          <Alert tone="fail" title="The report was not saved.">
            {error.message}
          </Alert>
        ) : null}
        <Field label="Name">
          <Input
            required
            autoFocus
            maxLength={100}
            value={details.name}
            onChange={(event) => setDetails({ ...details, name: event.currentTarget.value })}
          />
        </Field>
        <Field label="Description">
          <Input
            maxLength={500}
            value={details.description}
            onChange={(event) => setDetails({ ...details, description: event.currentTarget.value })}
          />
        </Field>
        <Switch
          label="Share with the instance"
          hint="Every user sees it; its author and the admins change it."
          checked={details.shared}
          onCheckedChange={(shared) => setDetails({ ...details, shared })}
        />
      </Dialog.Body>
      <Dialog.Footer>
        <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
        <Button variant="primary" type="submit" loading={pending}>
          {submit}
        </Button>
      </Dialog.Footer>
    </form>
  );
}

function SaveDialog({ open, onOpenChange, ...form }: SaveDialogProps) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Popup>{open ? <SaveForm {...form} /> : null}</Dialog.Popup>
    </Dialog.Root>
  );
}

function DeleteReport({ report, onRemoved }: { report: SavedReport; onRemoved: () => void }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: () => api.deleteReport(report.id),
    onSuccess: () => {
      toast.add({ kind: "ok", title: `Deleted ${report.name}` });
      onRemoved();
      return queryClient.invalidateQueries({ queryKey: ["reports", "saved"] });
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The report was not deleted.", description: error.message }),
  });
  return (
    <Dialog.Root>
      <Dialog.Trigger render={<Button variant="ghost" loading={remove.isPending} />}>
        <Trash2 size={16} aria-hidden />
        Delete
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body>
          <Dialog.Title>{`Delete ${report.name}?`}</Dialog.Title>
          <Dialog.Description>
            {report.shared
              ? "Every user of the instance loses this report. A deleted report cannot be restored."
              : "A deleted report cannot be restored."}
          </Dialog.Description>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Dialog.Close render={<Button variant="danger" onClick={() => remove.mutate()} />}>
            Delete report
          </Dialog.Close>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

function AddFilter({
  ds,
  onAdd,
}: {
  ds: ReportDataset | undefined;
  onAdd: (dimension: string, values: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [dimension, setDimension] = useState("");
  const [values, setValues] = useState("");
  const dims = ds?.dimensions ?? [];
  const chosen = dims.find((d) => d.name === dimension) ?? dims[0];
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setDimension(dims[0]?.name ?? "");
          setValues("");
        }
      }}
    >
      <Dialog.Trigger render={<Button variant="ghost" size="sm" disabled={dims.length === 0} />}>
        <Plus size={16} aria-hidden />
        Add filter
      </Dialog.Trigger>
      <Dialog.Popup>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (chosen) onAdd(chosen.name, values);
            setOpen(false);
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Add filter</Dialog.Title>
            <Field label="Dimension">
              <Select
                value={chosen?.name ?? ""}
                onChange={(event) => setDimension(event.currentTarget.value)}
              >
                {dims.map((d) => (
                  <option key={d.name} value={d.name}>
                    {d.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label="Values" help={chosen?.description}>
              <Input
                required
                mono
                value={values}
                onChange={(event) => setValues(event.currentTarget.value)}
              />
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit">
              Add filter
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

function ReportChartView({
  definition,
  ds,
  result,
  metric,
}: {
  definition: ReportQuery;
  ds: ReportDataset | undefined;
  result: ReportResult;
  metric: string;
}) {
  const chart = reportChart(definition, result, metric);
  if (!chart || result.rows.length === 0) return null;
  const unit = ds?.metrics.find((m) => m.name === metric)?.unit;
  const format = (v: number) => formatValue(unit, v);
  const legend = (
    <Legend
      series={chart.series.map((s) => ({
        id: s.id,
        label: s.label,
        tone: s.tone,
        mark: s.previous
          ? ("dash" as const)
          : chart.kind === "bar"
            ? ("bar" as const)
            : ("line" as const),
      }))}
    />
  );
  if (chart.kind === "bar") {
    return (
      <>
        {legend}
        <BarChart
          label={`${headerOf(metric)} by ${definition.dimensions?.[0] ?? ""}`}
          series={chart.series.map((s) => ({
            id: s.id,
            label: s.label,
            tone: s.tone,
            mark: s.previous ? ("dash" as const) : ("bar" as const),
          }))}
          data={chart.bars}
          format={format}
        />
      </>
    );
  }
  return (
    <>
      {legend}
      <TimeSeriesChart
        label={`${headerOf(metric)} per ${result.granularity ?? "slot"}`}
        buckets={chart.buckets.map((b) => bucketText(b, result.granularity))}
        series={chart.series.map((s) => ({
          id: s.id,
          label: s.label,
          tone: s.tone,
          values: s.values,
          ...(s.previous ? { variant: "ghost" as const } : {}),
        }))}
        format={format}
        every={Math.max(1, Math.round(chart.buckets.length / 6))}
      />
    </>
  );
}

const NO_DETAILS: Details = { name: "", description: "", shared: false };

/** What a report's page reads, then what its actions write: a saved report runs by its id, a changed one by its definition. */
export const reportRequests = (id: string, report?: SavedReport, changed = true) => {
  const at = `/v1/reports/${segment(id)}`;
  return [
    read("/v1/reports/catalog"),
    ...(report ? [read(at)] : []),
    report && !changed ? write("POST", `${at}/run`) : write("POST", "/v1/reports/query"),
    ...(report?.editable ? [write("PATCH", at), write("DELETE", at)] : []),
    ...(report ? [] : [write("POST", "/v1/reports")]),
  ];
};

/** A report: its definition, built from the catalog, and the rows it answers now. */
export function ReportPage({ id, onSaved, onRemoved }: ReportPageProps) {
  const isNew = id === NEW_REPORT;
  const catalog = useQuery(reportCatalogQuery());
  const saved = useQuery({ ...reportQuery(id), enabled: !isNew });
  const report = saved.data;
  const [definition, setDefinition] = useState<ReportQuery>(DEFAULT_DEFINITION);
  const [dialog, setDialog] = useState<"create" | "details" | null>(null);
  const [chartMetric, setChartMetric] = useState("");
  const queryClient = useQueryClient();
  const toast = useToast();

  useEffect(() => {
    if (report) setDefinition(report.definition);
  }, [report]);

  const loaded = isNew || report !== undefined;
  const run = useQuery({ ...reportRunQuery(definition), enabled: loaded });
  const ds = datasetOf(catalog.data, definition.dataset);
  const changed = report ? !sameDefinition(report.definition, definition) : true;

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["reports", "saved"] });
  const create = useMutation({
    mutationFn: (d: Details) => api.createReport({ ...d, definition }),
    onSuccess: (r) => {
      setDialog(null);
      toast.add({ kind: "ok", title: `Saved ${r.name}` });
      onSaved(r.id);
      return refresh();
    },
  });
  const update = useMutation({
    mutationFn: (change: Partial<Details> & { definition?: ReportQuery }) =>
      api.updateReport(id, change),
    onSuccess: (r) => {
      setDialog(null);
      toast.add({ kind: "ok", title: `Saved ${r.name}` });
      queryClient.setQueryData(reportQuery(id).queryKey, r);
      return refresh();
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The report was not saved.", description: error.message }),
  });

  useTitle(report?.name ?? (isNew ? "New report" : "Report"));

  if (saved.isError && !report) {
    const notFound = saved.error instanceof ApiError && saved.error.status === 404;
    return (
      <>
        <PageHeader
          back={{ label: "Reports", href: REPORTS_PATH }}
          title={id}
          mono
          actions={<ApiRequestButton requests={reportRequests(id)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This report is not on this instance." : "The report did not load."}
          description={notFound ? undefined : failure(saved.error)}
          action={
            <Button size="sm" render={<a href={REPORTS_PATH} />}>
              All reports
            </Button>
          }
        />
      </>
    );
  }

  const set = (next: ReportQuery) => setDefinition(next);
  const charted = definition.metrics.includes(chartMetric)
    ? chartMetric
    : (definition.metrics[0] ?? "");
  const result = run.data;
  const heroChange = result
    ? totalChange(ds, result.totals, result.previous_totals, charted)
    : null;
  const columns = result ? reportColumns(definition, ds, result) : [];
  const tableColumns: Column<ReportRow & { index: number }>[] = columns.map((c) => ({
    id: c.id,
    header: c.header,
    mono: c.kind !== "dimension",
    align: c.kind === "metric" || c.kind === "previous" ? "end" : "start",
    cell: (row) => cellText(c, row, result?.granularity),
  }));
  const rows = (result?.rows ?? []).map((r, index) => ({ ...r, index }));
  const dims = definition.dimensions ?? [];
  const granularities = granularitiesOf(definition.dataset);

  const copyDetails: Details = report
    ? { name: `${report.name} (copy)`, description: report.description, shared: false }
    : NO_DETAILS;

  const actions = (
    <>
      <ApiRequestButton requests={reportRequests(id, report, changed)} />
      {report?.editable ? <DeleteReport report={report} onRemoved={onRemoved} /> : null}
      {report && !report.builtin && apiSource() === "server" ? (
        <Button variant="ghost" render={<a href={exportHref(report.id)} download />}>
          <Download size={16} aria-hidden />
          Export CSV
        </Button>
      ) : null}
      {report?.editable ? (
        <Button variant="ghost" onClick={() => setDialog("details")}>
          <Settings2 size={16} aria-hidden />
          Details
        </Button>
      ) : null}
      {report && !isNew ? (
        <Button onClick={() => setDialog("create")}>
          <Copy size={16} aria-hidden />
          Save as copy
        </Button>
      ) : null}
      {report?.editable ? (
        <Button
          variant="primary"
          disabled={!changed}
          loading={update.isPending}
          onClick={() => update.mutate({ definition })}
        >
          <Save size={16} aria-hidden />
          Save
        </Button>
      ) : isNew ? (
        <Button variant="primary" onClick={() => setDialog("create")}>
          <Save size={16} aria-hidden />
          Save report
        </Button>
      ) : null}
    </>
  );

  return (
    <>
      <PageHeader
        back={{ label: "Reports", href: REPORTS_PATH }}
        title={report?.name ?? (isNew ? "New report" : "-")}
        count={report ? KIND_LABEL[kindOf(report)] : undefined}
        sticky
        stickyAction={
          report?.editable ? (
            <Button
              size="sm"
              variant="primary"
              disabled={!changed}
              loading={update.isPending}
              onClick={() => update.mutate({ definition })}
            >
              Save
            </Button>
          ) : isNew ? (
            <Button size="sm" variant="primary" onClick={() => setDialog("create")}>
              Save report
            </Button>
          ) : undefined
        }
        actions={actions}
      />
      <div className="af-split">
        <div className="af-stack">
          <Toolbar
            end={
              <Segmented
                label="Range"
                value={definition.window ?? "7d"}
                onValueChange={(window: ReportWindow) => {
                  const { start: _s, end: _e, ...rest } = definition;
                  set({ ...rest, window });
                }}
                options={REPORT_WINDOWS.map((value) => ({ value, label: value }))}
              />
            }
          >
            {Object.entries(definition.filters ?? {}).map(([d, values]) => (
              <FilterChip
                key={d}
                label={d}
                value={values.join(" or ")}
                onRemove={() => set(removeFilter(definition, d))}
              />
            ))}
            <AddFilter ds={ds} onAdd={(d, values) => set(addFilter(definition, d, values))} />
          </Toolbar>
          {run.isError ? (
            <Alert tone="fail" title="The report did not run.">
              {run.error.message}
            </Alert>
          ) : null}
          <Metrics
            aria-busy={!result || run.isPlaceholderData}
            columns={Math.min(Math.max(definition.metrics.length, 1), 5)}
          >
            {definition.metrics.map((m) => {
              const d = result ? totalChange(ds, result.totals, result.previous_totals, m) : null;
              return (
                <Metric
                  key={m}
                  label={headerOf(m)}
                  value={result ? heroValue(ds, result.totals, m).value : "-"}
                  unit={result ? heroValue(ds, result.totals, m).unit : undefined}
                  detail={d ? <Delta value={d.value} unit={d.unit} /> : "\u00a0"}
                  onSelect={() => setChartMetric(m)}
                  selected={m === charted}
                />
              );
            })}
          </Metrics>
          {result ? (
            <MetricHero
              label={headerOf(charted)}
              value={heroValue(ds, result.totals, charted).value}
              unit={heroValue(ds, result.totals, charted).unit}
              change={
                heroChange ? (
                  <>
                    <Delta value={heroChange.value} unit={heroChange.unit} />
                    {`from ${totalText(ds, result.previous_totals, charted)}`}
                  </>
                ) : undefined
              }
              aria-busy={run.isPlaceholderData}
            >
              {reportChart(definition, result, charted) && result.rows.length > 0 ? (
                <ReportChartView definition={definition} ds={ds} result={result} metric={charted} />
              ) : (
                <EmptyState
                  icon={<ChartNoAxesColumn size={16} aria-hidden />}
                  title={
                    result.rows.length === 0
                      ? "Nothing counted in this range."
                      : "Split by a dimension or a time slot to chart it."
                  }
                />
              )}
            </MetricHero>
          ) : null}
          <DataTable
            label="Report rows"
            columns={tableColumns}
            rows={rows}
            rowKey={(r) => rowKey(r, r.index)}
            pending={run.isFetching}
            empty={
              result && result.rows.length === 0 ? (
                <EmptyState
                  icon={<CloudOff size={16} aria-hidden />}
                  title="Nothing counted in this range."
                />
              ) : undefined
            }
          />
        </div>
        <Panel label="Definition">
          <PanelSection title="Dataset">
            <Field label="Dataset" help={ds?.description}>
              <Select
                value={definition.dataset}
                onChange={(event) => {
                  const next = datasetOf(catalog.data, event.currentTarget.value);
                  if (next) set(changeDataset(definition, next));
                }}
              >
                {(catalog.data?.data ?? []).map((d) => (
                  <option key={d.name} value={d.name}>
                    {d.name}
                  </option>
                ))}
              </Select>
            </Field>
          </PanelSection>
          <PanelSection title="Metrics">
            {(ds?.metrics ?? []).map((m) => (
              <Checkbox
                key={m.name}
                label={m.name}
                hint={m.description}
                checked={definition.metrics.includes(m.name)}
                disabled={definition.metrics.length === 1 && definition.metrics[0] === m.name}
                onChange={(event) =>
                  set(toggleMetric(definition, m.name, event.currentTarget.checked))
                }
              />
            ))}
          </PanelSection>
          <PanelSection title="Split by">
            {Array.from({ length: Math.min(dims.length + 1, MAX_DIMENSIONS) }, (_, i) => (
              <Field
                key={dims[i] ?? `new-${i}`}
                label={i === 0 ? "First dimension" : "Second dimension"}
              >
                <Select
                  value={dims[i] ?? ""}
                  onChange={(event) => set(setDimension(definition, i, event.currentTarget.value))}
                >
                  <option value="">None</option>
                  {(ds?.dimensions ?? [])
                    .filter((d) => d.name === dims[i] || !dims.includes(d.name))
                    .map((d) => (
                      <option key={d.name} value={d.name}>
                        {d.name}
                      </option>
                    ))}
                </Select>
              </Field>
            ))}
          </PanelSection>
          <PanelSection title="Time">
            <Field label="Granularity">
              <Select
                value={definition.granularity ?? ""}
                onChange={(event) => {
                  const { granularity: _, ...rest } = definition;
                  const value = event.currentTarget.value as Granularity | "";
                  set(value === "" ? rest : { ...rest, granularity: value });
                }}
              >
                <option value="">None</option>
                {granularities.map((g) => (
                  <option key={g.value} value={g.value}>
                    {g.label}
                  </option>
                ))}
              </Select>
            </Field>
            <Switch
              label="Compare with the period before"
              checked={definition.compare === "previous_period"}
              onCheckedChange={(on) => {
                const { compare: _, ...rest } = definition;
                set(on ? { ...rest, compare: "previous_period" } : rest);
              }}
            />
          </PanelSection>
        </Panel>
      </div>
      <SaveDialog
        open={dialog === "create"}
        onOpenChange={(open) => {
          setDialog(open ? "create" : null);
          if (!open) create.reset();
        }}
        title={isNew ? "Save report" : "Save as a new report"}
        submit="Save report"
        initial={isNew ? NO_DETAILS : copyDetails}
        pending={create.isPending}
        error={create.error}
        onSubmit={(d) => create.mutate(d)}
      />
      {report?.editable ? (
        <SaveDialog
          open={dialog === "details"}
          onOpenChange={(open) => setDialog(open ? "details" : null)}
          title="Report details"
          submit="Save details"
          initial={{ name: report.name, description: report.description, shared: report.shared }}
          pending={update.isPending}
          error={update.error}
          onSubmit={(d) => update.mutate(d)}
        />
      ) : null}
    </>
  );
}
