import { renderNewsletter } from "@afluem/email";
import {
  AuthorShare,
  Avatar,
  BarChart,
  type BarSeries,
  Button,
  Card,
  type Check,
  Checkbox,
  Checklist,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  Field,
  FilterChip,
  Input,
  Journey,
  JourneyAdd,
  JourneyBranch,
  JourneyEdge,
  JourneyExit,
  type JourneyFact,
  JourneyNode,
  JourneyPath,
  KeyValue,
  Legend,
  ListSearch,
  LoadMore,
  Menu,
  Metric,
  Metrics,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  Status,
  Tabs,
  Timeline,
  Toolbar,
  Tooltip,
  useLink,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CloudOff, Inbox, Pause, Play, Search, Zap } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import {
  ApiError,
  api,
  type JourneyCheck,
  type JourneyDetail,
  type JourneyEnrollment,
  type JourneyReport,
  type JourneyStep,
  type JourneyStepReport,
} from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { MESSAGES_PATH } from "../infrastructure/messages-model.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import {
  brandQuery,
  journeyChecksQuery,
  journeyEnrollmentsQuery,
  journeyQuery,
  journeyReportQuery,
} from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { contactPath } from "./contacts-model.ts";
import { EmailEditor } from "./email-body.tsx";
import { JourneyStatusWord } from "./journeys.tsx";
import {
  changeJourneyPageSearch,
  ENROLLMENT_STATE,
  ENROLLMENT_STATES,
  type JourneyPageSearch,
  type JourneyTab,
  journeyHref,
  journeyPath,
  journeyStepPath,
  nextOf,
  pending,
  STEP_KIND,
  stepLabel,
  stepTitle,
  TRIGGER_KIND,
  triggerText,
  withExit,
} from "./journeys-model.ts";
import {
  authorName,
  authorParts,
  emailProps,
  hhmm,
  JOURNEYS_PATH,
  rate,
  toImprove,
  when,
} from "./messaging-model.ts";

const PAGE = 25;
const ME = "Ana Souza";

const REVIEW_STATE = {
  waiting: { kind: "info", word: "Waiting" },
  approved: { kind: "ok", word: "Approved" },
  changes_requested: { kind: "warn", word: "Changes requested" },
} as const;

const started = (j: JourneyDetail) => j.status === "live" || j.status === "paused";

const percentOf = (part?: number, whole?: number) =>
  part === undefined || !whole ? "-" : `${rate(part / whole)}%`;

function statusLine(j: JourneyDetail) {
  if (j.status === "live" && pending(j))
    return `Version ${j.version} in draft, version ${j.live_version} live`;
  if (j.status === "live")
    return `Version ${j.live_version} live since ${when(j.activated_at)} UTC, ${formatCount(j.in_journey)} in it now`;
  if (j.status === "paused")
    return `Paused ${when(j.paused_at)} UTC by ${j.paused_by}, ${formatCount(j.in_journey)} holding`;
  if (j.status === "in_review") return `Version ${j.version}, ${triggerText(j.trigger)}`;
  return `Version ${j.version}, saved ${hhmm(j.updated_at)}`;
}

function by(name: string) {
  return name === "agent" ? <Avatar kind="agent" /> : <Avatar kind="person" name={name} />;
}

function useRefresh() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ["journeys"] });
}

function useJourneyChange(j: JourneyDetail | undefined, failed: string) {
  const refresh = useRefresh();
  const toast = useToast();
  return useMutation({
    mutationFn: (change: Omit<Parameters<typeof api.updateJourney>[1], "version">) => {
      if (!j) throw new Error("The journey did not load.");
      return api.updateJourney(j.id, { ...change, version: j.version });
    },
    onSuccess: () => refresh(),
    onError: (error: Error) => {
      void refresh();
      toast.add({ kind: "fail", title: failed, description: error.message });
    },
  });
}

function nodeFacts(
  j: JourneyDetail,
  s: JourneyStep,
  r: JourneyStepReport | undefined,
): JourneyFact[] | undefined {
  if (!r || !started(j)) return undefined;
  if (s.kind === "email")
    return [
      { value: formatCount(r.sent ?? 0), label: "sent" },
      { value: percentOf(r.opened, r.delivered), label: "opened" },
      { value: percentOf(r.clicked, r.delivered), label: "clicked" },
    ];
  if (s.kind === "wait") return [{ value: formatCount(r.here_now), label: "here now", here: true }];
  if (s.kind === "condition") return [{ value: formatCount(r.reached), label: "checked" }];
  return undefined;
}

function nodeDetail(s: JourneyStep) {
  if (s.kind === "email") return s.email?.from;
  if (s.kind === "condition" && s.condition?.kind === "event") return "Since it entered";
  return undefined;
}

