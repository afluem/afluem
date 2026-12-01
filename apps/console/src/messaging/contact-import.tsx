import {
  Alert,
  Avatar,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  FileAttachment,
  FileDrop,
  Loader,
  Message,
  Metric,
  Metrics,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  Readout,
  type ReadoutItem,
  Select,
  Thread,
  useLink,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, CloudOff } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import {
  ApiError,
  api,
  type ContactField,
  type ContactImport,
  type ContactImportRow,
  type ContactImportSkip,
} from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { contactImportQuery, topicsQuery } from "../queries.ts";
import { TopicChoices } from "./contacts.tsx";
import {
  CONTACT_FIELDS,
  CONTACT_IMPORT_PATH,
  contactImportPath,
  FIELD_LABEL,
  SKIP_WORD,
} from "./contacts-model.ts";
import { CONTACTS_PATH, hhmm, when } from "./messaging-model.ts";

const mono = (text: string) => <span className="af-mono">{text}</span>;

const plural = (n: number, one: string, many: string) =>
  `${formatCount(n)} ${n === 1 ? one : many}`;

function list(items: ReactNode[]): ReactNode {
  if (items.length <= 1) return items[0] ?? null;
  return items.flatMap((item, k) => [
    k === 0 ? null : k === items.length - 1 ? " and " : ", ",
    <span key={String(k)}>{item}</span>,
  ]);
}

const rowsLine = (rows: ContactImportRow[], total: number) => {
  const shown = rows.slice(0, 3).map((r) => (r.value ? mono(r.value) : "one empty cell"));
  return total > shown.length ? [...shown, `${formatCount(total - shown.length)} more`] : shown;
};

export function readout(imp: ContactImport): ReadoutItem[] {
  const f = imp.findings;
  const mapped = imp.columns.filter((c) => c.field !== "ignore");
  const items: ReadoutItem[] = [
    {
      id: "new",
      tone: "ok",
      title: plural(f.new, "new contact", "new contacts"),
      detail: "Not in the workspace yet.",
    },
  ];
  if (f.existing > 0)
    items.push({
      id: "existing",
      tone: "ok",
      title: plural(f.existing, "address is already a contact", "addresses are already contacts"),
      detail: "I update their names and add the topics, except a topic they left.",
    });
  if (f.duplicates > 0)
    items.push({
      id: "duplicates",
      tone: "warn",
      title: plural(f.duplicates, "duplicate row", "duplicate rows"),
      detail: (
        <>
          I kept the last row for each address. Rows{" "}
          {list(f.duplicate_rows.slice(0, 3).map((r) => mono(String(r.row))))}
          {f.duplicates > 3 ? ` and ${formatCount(f.duplicates - 3)} more` : ""}.
        </>
      ),
    });
  if (f.invalid > 0)
    items.push({
      id: "invalid",
      tone: "fail",
      title: plural(f.invalid, "invalid address", "invalid addresses"),
      detail: <>{list(rowsLine(f.invalid_rows, f.invalid))}. I left them out.</>,
    });
  if (f.suppressed > 0)
    items.push({
      id: "suppressed",
      tone: "warn",
      title: plural(f.suppressed, "suppressed address", "suppressed addresses"),
      detail: "I import them; no mail goes to them while their record stands.",
    });
  items.push({
    id: "columns",
    tone: "ok",
    title: plural(mapped.length, "column mapped", "columns mapped"),
    detail: (
      <>
        {list(
          imp.columns.map((c) =>
            c.field === "ignore" ? (
              <>{mono(c.name)} left out</>
            ) : (
              <>
                {mono(c.name)} to {c.field === "custom" ? "a custom field" : FIELD_LABEL[c.field]}
              </>
            ),
          ),
        )}
        .
      </>
    ),
  });
  return items;
}

const previewColumns = (imp: ContactImport): Column<number>[] =>
  imp.columns.map((c, k) => ({
    id: `c${k}`,
    header: c.name,
    mono: true,
    cell: (row) => c.samples[row] ?? "",
  }));

