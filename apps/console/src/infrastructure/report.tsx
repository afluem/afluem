import {
  Alert,
  Button,
  Card,
  type Column,
  DataTable,
  DefinitionBar,
  DefinitionItem,
  Delta,
  Dialog,
  EmptyState,
  Field,
  FilterChip,
  Input,
  Legend,
  Menu,
  Metric,
  MetricHero,
  Metrics,
  OptionPicker,
  PageHeader,
  RangePicker,
  RankedBars,
  Segmented,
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
  Ellipsis,
  Save,
  Settings2,
  Trash2,
} from "lucide-react";
import { useEffect, useState } from "react";
import {
  ApiError,
  api,
  apiSource,
  type ReportCatalog,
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
import { DEFINITION_STACK, RANKED_NEUTRAL } from "./ds-interim.ts";
import { fromFormTime, toFormTime } from "./metric-model.ts";
import {
  bucketText,
  cellChange,
  cellText,
  changeDataset,
  DEFAULT_DEFINITION,
  datasetOf,
  exportHref,
  formatValue,
  type Granularity,
  granularitiesOf,
  heroValue,
  KIND_LABEL,
  kindOf,
  labelOf,
  MAX_DIMENSIONS,
  NEW_REPORT,
  REPORTS_PATH,
  type ReportWindow,
  rankedRows,
  removeFilter,
  reportChart,
  reportColumns,
  reportPickable,
  reportPresets,
  rowKey,
  sameDefinition,
  setCompare,
  setDimensions,
  setFilter,
  setGranularity,
  setMetrics,
  setRange,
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

function DeleteDialog({
  report,
  open,
  onOpenChange,
  onRemoved,
}: {
  report: SavedReport;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onRemoved: () => void;
}) {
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
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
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

const listed = (labels: string[]) =>
  labels.length <= 2 ? labels.join(", ") : `${labels[0]} and ${labels.length - 1} more`;

const UNIT_HINT = { ratio: "%", seconds: "s", count: "" } as const;

function DatasetMenu({
  catalog,
  ds,
  onChange,
}: {
  catalog: ReportCatalog | undefined;
  ds: ReportDataset | undefined;
  onChange: (ds: ReportDataset) => void;
}) {
  return (
    <Menu.Root>
      <Menu.Trigger render={<DefinitionItem label="Dataset" value={ds?.label ?? "-"} />} />
      <Menu.Popup align="start">
        <Menu.RadioGroup
          value={ds?.name ?? ""}
          onValueChange={(name: string) => {
            const next = datasetOf(catalog, name);
            if (next) onChange(next);
          }}
        >
          {(catalog?.data ?? []).map((d) => (
            <Menu.RadioItem key={d.name} value={d.name}>
              <Menu.ItemText label={d.label} description={d.description} />
            </Menu.RadioItem>
          ))}
        </Menu.RadioGroup>
      </Menu.Popup>
    </Menu.Root>
  );
}

function GranularityMenu({
  dataset,
  value,
  onChange,
}: {
  dataset: string;
  value: Granularity | undefined;
  onChange: (g: Granularity | "") => void;
}) {
  const options = granularitiesOf(dataset);
  const current = options.find((g) => g.value === value);
  const text = current ? `By ${current.label.toLowerCase()}` : "Total";
  return (
    <Menu.Root>
      <Menu.Trigger render={<DefinitionItem label="Time" value={text} />} />
      <Menu.Popup align="start">
        <Menu.RadioGroup
          value={value ?? ""}
          onValueChange={(next: string) => onChange(next as Granularity | "")}
        >
          <Menu.RadioItem value="">
            <Menu.ItemText label="Total" description="One row per value, for the whole range" />
          </Menu.RadioItem>
          {options.map((g) => (
            <Menu.RadioItem key={g.value} value={g.value}>
              {`By ${g.label.toLowerCase()}`}
            </Menu.RadioItem>
          ))}
        </Menu.RadioGroup>
      </Menu.Popup>
    </Menu.Root>
  );
}

/** The values a filter can keep: the dimension's values in the range, the largest first, under the other filters. */
function useFilterValues(definition: ReportQuery, dimension: string, metric: string) {
  const {
    granularity: _g,
    compare: _c,
    sort: _s,
    limit: _l,
    ...rest
  } = removeFilter(definition, dimension);
  return useQuery(
    reportRunQuery({ ...rest, metrics: [metric], dimensions: [dimension], limit: 50 }),
  );
}

function FilterPicker({
  definition,
  ds,
  dimension,
  metric,
  pending,
  onChange,
  onCancel,
}: {
  definition: ReportQuery;
  ds: ReportDataset | undefined;
  dimension: string;
  metric: string;
  pending?: boolean;
  onChange: (values: string[]) => void;
  onCancel: () => void;
}) {
  const values = useFilterValues(definition, dimension, metric);
  const chosen = definition.filters?.[dimension] ?? [];
  const unit = ds?.metrics.find((m) => m.name === metric)?.unit;
  const found = (values.data?.rows ?? [])
    .filter((r) => !r.other)
    .map((r) => ({
      value: r.dimensions[dimension]?.key ?? "",
      label: r.dimensions[dimension]?.label ?? "",
      hint: formatValue(unit, r.values[metric]),
    }));
  const options = [
    ...chosen.filter((v) => !found.some((o) => o.value === v)).map((v) => ({ value: v, label: v })),
    ...found,
  ];
  const label = labelOf(ds, dimension);
  const picker = (trigger: React.ReactElement) => (
    <OptionPicker
      label={label}
      trigger={trigger}
      options={options}
      value={chosen}
      onValueChange={onChange}
      hintLabel={labelOf(ds, metric)}
      defaultOpen={pending}
    />
  );
  return (
    <FilterChip
      label={label}
      value={
        chosen.length === 0
          ? "any"
          : listed(chosen.map((v) => options.find((o) => o.value === v)?.label ?? v))
      }
      onRemove={() => (chosen.length === 0 ? onCancel() : onChange([]))}
      edit={picker}
    />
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
  const name = labelOf(ds, metric);
  const split = chart.series.some((s) => s.context);
  const legend =
    chart.series.length > 1 && !split ? (
      <Legend
        series={chart.series.map((s) => ({
          id: s.id,
          label: s.label,
          tone: s.tone,
          mark: s.previous ? ("dash" as const) : ("line" as const),
        }))}
      />
    ) : null;
  if (chart.kind === "bar") {
    const by = (definition.dimensions ?? []).map((d) => labelOf(ds, d).toLowerCase()).join(" and ");
    return (
      <RankedBars
        className={RANKED_NEUTRAL}
        label={`${name} by ${by}`}
        head={{
          label: (definition.dimensions ?? []).map((d) => labelOf(ds, d)).join(", "),
          value: name,
        }}
        rows={rankedRows(definition, ds, result, metric).map((r) => ({
          label: r.label,
          value: r.value,
          previous: r.previous,
          display: r.display,
          delta: r.change ? (
            <Delta value={r.change.value} unit={r.change.unit} better={r.change.better} quiet />
          ) : undefined,
        }))}
      />
    );
  }
  return (
    <>
      {legend}
      <TimeSeriesChart
        label={`${name} per ${result.granularity ?? "slot"}`}
        buckets={chart.buckets.map((b) => bucketText(b, result.granularity))}
        series={chart.series.map((s) => ({
          id: s.id,
          label: s.label,
          tone: s.tone,
          values: s.values,
          ...(s.previous
            ? { variant: "ghost" as const }
            : s.context
              ? { variant: "context" as const }
              : {}),
        }))}
        endLabels={split}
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

/** A report: its definition as a line of menus over the numbers it answers now. */
export function ReportPage({ id, onSaved, onRemoved }: ReportPageProps) {
  const isNew = id === NEW_REPORT;
  const catalog = useQuery(reportCatalogQuery());
  const saved = useQuery({ ...reportQuery(id), enabled: !isNew });
  const report = saved.data;
  const [definition, setDefinition] = useState<ReportQuery>(DEFAULT_DEFINITION);
  const [dialog, setDialog] = useState<"create" | "details" | "delete" | null>(null);
  const [chartMetric, setChartMetric] = useState("");
  const [adding, setAdding] = useState("");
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

  const set = (next: ReportQuery) => {
    if (adding && !next.filters?.[adding]) setAdding("");
    setDefinition(next);
  };
  const charted = definition.metrics.includes(chartMetric)
    ? chartMetric
    : (definition.metrics[0] ?? "");
  const result = run.data;
  const heroChange = result
    ? totalChange(ds, result.totals, result.previous_totals, charted)
    : null;
  const columns = reportColumns(definition, ds, result ?? {});
  const tableColumns: Column<ReportRow & { index: number }>[] = columns.map((c) => ({
    id: c.id,
    header: c.header,
    mono: c.kind !== "dimension",
    align: c.kind === "metric" ? "end" : "start",
    cell: (row) => {
      const text = cellText(c, row, result?.granularity);
      const d = cellChange(c, row);
      return d ? (
        <span className="inline-flex items-baseline justify-end gap-2">
          {text}
          <Delta value={d.value} unit={d.unit} better={d.better} quiet />
        </span>
      ) : (
        text
      );
    },
  }));
  const rows = (result?.rows ?? []).map((r, index) => ({ ...r, index }));
  const dims = definition.dimensions ?? [];
  const filtered = Object.keys(definition.filters ?? {});
  const unfiltered = (ds?.dimensions ?? []).filter(
    (d) => !filtered.includes(d.name) && d.name !== adding,
  );
  const now = Date.now();
  const chart = result ? (
    reportChart(definition, result, charted) && result.rows.length > 0 ? (
      <ReportChartView definition={definition} ds={ds} result={result} metric={charted} />
    ) : (
      <EmptyState
        icon={<ChartNoAxesColumn size={16} aria-hidden />}
        title={
          result.rows.length === 0
            ? "Nothing counted in this range."
            : "Split by a dimension or count by time to chart it."
        }
      />
    )
  ) : null;
  const custom = definition.start && definition.end;

  const copyDetails: Details = report
    ? { name: `${report.name} (copy)`, description: report.description, shared: false }
    : NO_DETAILS;
  const exportable = report && !report.builtin && apiSource() === "server";
  const save = () => update.mutate({ definition });

  const more =
    report?.editable || exportable ? (
      <Menu.Root>
        <Menu.Trigger render={<Button variant="ghost" aria-label="More actions" />}>
          <Ellipsis size={16} aria-hidden />
        </Menu.Trigger>
        <Menu.Popup align="end">
          {report?.editable ? (
            <>
              <Menu.Item onClick={() => setDialog("details")}>
                <Settings2 size={16} aria-hidden />
                Details
              </Menu.Item>
              <Menu.Item onClick={() => setDialog("create")}>
                <Copy size={16} aria-hidden />
                Save as copy
              </Menu.Item>
            </>
          ) : null}
          {exportable ? (
            <Menu.Item render={<a href={exportHref(report.id)} download />}>
              <Download size={16} aria-hidden />
              Export CSV
            </Menu.Item>
          ) : null}
          {report?.editable ? (
            <>
              <Menu.Separator />
              <Menu.Item variant="danger" onClick={() => setDialog("delete")}>
                <Trash2 size={16} aria-hidden />
                Delete
              </Menu.Item>
            </>
          ) : null}
        </Menu.Popup>
      </Menu.Root>
    ) : null;

  const primary = report?.editable ? (
    <Button variant="primary" disabled={!changed} loading={update.isPending} onClick={save}>
      <Save size={16} aria-hidden />
      Save
    </Button>
  ) : report ? (
    <Button onClick={() => setDialog("create")}>
      <Copy size={16} aria-hidden />
      Save as copy
    </Button>
  ) : isNew ? (
    <Button variant="primary" onClick={() => setDialog("create")}>
      <Save size={16} aria-hidden />
      Save report
    </Button>
  ) : null;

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
              onClick={save}
            >
              Save
            </Button>
          ) : isNew ? (
            <Button size="sm" variant="primary" onClick={() => setDialog("create")}>
              Save report
            </Button>
          ) : undefined
        }
        actions={
          <>
            <ApiRequestButton requests={reportRequests(id, report, changed)} />
            <RangePicker
              presets={reportPresets(now)}
              value={custom ? "custom" : ((definition.window ?? "7d") as ReportWindow)}
              min={reportPickable(now).min}
              max={reportPickable(now).max}
              range={
                custom
                  ? {
                      from: toFormTime(definition.start ?? ""),
                      to: toFormTime(definition.end ?? ""),
                    }
                  : undefined
              }
              onValueChange={(window) => set(setRange(definition, { window }))}
              onRangeChange={(next) =>
                set(
                  setRange(definition, {
                    start: fromFormTime(next.from),
                    end: fromFormTime(next.to),
                  }),
                )
              }
            />
            {more}
            {primary}
          </>
        }
      />
      <Toolbar
        end={
          <Segmented
            label="Compare"
            value={definition.compare === "previous_period" ? "on" : "off"}
            onValueChange={(v) => set(setCompare(definition, v === "on"))}
            options={[
              { value: "on", label: "Previous period" },
              { value: "off", label: "Off" },
            ]}
          />
        }
      >
        <DefinitionBar label="Report definition" className={DEFINITION_STACK}>
          <DatasetMenu
            catalog={catalog.data}
            ds={ds}
            onChange={(next) => set(changeDataset(definition, next))}
          />
          <OptionPicker
            label="Metrics"
            trigger={
              <DefinitionItem
                label="Metrics"
                value={listed(definition.metrics.map((m) => labelOf(ds, m)))}
              />
            }
            options={(ds?.metrics ?? []).map((m) => ({
              value: m.name,
              label: m.label,
              group: m.group,
              hint: m.unit ? UNIT_HINT[m.unit] : undefined,
            }))}
            value={definition.metrics}
            min={1}
            onValueChange={(next) => set(setMetrics(definition, next))}
          />
          <OptionPicker
            label="Split by"
            trigger={
              <DefinitionItem
                label="Split by"
                value={dims.length > 0 ? listed(dims.map((d) => labelOf(ds, d))) : "None"}
              />
            }
            options={(ds?.dimensions ?? []).map((d) => ({ value: d.name, label: d.label }))}
            value={dims}
            hintLabel={`Up to ${MAX_DIMENSIONS}`}
            onValueChange={(next) => set(setDimensions(definition, next))}
          />
          <GranularityMenu
            dataset={definition.dataset}
            value={definition.granularity}
            onChange={(g) => set(setGranularity(definition, g))}
          />
        </DefinitionBar>
        {(adding && !filtered.includes(adding) ? [...filtered, adding] : filtered).map((d) => (
          <FilterPicker
            key={d}
            definition={definition}
            ds={ds}
            dimension={d}
            metric={charted}
            pending={d === adding}
            onChange={(values) => set(setFilter(definition, d, values))}
            onCancel={() => setAdding("")}
          />
        ))}
        {unfiltered.length > 0 ? (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Filter" />} />
            <Menu.Popup align="start">
              {unfiltered.map((d) => (
                <Menu.Item key={d.name} onClick={() => setAdding(d.name)}>
                  {d.label}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        ) : null}
      </Toolbar>
      {run.isError ? (
        <Alert tone="fail" title="The report did not run.">
          {run.error.message}
        </Alert>
      ) : null}
      {definition.metrics.length > 1 ? (
        <Metrics
          aria-busy={!result || run.isPlaceholderData}
          columns={Math.min(definition.metrics.length, 5)}
        >
          {definition.metrics.map((m) => {
            const d = result ? totalChange(ds, result.totals, result.previous_totals, m) : null;
            const hero = result ? heroValue(ds, result.totals, m) : { value: "-" };
            return (
              <Metric
                key={m}
                label={labelOf(ds, m)}
                value={hero.value}
                unit={hero.unit}
                detail={d ? <Delta value={d.value} unit={d.unit} better={d.better} /> : " "}
                onSelect={() => setChartMetric(m)}
                selected={m === charted}
              />
            );
          })}
        </Metrics>
      ) : null}
      {result && definition.metrics.length === 1 ? (
        <MetricHero
          label={labelOf(ds, charted)}
          value={heroValue(ds, result.totals, charted).value}
          unit={heroValue(ds, result.totals, charted).unit}
          change={
            heroChange ? (
              <>
                <Delta value={heroChange.value} unit={heroChange.unit} better={heroChange.better} />
                {`from ${totalText(ds, result.previous_totals, charted)}`}
              </>
            ) : undefined
          }
          aria-busy={run.isPlaceholderData}
        >
          {chart}
        </MetricHero>
      ) : result ? (
        <Card padded aria-busy={run.isPlaceholderData}>
          {chart}
        </Card>
      ) : null}
      <Card
        title="Rows"
        aside={result ? <p>{`${rows.length} ${rows.length === 1 ? "row" : "rows"}`}</p> : undefined}
      >
        <DataTable
          bare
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
      </Card>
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
        <>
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
          <DeleteDialog
            report={report}
            open={dialog === "delete"}
            onOpenChange={(open) => setDialog(open ? "delete" : null)}
            onRemoved={onRemoved}
          />
        </>
      ) : null}
    </>
  );
}