function Canvas({
  j,
  report,
  selected,
  onSelect,
  onAddExit,
  adding,
}: {
  j: JourneyDetail;
  report?: JourneyReport;
  selected?: string;
  onSelect: (step: string) => void;
  onAddExit?: (from: string, path?: "yes" | "no") => void;
  adding: boolean;
}) {
  const stepReport = (id: string) => report?.steps.find((r) => r.step_id === id);
  const seen = new Set<string>();
  const add = (from: string, path?: "yes" | "no") =>
    onAddExit ? (
      <JourneyAdd label="Add an exit" disabled={adding} onClick={() => onAddExit(from, path)} />
    ) : null;
  const flow = (first: string | undefined, from: string, path?: "yes" | "no"): ReactNode[] => {
    const out: ReactNode[] = [];
    let id = first;
    let previous = from;
    let previousPath = path;
    while (id && !seen.has(id)) {
      seen.add(id);
      const s = j.steps.find((x) => x.id === id);
      if (!s) break;
      if (s.kind === "exit") {
        const r = stepReport(s.id);
        out.push(
          <JourneyExit
            key={s.id}
            label={s.exit_label ?? "Leave the journey"}
            count={r && started(j) ? formatCount(r.reached) : undefined}
          />,
        );
        return out;
      }
      out.push(
        <JourneyNode
          key={s.id}
          kind={STEP_KIND[s.kind]}
          by={s.by}
          title={stepTitle(j.steps, s)}
          detail={nodeDetail(s)}
          facts={nodeFacts(j, s, stepReport(s.id))}
          selected={selected === s.id}
          onSelect={() => onSelect(s.id)}
        />,
      );
      if (s.kind === "condition") {
        const r = stepReport(s.id);
        out.push(
          <JourneyBranch key={`${s.id}-branch`}>
            {(["yes", "no"] as const).map((answer) => {
              const to = nextOf(j.edges, s.id, answer);
              const count = r && started(j) ? `, ${formatCount(r[answer] ?? 0)}` : "";
              return (
                <JourneyPath key={answer} label={`${answer === "yes" ? "Yes" : "No"}${count}`}>
                  {to ? flow(to, s.id, answer) : add(s.id, answer)}
                </JourneyPath>
              );
            })}
          </JourneyBranch>,
        );
        return out;
      }
      previous = s.id;
      previousPath = undefined;
      const to = nextOf(j.edges, s.id);
      out.push(<JourneyEdge key={`${s.id}-edge`} />);
      if (!to) {
        out.push(<span key={`${s.id}-end`}>{add(previous, previousPath)}</span>);
        return out;
      }
      id = to;
    }
    return out;
  };
  const trigger =
    report && started(j) ? [{ value: formatCount(report.entered), label: "entered" }] : undefined;
  return (
    <Journey label={j.name}>
      <JourneyNode
        kind="Trigger"
        by={j.drafted_by}
        title={triggerText(j.trigger)}
        detail={`Topic ${j.topic}`}
        facts={trigger}
        selected={selected === "trigger"}
        onSelect={() => onSelect("trigger")}
      />
      <JourneyEdge />
      {flow(nextOf(j.edges, "trigger"), "trigger")}
    </Journey>
  );
}

function WaitForm({ j, s }: { j: JourneyDetail; s: JourneyStep }) {
  const [hours, setHours] = useState(String(s.wait_hours ?? 24));
  const toast = useToast();
  const change = useJourneyChange(j, "The wait was not saved.");
  useEffect(() => setHours(String(s.wait_hours ?? 24)), [s.wait_hours]);
  const value = Number(hours);
  const valid = Number.isInteger(value) && value >= 1 && value <= 8760;
  return (
    <form
      className="af-form"
      onSubmit={(event) => {
        event.preventDefault();
        if (!valid) return;
        change.mutate(
          {
            steps: j.steps.map((x) =>
              x.id === s.id
                ? { ...x, wait_hours: value, by: ME, updated_at: new Date().toISOString() }
                : x,
            ),
          },
          {
            onSuccess: (next) =>
              toast.add({ kind: "ok", title: `Saved the wait as version ${next.version}` }),
          },
        );
      }}
    >
      <Field
        label="Wait"
        error={valid ? undefined : "Write a whole number of hours, 1 to 8760"}
        help={
          valid && started(j)
            ? `Saves version ${j.version + 1}; contacts inside stay on version ${j.live_version}`
            : undefined
        }
      >
        <Input
          mono
          suffix="hours"
          inputMode="numeric"
          value={hours}
          onChange={(event) => setHours(event.currentTarget.value)}
        />
      </Field>
      <div className="af-row">
        <Button
          type="submit"
          size="sm"
          disabled={!valid || value === s.wait_hours}
          loading={change.isPending}
        >
          Save wait
        </Button>
      </div>
    </form>
  );
}