function Proposal({ imp }: { imp: ContactImport }) {
  const link = useLink();
  const queryClient = useQueryClient();
  const topics = useQuery(topicsQuery());
  const [fields, setFields] = useState<ContactField[]>(imp.columns.map((c) => c.field));
  const [picked, setPicked] = useState<string[]>([]);
  const emails = fields.filter((f) => f === "email").length;
  const proposedEmail = imp.columns.findIndex((c) => c.field === "email");
  const same = fields[proposedEmail] === "email" && emails === 1;
  const f = imp.findings;
  const total = f.new + f.existing;
  const confirm = useMutation({
    mutationFn: () =>
      api.confirmContactImport(imp.id, {
        columns: imp.columns.map((c, k) => ({ name: c.name, field: fields[k] ?? "ignore" })),
        topics: picked,
      }),
    onSuccess: async (done) => {
      queryClient.setQueryData(contactImportQuery(imp.id).queryKey, done);
      await queryClient.invalidateQueries({ queryKey: ["contacts"] });
      await queryClient.invalidateQueries({ queryKey: ["topics"] });
    },
  });
  const columns: Column<ContactImport["columns"][number]>[] = [
    { id: "name", header: "Column", width: 180, mono: true, cell: (c) => c.name },
    {
      id: "samples",
      header: "First values",
      cell: (c) => <span className="af-muted">{c.samples.filter(Boolean).join(", ") || "-"}</span>,
    },
    {
      id: "field",
      header: "Maps to",
      width: 190,
      cell: (c) => {
        const k = imp.columns.indexOf(c);
        return (
          <Select
            aria-label={`Field for ${c.name}`}
            value={fields[k]}
            onChange={(event) => {
              const value = event.currentTarget.value as ContactField;
              setFields((current) => current.map((x, i) => (i === k ? value : x)));
            }}
          >
            {CONTACT_FIELDS.map((field) => (
              <option key={field} value={field}>
                {FIELD_LABEL[field]}
              </option>
            ))}
          </Select>
        );
      },
    },
  ];
  return (
    <>
      <PageHeader
        crumbs="Contacts"
        title={imp.file_name}
        mono
        description={`${plural(imp.rows, "row", "rows")}, ${plural(imp.columns.length, "column", "columns")}`}
        actions={
          <>
            <Button render={(props) => link({ ...props, href: CONTACTS_PATH })}>Cancel</Button>
            <Button
              variant="primary"
              disabled={emails !== 1}
              loading={confirm.isPending}
              onClick={() => confirm.mutate()}
            >
              {same ? `Import ${plural(total, "contact", "contacts")}` : "Import contacts"}
            </Button>
          </>
        }
      />
      {confirm.isError ? (
        <Alert tone="fail" title="Nothing was imported.">
          {confirm.error.message}
        </Alert>
      ) : null}
      <div className="af-split">
        <div className="af-stack af-stack--loose">
          <Thread>
            <Message from="agent" time={hhmm(imp.created_at)}>
              <p>I read the file. Nothing is imported until you confirm.</p>
              <FileAttachment
                name={imp.file_name}
                detail={`${plural(imp.rows, "row", "rows")}, ${plural(imp.columns.length, "column", "columns")}`}
              >
                <DataTable
                  bare
                  layout="auto"
                  label={`First rows of ${imp.file_name}`}
                  columns={previewColumns(imp)}
                  rows={[0, 1, 2].filter((row) =>
                    imp.columns.some((c) => c.samples[row] !== undefined),
                  )}
                  rowKey={(row) => String(row)}
                />
              </FileAttachment>
              <Readout items={readout(imp)} />
            </Message>
          </Thread>
          <Card title="Columns">
            {emails !== 1 ? <Alert tone="warn" title="Exactly one column maps to Email." /> : null}
            <DataTable
              bare
              label="Columns"
              columns={columns}
              rows={imp.columns}
              rowKey={(c) => c.name}
            />
          </Card>
        </div>
        <Panel label="Import">
          <PanelSection title="Topics">
            <TopicChoices
              topics={(topics.data?.data ?? []).map((t) => t.name)}
              checked={picked}
              onChange={setPicked}
              label="Every contact gets"
            />
          </PanelSection>
          <PanelSection title="Summary">
            <PanelRow label="Adds">
              <b className="af-mono">{formatCount(f.new)}</b>
            </PanelRow>
            <PanelRow label="Updates">
              <span className="af-mono">{formatCount(f.existing)}</span>
            </PanelRow>
            <PanelRow label="Skips">
              <span className="af-mono">{formatCount(f.duplicates + f.invalid)}</span>
            </PanelRow>
          </PanelSection>
          <PanelSection title="Proposed by">
            <PanelRow
              label={
                <span className="af-author">
                  <Avatar kind="agent" />
                  Mapped by the agent
                </span>
              }
            >
              <span className="af-mono">{hhmm(imp.created_at)}</span>
            </PanelRow>
          </PanelSection>
        </Panel>
      </div>
    </>
  );
}

const SKIP_COLUMNS: Column<ContactImportRow & { reason: ContactImportSkip["reason"] }>[] = [
  { id: "row", header: "Row", width: 80, align: "end", mono: true, cell: (r) => String(r.row) },
  {
    id: "value",
    header: "Address",
    mono: true,
    cell: (r) => (r.value ? r.value : <span className="af-muted">Empty</span>),
  },
  { id: "reason", header: "Reason", width: 200, cell: (r) => SKIP_WORD[r.reason] },
];