function StepPanel({
  j,
  s,
  report,
}: {
  j: JourneyDetail;
  s: JourneyStep;
  report?: JourneyStepReport;
}) {
  const link = useLink();
  const r = started(j) ? report : undefined;
  return (
    <Panel label="Step">
      <PanelSection title={`${stepLabel(j.steps, s)}`}>
        <PanelRow label="Last changed by" note={`${when(s.updated_at)} UTC`}>
          <span className="af-author">
            {by(s.by)}
            {authorName(s.by)}
          </span>
        </PanelRow>
        {s.kind === "email" && s.email ? (
          <>
            <PanelRow label="Subject">{s.email.subject || "-"}</PanelRow>
            <PanelRow label="From">
              <span className="af-mono">{s.email.from}</span>
            </PanelRow>
            <PanelRow label="Content">
              <Button
                size="sm"
                render={(props) => link({ ...props, href: journeyStepPath(j.id, s.id) })}
              >
                Open email
              </Button>
            </PanelRow>
          </>
        ) : null}
        {s.kind === "condition" ? <PanelRow label="Asks">{stepTitle(j.steps, s)}</PanelRow> : null}
      </PanelSection>
      {s.kind === "wait" ? (
        <PanelSection title="Settings">
          <WaitForm j={j} s={s} />
        </PanelSection>
      ) : null}
      {r ? (
        <PanelSection title="Since it was turned on">
          <PanelRow label="Reached">
            <span className="af-mono">{formatCount(r.reached)}</span>
          </PanelRow>
          <PanelRow label="Here now">
            <span className="af-mono">{formatCount(r.here_now)}</span>
          </PanelRow>
          {r.sent !== undefined ? (
            <>
              <PanelRow label="Sent">
                <span className="af-mono">{formatCount(r.sent)}</span>
              </PanelRow>
              <PanelRow label="Opened">
                <span className="af-mono">{`${formatCount(r.opened ?? 0)} ${percentOf(r.opened, r.delivered)}`}</span>
              </PanelRow>
              <PanelRow label="Clicked">
                <span className="af-mono">{`${formatCount(r.clicked ?? 0)} ${percentOf(r.clicked, r.delivered)}`}</span>
              </PanelRow>
            </>
          ) : null}
          {r.yes !== undefined ? (
            <>
              <PanelRow label="Yes">
                <span className="af-mono">{formatCount(r.yes)}</span>
              </PanelRow>
              <PanelRow label="No">
                <span className="af-mono">{formatCount(r.no ?? 0)}</span>
              </PanelRow>
            </>
          ) : null}
          <PanelRow label="Left here">
            <span className="af-mono">{formatCount(r.left)}</span>
          </PanelRow>
        </PanelSection>
      ) : null}
    </Panel>
  );
}

function History({ j }: { j: JourneyDetail }) {
  return (
    <Timeline
      flush
      items={j.history.map((h, k) => ({
        id: `${h.at}-${k}`,
        lead: by(h.by),
        title: h.title,
        detail: h.detail,
        time: when(h.at),
      }))}
    />
  );
}

function JourneyPanel({ j }: { j: JourneyDetail }) {
  return (
    <Panel label="Journey">
      <PanelSection title="Trigger">
        <PanelRow label="Starts on" note={TRIGGER_KIND[j.trigger.kind]}>
          {triggerText(j.trigger)}
        </PanelRow>
        <PanelRow label="Topic">{j.topic}</PanelRow>
        {j.goal ? (
          <PanelRow label="Goal">
            <span className="af-mono">{j.goal}</span>
          </PanelRow>
        ) : null}
        <PanelRow label="A week" note="Last 4 weeks">
          <span className="af-mono">{formatCount(j.enters_per_week)}</span>
        </PanelRow>
      </PanelSection>
      <PanelSection title="Who shaped it">
        <History j={j} />
      </PanelSection>
    </Panel>
  );
}

function CanvasTab({
  j,
  search,
  onSearchChange,
}: {
  j: JourneyDetail;
  search: JourneyPageSearch;
  onSearchChange: (next: JourneyPageSearch) => void;
}) {
  const report = useQuery({ ...journeyReportQuery(j.id), enabled: started(j) });
  const change = useJourneyChange(j, "The exit was not added.");
  const s = j.steps.find((x) => x.id === search.step);
  const editable = j.status !== "paused";
  return (
    <div className="af-split">
      <Canvas
        j={j}
        report={report.data}
        selected={search.step}
        onSelect={(step) => onSearchChange({ step: step === search.step ? undefined : step })}
        onAddExit={
          editable
            ? (from, path) => change.mutate(withExit(j, from, path, ME, new Date().toISOString()))
            : undefined
        }
        adding={change.isPending}
      />
      {s ? (
        <StepPanel j={j} s={s} report={report.data?.steps.find((r) => r.step_id === s.id)} />
      ) : (
        <JourneyPanel j={j} />
      )}
    </div>
  );
}

function CheckAction({ j, check }: { j: JourneyDetail; check: JourneyCheck }) {
  const change = useJourneyChange(j, `${check.action?.label ?? "The action"} did not run.`);
  const action = check.action;
  if (!action || action.kind === "add_domain") return null;
  const run = () => {
    if (action.kind === "add_exit") {
      const [from, path] = action.value.split(":");
      change.mutate(
        withExit(
          j,
          from ?? "",
          path === "yes" || path === "no" ? path : undefined,
          ME,
          new Date().toISOString(),
        ),
      );
      return;
    }
    change.mutate({
      steps: j.steps.map((s) =>
        s.email
          ? {
              ...s,
              email: { ...s.email, fallbacks: { ...s.email.fallbacks, [action.value]: "there" } },
            }
          : s,
      ),
    });
  };
  return (
    <Button size="sm" loading={change.isPending} onClick={run}>
      {action.label}
    </Button>
  );
}

function ChecksTab({
  j,
  includeExisting,
  onIncludeExisting,
}: {
  j: JourneyDetail;
  includeExisting: boolean;
  onIncludeExisting: (on: boolean) => void;
}) {
  const checks = useQuery(journeyChecksQuery(j.id));
  const link = useLink();
  const c = checks.data;
  const groups = c
    ? toImprove(c.groups).map((g) => ({
        id: g.id,
        title: g.title,
        checks: g.checks.map((check): Check => {
          const step = check.step_id;
          return {
            id: check.id,
            status: check.status,
            title: check.title,
            detail: check.detail,
            value: check.value,
            action: check.action ? (
              <CheckAction j={j} check={check} />
            ) : step && check.status !== "ok" ? (
              <Button
                size="sm"
                render={(props) => link({ ...props, href: journeyHref(j.id, "journey", { step }) })}
              >
                Show step
              </Button>
            ) : undefined,
          };
        }),
      }))
    : [];
  const review = j.review;
  const emails = j.steps.filter((s) => s.kind === "email");
  return (
    <div className="af-split">
      {checks.isError && !c ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The checks did not run."
          description={failure(checks.error)}
        />
      ) : (
        <Checklist
          label="Checks"
          aria-busy={!c || checks.isFetching}
          groups={groups}
          meta={c ? `Version ${c.version}, checked ${when(c.checked_at)} UTC` : "-"}
          action={
            <Button size="sm" loading={checks.isFetching} onClick={() => void checks.refetch()}>
              Run again
            </Button>
          }
        />
      )}
      <Panel label="Review and turn on">
        <PanelSection title="Review">
          {review ? (
            <>
              <PanelRow
                label={
                  <span className="af-author">
                    <Avatar kind="person" name={review.reviewer} />
                    <b>{review.reviewer}</b> reviewer
                  </span>
                }
              >
                <Status status={REVIEW_STATE[review.state].kind}>
                  {REVIEW_STATE[review.state].word}
                </Status>
              </PanelRow>
              <PanelRow
                label={
                  <span className="af-author">
                    <Avatar kind="person" name={review.requested_by} />
                    <b>{review.requested_by}</b> {`asked, ${hhmm(review.requested_at)}`}
                  </span>
                }
              />
            </>
          ) : (
            <PanelRow label="Review">Not requested</PanelRow>
          )}
          {j.drafted_from ? (
            <PanelRow
              label={
                <span className="af-author">
                  <Avatar kind="agent" />
                  {`Agent built it from ${j.drafted_from}`}
                </span>
              }
            />
          ) : null}
        </PanelSection>
        <PanelSection title="Who enters">
          <PanelRow label="When it turns on">
            <b className="af-mono">{formatCount(includeExisting ? j.enters_now : 0)}</b>
          </PanelRow>
          <PanelRow label="From then on, a week" note="As in the last 4 weeks">
            <span className="af-mono">{formatCount(j.enters_per_week)}</span>
          </PanelRow>
          {j.trigger.kind === "topic_added" ? (
            <Checkbox
              label={`Add the ${formatCount(j.enters_now)} who have the topic now`}
              checked={includeExisting}
              onChange={(event) => onIncludeExisting(event.currentTarget.checked)}
            />
          ) : null}
        </PanelSection>
        <PanelSection title="Summary">
          <PanelRow label="Trigger">{triggerText(j.trigger)}</PanelRow>
          <PanelRow label="Topic">{j.topic}</PanelRow>
          <PanelRow label="Emails">
            <span className="af-mono">{emails.length}</span>
          </PanelRow>
        </PanelSection>
        <PanelSection title="Who wrote them">
          <AuthorShare parts={authorParts(emails.flatMap((x) => x.email?.blocks ?? []))} />
        </PanelSection>
      </Panel>
    </div>
  );
}

const ENTRY_SERIES: BarSeries[] = [{ id: "entered", label: "Entered", tone: "neutral" }];