function Result({ imp }: { imp: ContactImport }) {
  const link = useLink();
  const result = imp.result ?? { added: 0, updated: 0, skipped: [] };
  const skipped = result.skipped
    .flatMap((s) => s.rows.map((r) => ({ ...r, reason: s.reason })))
    .sort((a, b) => a.row - b.row);
  const dupes = skipped.filter((r) => r.reason === "duplicate").length;
  return (
    <>
      <PageHeader
        crumbs="Contacts"
        title={imp.file_name}
        mono
        description={`Imported by ${imp.confirmed_by ?? "-"}, ${when(imp.confirmed_at)} UTC`}
        actions={
          <Button render={(props) => link({ ...props, href: CONTACTS_PATH })}>All contacts</Button>
        }
      />
      <Metrics>
        <Metric label="Added" value={formatCount(result.added)} detail="New contacts" />
        <Metric label="Updated" value={formatCount(result.updated)} detail="Name and topics" />
        <Metric
          label="Skipped"
          value={formatCount(skipped.length)}
          detail={
            skipped.length > 0
              ? [
                  dupes > 0 ? `${formatCount(dupes)} duplicate` : "",
                  skipped.length - dupes > 0
                    ? `${formatCount(skipped.length - dupes)} invalid`
                    : "",
                ]
                  .filter(Boolean)
                  .join(", ")
              : "None"
          }
        />
      </Metrics>
      <div className="af-split">
        <Card title="Skipped" aside={<p>{formatCount(skipped.length)}</p>}>
          <DataTable
            bare
            label="Skipped rows"
            columns={SKIP_COLUMNS}
            rows={skipped}
            rowKey={(r) => String(r.row)}
            empty={
              <EmptyState icon={<Check size={16} aria-hidden />} title="Every row was imported." />
            }
          />
        </Card>
        <Panel label="Import">
          <PanelSection title="Topics">
            {imp.topics.length > 0 ? (
              imp.topics.map((t) => <PanelRow key={t} label={t} />)
            ) : (
              <PanelRow label="None" />
            )}
          </PanelSection>
          <PanelSection title="Columns">
            {imp.columns.map((c) => (
              <PanelRow key={c.name} label={mono(c.name)}>
                {FIELD_LABEL[c.field]}
              </PanelRow>
            ))}
          </PanelSection>
          <PanelSection title="Who">
            <PanelRow
              label={
                <span className="af-author">
                  <Avatar kind="agent" />
                  Mapped by the agent
                </span>
              }
            >
              <span className="af-mono">{hhmm(imp.created_at)}</span>
            </PanelRow>
            <PanelRow
              label={
                <span className="af-author">
                  <Avatar kind="person" name={imp.confirmed_by ?? ""} />
                  Confirmed by {imp.confirmed_by}
                </span>
              }
            >
              <span className="af-mono">{imp.confirmed_at ? hhmm(imp.confirmed_at) : "-"}</span>
            </PanelRow>
          </PanelSection>
        </Panel>
      </div>
    </>
  );
}

export function ContactImportPage({ id }: { id: string }) {
  const link = useLink();
  const imp = useQuery(contactImportQuery(id));
  const data = imp.data;

  useEffect(() => {
    document.title = `${data?.file_name ?? "Import"} - Contacts - afluem`;
  }, [data?.file_name]);

  if (imp.isError && !data) {
    const notFound = imp.error instanceof ApiError && imp.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Contacts" title="Import contacts" />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This import does not exist." : "The import did not load."}
          description={notFound ? undefined : failure(imp.error)}
          action={
            <Button size="sm" render={(props) => link({ ...props, href: CONTACT_IMPORT_PATH })}>
              Import contacts
            </Button>
          }
        />
      </>
    );
  }
  if (!data) return <PageHeader crumbs="Contacts" title="-" />;
  return data.status === "done" ? <Result imp={data} /> : <Proposal key={data.id} imp={data} />;
}

export function ContactImportStart({ onNavigate }: { onNavigate: (href: string) => void }) {
  const [file, setFile] = useState<{ name: string; detail: string }>();
  const queryClient = useQueryClient();
  const read = useMutation({
    mutationFn: async (picked: File) =>
      api.createContactImport({ file_name: picked.name, csv: await picked.text() }),
    onSuccess: (imp) => {
      queryClient.setQueryData(contactImportQuery(imp.id).queryKey, imp);
      onNavigate(contactImportPath(imp.id));
    },
  });

  useEffect(() => {
    document.title = "Import contacts - Contacts - afluem";
  }, []);

  return (
    <>
      <PageHeader crumbs="Contacts" title="Import contacts" />
      <div className="af-narrow af-stack af-stack--loose">
        {read.isError ? (
          <Alert tone="fail" title="The file was not read.">
            {read.error.message}
          </Alert>
        ) : null}
        <FileDrop
          label="Drop a CSV file here"
          accept=".csv,text/csv"
          file={file}
          onFiles={([picked]) => {
            if (!picked) return;
            setFile({
              name: picked.name,
              detail: `${formatCount(Math.ceil(picked.size / 1024))} KB`,
            });
            read.mutate(picked);
          }}
          onRemove={() => {
            setFile(undefined);
            read.reset();
          }}
        />
        {read.isPending ? <Loader label={`Reading ${file?.name ?? "the file"}`} /> : null}
      </div>
    </>
  );
}