function ReportTab({ j }: { j: JourneyDetail }) {
  const report = useQuery(journeyReportQuery(j.id));
  const r = report.data;
  if (report.isError && !r) {
    return (
      <EmptyState
        icon={<CloudOff size={16} aria-hidden />}
        title="The report did not load."
        description={failure(report.error)}
      />
    );
  }
  const rows = r?.steps ?? [];
  const titleOf = (id: string) => {
    const x = j.steps.find((y) => y.id === id);
    return x ? stepTitle(j.steps, x) : id;
  };
  const ends = rows.flatMap((row) => {
    const out: { id: string; where: string; why: string; count: number }[] = [];
    if (row.kind === "exit" && row.reached > 0)
      out.push({
        id: `${row.step_id}-done`,
        where: titleOf(row.step_id),
        why: "Completed",
        count: row.reached,
      });
    if (row.here_now > 0)
      out.push({
        id: `${row.step_id}-here`,
        where: titleOf(row.step_id),
        why: "Here now",
        count: row.here_now,
      });
    if (row.left > 0)
      out.push({
        id: `${row.step_id}-left`,
        where: titleOf(row.step_id),
        why: "Left here",
        count: row.left,
      });
    return out;
  });
  const columns: Column<JourneyStepReport>[] = [
    {
      id: "step",
      header: "Step",
      cell: (row) => {
        const s = j.steps.find((x) => x.id === row.step_id);
        return s ? stepTitle(j.steps, s) : row.step_id;
      },
      detail: (row) => {
        const s = j.steps.find((x) => x.id === row.step_id);
        return s ? stepLabel(j.steps, s) : undefined;
      },
    },
    {
      id: "reached",
      header: "Reached",
      width: 96,
      align: "end",
      mono: true,
      cell: (row) => formatCount(row.reached),
    },
    {
      id: "here",
      header: "Here now",
      width: 96,
      align: "end",
      mono: true,
      cell: (row) => formatCount(row.here_now),
    },
    {
      id: "opened",
      header: "Opened",
      width: 90,
      align: "end",
      mono: true,
      cell: (row) => (row.sent === undefined ? "-" : percentOf(row.opened, row.delivered)),
    },
    {
      id: "clicked",
      header: "Clicked",
      width: 90,
      align: "end",
      mono: true,
      cell: (row) => (row.sent === undefined ? "-" : percentOf(row.clicked, row.delivered)),
    },
    {
      id: "left",
      header: "Left here",
      width: 96,
      align: "end",
      mono: true,
      cell: (row) =>
        row.kind === "exit" ? (
          <span className="af-muted">{`${formatCount(row.reached)} done`}</span>
        ) : (
          formatCount(row.left)
        ),
    },
  ];
  return (
    <div className="af-stack af-stack--loose">
      <Metrics aria-busy={!r}>
        <Metric
          label="Entered"
          value={r ? formatCount(r.entered) : "-"}
          detail={
            r && r.converted !== undefined
              ? `${percentOf(r.converted, r.entered)} converted, ${j.goal}`
              : r
                ? `Version ${r.version} live`
                : ""
          }
        />
        <Metric
          label="In progress"
          value={r ? formatCount(r.in_progress) : "-"}
          detail={j.status === "paused" ? "Holding while paused" : r ? "Waiting at a step" : ""}
        />
        <Metric
          label="Completed"
          value={r ? formatCount(r.completed) : "-"}
          detail={r && r.entered > 0 ? `${percentOf(r.completed, r.entered)} reached an exit` : ""}
        />
        <Metric
          label="Left early"
          value={r ? formatCount(r.exited) : "-"}
          detail={r ? "Unsubscribed or suppressed" : ""}
        />
      </Metrics>
      <div className="af-columns af-columns--lead">
        <Card title="Entered by day, last 14 days" aside={<Legend series={ENTRY_SERIES} />}>
          {r && !r.entries_by_day.some((d) => d.entered > 0) ? (
            <EmptyState
              icon={<Inbox size={16} aria-hidden />}
              title="No contact entered in 14 days."
            />
          ) : (
            <BarChart
              label="Contacts that entered the journey each day of the last 14"
              series={ENTRY_SERIES}
              data={(r?.entries_by_day ?? []).map((d) => ({
                label: d.day.slice(5),
                title: d.day,
                values: [d.entered],
              }))}
              every={3}
            />
          )}
        </Card>
        <Card title="Where they are">
          <DataTable
            bare
            label="Where they are"
            columns={[
              { id: "where", header: "Step", cell: (e) => e.where, detail: (e) => e.why },
              {
                id: "count",
                header: "Contacts",
                width: 96,
                align: "end",
                mono: true,
                cell: (e) => formatCount(e.count),
              },
            ]}
            rows={ends}
            rowKey={(e) => e.id}
            empty={
              r ? (
                <EmptyState icon={<Inbox size={16} aria-hidden />} title="No contact yet." />
              ) : undefined
            }
          />
        </Card>
      </div>
      <Card title="Steps">
        <DataTable
          bare
          label="Steps"
          columns={columns}
          rows={rows}
          rowKey={(row) => row.step_id}
          rowHref={(row) =>
            row.kind === "email"
              ? journeyStepPath(j.id, row.step_id)
              : journeyHref(j.id, "journey", { step: row.step_id })
          }
        />
      </Card>
    </div>
  );
}

function ContactsTab({
  j,
  search,
  onSearchChange,
}: {
  j: JourneyDetail;
  search: JourneyPageSearch;
  onSearchChange: (next: JourneyPageSearch) => void;
}) {
  const wanted = search.page ?? 1;
  const go = (changes: Partial<JourneyPageSearch>) =>
    onSearchChange(changeJourneyPageSearch(search, changes));
  const list = useInfiniteQuery(
    journeyEnrollmentsQuery(j.id, { q: search.q, state: search.state, step: search.step }),
  );
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;
  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);
  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE) ?? [];
  const first = data?.pages[0];
  const counts = first?.counts;
  const total = first?.total ?? 0;
  const stepOf = (id: string) => j.steps.find((s) => s.id === id);
  const columns: Column<JourneyEnrollment>[] = [
    {
      id: "person",
      header: "Person",
      cell: (e) => e.name ?? e.email,
      detail: (e) => (e.name ? e.email : undefined),
    },
    {
      id: "state",
      header: "State",
      width: 140,
      cell: (e) => (
        <Status status={ENROLLMENT_STATE[e.state].kind}>{ENROLLMENT_STATE[e.state].word}</Status>
      ),
    },
    {
      id: "step",
      header: "Step",
      width: 240,
      cell: (e) => {
        const s = stepOf(e.step_id);
        return s ? stepTitle(j.steps, s) : e.step_id;
      },
      detail: (e) => {
        const s = stepOf(e.step_id);
        return s ? `${stepLabel(j.steps, s)}, version ${e.version}` : `Version ${e.version}`;
      },
    },
    {
      id: "entered",
      header: "Entered, UTC",
      width: 130,
      align: "end",
      mono: true,
      cell: (e) => when(e.entered_at),
    },
    {
      id: "next",
      header: "Goes on, UTC",
      width: 130,
      align: "end",
      mono: true,
      cell: (e) =>
        e.next_at ? (
          when(e.next_at)
        ) : e.finished_at ? (
          <span className="af-muted">{`ended ${when(e.finished_at)}`}</span>
        ) : (
          "-"
        ),
    },
  ];
  const picked = search.step ? stepOf(search.step) : undefined;
  return (
    <>
      <Toolbar>
        <ListSearch
          value={search.q ?? ""}
          onSearch={(q) => go({ q })}
          label="Search name or email"
        />
        {search.state ? (
          <FilterChip
            label="State"
            value={ENROLLMENT_STATE[search.state].word}
            onRemove={() => go({ state: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="State" />} />
            <Menu.Popup align="start">
              {ENROLLMENT_STATES.map((state) => (
                <Menu.Item key={state} onClick={() => go({ state })}>
                  {ENROLLMENT_STATE[state].word}
                  <span className="af-mono">{counts ? formatCount(counts[state]) : "-"}</span>
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
        {picked ? (
          <FilterChip
            label="Step"
            value={stepTitle(j.steps, picked)}
            onRemove={() => go({ step: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Step" />} />
            <Menu.Popup align="start">
              {j.steps
                .filter((s) => s.kind !== "condition")
                .map((s) => (
                  <Menu.Item key={s.id} onClick={() => go({ step: s.id })}>
                    {`${stepLabel(j.steps, s)}: ${stepTitle(j.steps, s)}`}
                  </Menu.Item>
                ))}
            </Menu.Popup>
          </Menu.Root>
        )}
      </Toolbar>
      <DataTable
        label="Contacts in the journey"
        columns={columns}
        rows={rows}
        rowKey={(e) => e.contact_id}
        rowHref={(e) => contactPath(e.contact_id)}
        rowNavigation
        pending={isPlaceholderData}
        {...(data
          ? {}
          : placeholder(
              columns.map(({ detail: _d, ...c }) => c),
              PAGE,
            ))}
        empty={
          data ? (
            <EmptyState
              icon={<Search size={16} aria-hidden />}
              title={
                search.q ? `No contact matches "${search.q}".` : "No contact matches these filters."
              }
            />
          ) : undefined
        }
        footer={
          data && total > 0 ? (
            <LoadMore
              shown={rows.length}
              total={total}
              step={PAGE}
              loading={isFetchingNextPage || (loaded < wanted && hasNextPage)}
              onLoadMore={() => go({ page: wanted + 1 })}
            />
          ) : undefined
        }
      />
    </>
  );
}

function EmailStep({ j, s }: { j: JourneyDetail; s: JourneyStep }) {
  const brand = useQuery(brandQuery());
  const report = useQuery({ ...journeyReportQuery(j.id), enabled: started(j) });
  const r = report.data?.steps.find((x) => x.step_id === s.id);
  const e = s.email;
  if (!e) return null;
  return (
    <div className="af-split">
      <EmailEditor
        n={{
          subject: e.subject,
          preview_text: e.preview_text,
          from: e.from,
          blocks: e.blocks,
          topic: j.topic,
          drafted_by: s.by,
        }}
        brand={brand.data}
      />
      <Panel label="Email settings">
        <PanelSection title={stepLabel(j.steps, s)}>
          <PanelRow label="Subject">{e.subject || "-"}</PanelRow>
          <PanelRow label="From">
            <span className="af-mono">{e.from}</span>
          </PanelRow>
          <PanelRow label="Topic">{j.topic}</PanelRow>
          <PanelRow label="Fallback" note="{first_name}">
            {e.fallbacks.first_name ? `"${e.fallbacks.first_name}"` : "None"}
          </PanelRow>
        </PanelSection>
        {r && started(j) ? (
          <PanelSection title="Since it was turned on">
            <PanelRow label="Sent">
              <span className="af-mono">{formatCount(r.sent ?? 0)}</span>
            </PanelRow>
            <PanelRow label="Opened">
              <span className="af-mono">{percentOf(r.opened, r.delivered)}</span>
            </PanelRow>
            <PanelRow label="Clicked">
              <span className="af-mono">{percentOf(r.clicked, r.delivered)}</span>
            </PanelRow>
          </PanelSection>
        ) : null}
        <PanelSection title="Who wrote it">
          <AuthorShare parts={authorParts(e.blocks)} />
        </PanelSection>
      </Panel>
    </div>
  );
}

export interface JourneyPageProps {
  id: string;
  tab: JourneyTab;
  step?: string;
  search?: JourneyPageSearch;
  onSearchChange?: (next: JourneyPageSearch) => void;
  onNavigate: (href: string) => void;
}

export function JourneyPage({
  id,
  tab,
  step,
  search = {},
  onSearchChange = () => {},
  onNavigate,
}: JourneyPageProps) {
  const journey = useQuery(journeyQuery(id));
  const j = journey.data;
  const reviewable = j ? j.status === "in_review" || pending(j) : false;
  const checks = useQuery({ ...journeyChecksQuery(id), enabled: Boolean(j) });
  const link = useLink();
  const toast = useToast();
  const refresh = useRefresh();
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [includeExisting, setIncludeExisting] = useState(false);

  useEffect(() => {
    document.title = `${j?.name ?? "Journey"} - afluem`;
  }, [j?.name]);

  const review = useMutation({
    mutationFn: (status: "draft" | "in_review") => {
      if (!j) throw new Error("The journey did not load.");
      return api.updateJourney(id, { version: j.version, status });
    },
    onSuccess: async (next) => {
      toast.add({
        kind: "ok",
        title: next.status === "in_review" ? "Review requested" : "Changes requested",
      });
      await refresh();
      if (next.status === "in_review") onNavigate(journeyPath(id, "checks"));
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The journey did not change.", description: error.message }),
  });

  const activate = useMutation({
    mutationFn: async () => {
      if (!j) throw new Error("The journey did not load.");
      const brand = await queryClient.fetchQuery(brandQuery());
      const emails = await Promise.all(
        j.steps
          .filter((s) => s.kind === "email" && s.email)
          .map(async (s) => {
            const e = s.email as NonNullable<JourneyStep["email"]>;
            const { html, text } = await renderNewsletter(
              emailProps(
                {
                  subject: e.subject,
                  preview_text: e.preview_text,
                  blocks: e.blocks,
                  topic: j.topic,
                },
                brand,
              ),
            );
            return { step_id: s.id, html, text };
          }),
      );
      return api.activateJourney(id, {
        version: j.version,
        emails,
        ...(includeExisting ? { include_existing: true } : {}),
      });
    },
    onSuccess: async (next) => {
      setConfirming(false);
      toast.add({ kind: "ok", title: `${next.name} is live, version ${next.live_version}` });
      await refresh();
      onNavigate(journeyPath(id, "report"));
    },
    onError: async (error: Error) => {
      setConfirming(false);
      await refresh();
      toast.add({
        kind: "fail",
        title: "The journey was not turned on.",
        description: error.message,
      });
    },
  });

  const hold = useMutation({
    mutationFn: (action: "pause" | "resume") =>
      action === "pause" ? api.pauseJourney(id) : api.resumeJourney(id),
    onSuccess: async (next) => {
      toast.add({
        kind: "ok",
        title: next.status === "paused" ? `Paused ${next.name}` : `Resumed ${next.name}`,
      });
      await refresh();
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The journey did not change.", description: error.message }),
  });

  if (journey.isError && !j) {
    const missing = journey.error instanceof ApiError && journey.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Journeys" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={missing ? "This journey is not in this workspace." : "The journey did not load."}
          description={missing ? undefined : failure(journey.error)}
          action={
            <Button size="sm" render={(props) => link({ ...props, href: JOURNEYS_PATH })}>
              All journeys
            </Button>
          }
        />
      </>
    );
  }

  const results = checks.data?.groups.flatMap((g) => g.checks.map((c) => c.status)) ?? [];
  const failed = results.includes("fail");
  const toImproveCount = results.filter((s) => s !== "ok").length;
  const live = j ? started(j) : false;
  const shown: JourneyTab = !live && (tab === "report" || tab === "contacts") ? "journey" : tab;
  const s = step ? j?.steps.find((x) => x.id === step && x.kind === "email") : undefined;

  let actions: ReactNode = null;
  if (j) {
    const turnOn = reviewable ? (
      shown === "checks" ? (
        failed ? (
          <Tooltip content="A failed check blocks turning it on." describe>
            <Button variant="primary" focusableWhenDisabled disabled>
              <Zap size={16} aria-hidden />
              {pending(j) ? `Turn on version ${j.version}` : "Turn on"}
            </Button>
          </Tooltip>
        ) : (
          <Button
            variant="primary"
            disabled={!checks.data}
            loading={activate.isPending}
            onClick={() => setConfirming(true)}
          >
            <Zap size={16} aria-hidden />
            {pending(j) ? `Turn on version ${j.version}` : "Turn on"}
          </Button>
        )
      ) : (
        <Button
          variant="primary"
          render={(props) => link({ ...props, href: journeyPath(id, "checks") })}
        >
          Review
        </Button>
      )
    ) : null;
    if (j.status === "draft") {
      actions = (
        <Button
          variant="primary"
          loading={review.isPending}
          onClick={() => review.mutate("in_review")}
        >
          Request review
        </Button>
      );
    } else if (j.status === "in_review") {
      actions = (
        <>
          {shown === "checks" ? (
            <Button loading={review.isPending} onClick={() => review.mutate("draft")}>
              Request changes
            </Button>
          ) : null}
          {turnOn}
        </>
      );
    } else {
      actions = (
        <>
          <Button
            render={(props) =>
              link({ ...props, href: `${MESSAGES_PATH}${stringifySearch({ journey: id })}` })
            }
          >
            Messages
            <ArrowRight size={16} aria-hidden />
          </Button>
          {j.status === "live" ? (
            <Button loading={hold.isPending} onClick={() => hold.mutate("pause")}>
              <Pause size={16} aria-hidden />
              Pause
            </Button>
          ) : (
            <Button
              variant={turnOn ? "secondary" : "primary"}
              loading={hold.isPending}
              onClick={() => hold.mutate("resume")}
            >
              <Play size={16} aria-hidden />
              Resume
            </Button>
          )}
          {turnOn}
        </>
      );
    }
  }

  const tabs = [
    { id: "journey", label: "Journey", href: journeyPath(id) },
    { id: "checks", label: "Checks", href: journeyPath(id, "checks"), count: toImproveCount },
    ...(live
      ? [
          { id: "report", label: "Report", href: journeyPath(id, "report") },
          { id: "contacts", label: "Contacts", href: journeyPath(id, "contacts") },
        ]
      : []),
  ];
  const emailsCount = j?.steps.filter((x) => x.kind === "email").length ?? 0;
  const entersNow = j && includeExisting ? j.enters_now : 0;

  return (
    <>
      <PageHeader
        crumbs="Journeys"
        title={j?.name ?? "-"}
        description={
          j ? (
            <>
              {statusLine(j)} <JourneyStatusWord j={j} />
            </>
          ) : undefined
        }
        actions={actions}
      />
      <Tabs label="Journey" current={shown} tabs={tabs} />
      {!j ? (
        <div aria-busy="true" className="af-split" />
      ) : s ? (
        <EmailStep j={j} s={s} />
      ) : shown === "journey" ? (
        <CanvasTab j={j} search={search} onSearchChange={onSearchChange} />
      ) : shown === "checks" ? (
        <ChecksTab j={j} includeExisting={includeExisting} onIncludeExisting={setIncludeExisting} />
      ) : shown === "report" ? (
        <ReportTab j={j} />
      ) : (
        <ContactsTab j={j} search={search} onSearchChange={onSearchChange} />
      )}
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Popup>
          <Dialog.Body className="af-form">
            <Dialog.Title>{j ? `Turn on ${j.name}?` : "Turn on"}</Dialog.Title>
            <Dialog.Description>
              {j && pending(j)
                ? `New contacts enter version ${j.version}. The ${formatCount(j.in_journey)} inside stay on version ${j.live_version}.`
                : "Contacts get its emails from the moment it is on."}
            </Dialog.Description>
            <KeyValue
              wide
              items={[
                { label: "Enter now", value: formatCount(entersNow), mono: true },
                {
                  label: "Then, a week",
                  value: formatCount(j?.enters_per_week ?? 0),
                  mono: true,
                },
                { label: "Emails", value: String(emailsCount), mono: true },
              ]}
            />
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button
              variant="primary"
              loading={activate.isPending}
              onClick={() => activate.mutate()}
            >
              Turn on
            </Button>
          </Dialog.Footer>
        </Dialog.Popup>
      </Dialog.Root>
    </>
  );
}
