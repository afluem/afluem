import {
  Alert,
  Button,
  Card,
  Checkbox,
  type CheckGroup,
  Checklist,
  CodeBlock,
  type Column,
  DataTable,
  EmptyState,
  Field,
  Input,
  KeyValue,
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  RadioGroup,
  Status,
  Tabs,
  Tag,
  Timeline,
  type TimelineItem,
} from "@afluem/react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { CircleCheck, CircleX, Clock, CloudOff, ExternalLink, Inbox } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import {
  api,
  currentScenario,
  type ProviderAccessCheck,
  type ProviderConfigurationSet,
  type ProviderConnection,
  type ProviderCredentials,
  type ProviderDiscovery,
  type ProviderEvent,
  type ProviderEventRoute,
  type ProviderEventStream,
  type ProviderIdentity,
} from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { dash } from "../infrastructure/placeholder.tsx";
import { providerDiscoveryQuery, providerEventStreamQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { CopyValue } from "./provider.tsx";
import { REGION_HEALTH } from "./providers.tsx";
import {
  ACCESS_TABS,
  type AccessTab,
  accessHcl,
  accessHref,
  CONNECT_STEPS,
  type ConnectSearch,
  type ConnectStep,
  clock,
  count,
  INSTANCE_ROLE,
  PERMISSIONS,
  type Permission,
  POLICY_JSON,
  percentOf,
  queueUrlOf,
  quickCreateUrl,
  ROUTE_LABEL,
  STATUS_WORD,
  simulatorCommand,
  streamHcl,
  trustJson,
} from "./providers-model.ts";

const OVERVIEW_PATH = "/infrastructure/overview";

const PERMISSION_COLUMNS: Column<Permission>[] = [
  {
    id: "action",
    header: "Action",
    mono: true,
    cell: (p) => p.action,
    detail: (p) => p.capability,
  },
  { id: "resource", header: "Resource", width: 160, mono: true, cell: (p) => p.resource },
  {
    id: "level",
    header: "Access",
    width: 110,
    cell: (p) => <span className="af-muted">{p.level}</span>,
  },
];

const IDENTITY_STATUS = {
  verified: { kind: "ok", word: "Verified" },
  pending: { kind: "info", word: "Pending" },
  failed: { kind: "fail", word: "Failed" },
} as const;

const IDENTITY_COLUMNS: Column<ProviderIdentity>[] = [
  {
    id: "name",
    header: "Identity",
    mono: true,
    cell: (i) => i.name,
    detail: (i) => (i.kind === "domain" ? "Domain" : "Email address"),
  },
  { id: "region", header: "Region", width: 100, mono: true, cell: (i) => i.region },
  {
    id: "status",
    header: "Status",
    width: 110,
    cell: (i) => (
      <Status status={IDENTITY_STATUS[i.status].kind}>{IDENTITY_STATUS[i.status].word}</Status>
    ),
  },
  {
    id: "set",
    header: "Default configuration set",
    width: 190,
    cell: (i) =>
      i.default_configuration_set ? (
        <span className="af-mono">{i.default_configuration_set}</span>
      ) : i.status === "verified" ? (
        <Status status="warn">None</Status>
      ) : (
        dash
      ),
  },
];

const SET_COLUMNS: Column<ProviderConfigurationSet>[] = [
  { id: "name", header: "Configuration set", mono: true, cell: (s) => s.name },
  { id: "region", header: "Region", width: 100, mono: true, cell: (s) => s.region },
  {
    id: "default",
    header: "Default for",
    width: 110,
    align: "end",
    mono: true,
    cell: (s) => s.default_for,
  },
  {
    id: "destinations",
    header: "Event destinations",
    width: 200,
    cell: (s) => (s.event_destinations.length ? s.event_destinations.join(", ") : "None"),
  },
];

const EVENT_STATUS = { delivered: "ok", deferred: "warn", returned: "fail" } as const;

const EVENT_COLUMNS: Column<ProviderEvent>[] = [
  { id: "time", header: "Time, UTC", width: 85, mono: true, cell: (e) => clock(e.at) },
  { id: "type", header: "Event", width: 130, mono: true, cell: (e) => e.type },
  {
    id: "status",
    header: "Status",
    width: 105,
    cell: (e) =>
      e.status ? (
        <Status
          status={EVENT_STATUS[e.status]}
          icon={e.status === "deferred" ? <Clock size={14} aria-hidden /> : undefined}
        >
          {STATUS_WORD[e.status]}
        </Status>
      ) : (
        <Status status="info">Sent</Status>
      ),
  },
  { id: "to", header: "To", mono: true, cell: (e) => e.recipient },
  {
    id: "set",
    header: "Configuration set",
    width: 155,
    mono: true,
    cell: (e) => e.configuration_set ?? dash,
  },
];

const regionsOf = (text: string) =>
  text
    .split(/[\s,]+/)
    .map((r) => r.trim())
    .filter(Boolean);

function ProviderAndMode() {
  const [provider, setProvider] = useState<"amazon_ses" | "smtp">("amazon_ses");
  const [mode, setMode] = useState<"observe" | "send">("observe");
  return (
    <Card title="Provider" padded>
      <div className="af-columns">
        <RadioGroup
          label="Provider"
          value={provider}
          onValueChange={setProvider}
          options={[
            { value: "amazon_ses", label: "Amazon SES", hint: "Observe and send" },
            { value: "smtp", label: "Generic SMTP", hint: "Send only", disabled: true },
          ]}
        />
        <RadioGroup
          label="Mode"
          value={mode}
          onValueChange={setMode}
          options={[
            { value: "observe", label: "Observe", hint: "Reads events and account health" },
            {
              value: "send",
              label: "Send through Afluem",
              hint: "After Observe passes its checks",
              disabled: true,
            },
          ]}
        />
      </div>
    </Card>
  );
}

function AccessSteps({
  tab,
  credentials,
  connection,
}: {
  tab: AccessTab;
  credentials: ProviderCredentials;
  connection: ProviderConnection;
}) {
  const { principal_arn: principal, external_id: externalId } = connection;
  if (tab === "terraform") {
    return (
      <CodeBlock title="afluem.tf" code={accessHcl(credentials, principal, externalId)} copy />
    );
  }
  if (tab === "cloudformation") {
    const link = quickCreateUrl(principal, externalId);
    return (
      <div className="af-stack">
        <KeyValue
          wide
          items={[
            { label: "Stack name", value: "afluem-observe", mono: true },
            { label: "Template", value: "observe.yaml, v1", mono: true },
            { label: "Parameters", value: "ExternalId, AfluemPrincipal", mono: true },
            { label: "Output", value: "RoleArn", mono: true },
          ]}
        />
        <CodeBlock title="Quick-create link" code={link} copy />
        <div className="af-row">
          <Button render={<a href={link} target="_blank" rel="noreferrer" />}>
            <ExternalLink size={16} aria-hidden />
            Open in CloudFormation
          </Button>
        </div>
      </div>
    );
  }
  return (
    <div className="af-stack">
      {credentials === "role" ? (
        <CodeBlock title="trust-policy.json" code={trustJson(principal, externalId)} copy />
      ) : null}
      <CodeBlock title="permissions-policy.json" code={POLICY_JSON} copy />
    </div>
  );
}

function progress(
  step: ConnectStep,
  check?: ProviderAccessCheck,
  discovery?: ProviderDiscovery,
  stream?: ProviderEventStream,
): TimelineItem[] {
  const at = CONNECT_STEPS.indexOf(step);
  const state = (from: number, to: number): TimelineItem["status"] =>
    at > to ? "ok" : at >= from ? "waiting" : "pending";
  const failed = check?.groups.flatMap((g) => g.checks).filter((c) => c.status === "fail").length;
  const first = stream?.events.at(-1);
  return [
    { id: "provider", status: "ok", title: "Provider and mode", detail: "Amazon SES, Observe" },
    {
      id: "access",
      status: step === "verify" && failed ? "fail" : state(0, 1),
      title: "Access",
      detail:
        step === "verify" && failed
          ? `${failed} ${failed === 1 ? "permission" : "permissions"} denied`
          : at > 1
            ? "Role verified"
            : undefined,
    },
    {
      id: "discovery",
      status: state(2, 2),
      title: "Discovery",
      detail:
        at > 2 && discovery
          ? `${discovery.identities.length} identities, ${discovery.configuration_sets.length} configuration sets`
          : undefined,
    },
    {
      id: "stream",
      status: state(3, 3),
      title: "Event stream",
      detail:
        at > 3 && stream
          ? `${stream.route === "sns" ? "SNS" : "EventBridge"} to ${stream.queue_name}`
          : undefined,
    },
    {
      id: "first",
      status: step === "arriving" ? "ok" : step === "waiting" ? "waiting" : "pending",
      title: "First event",
      detail:
        step === "arriving" && first
          ? `${first.type}, ${clock(stream?.first_event_at)} UTC`
          : undefined,
      time: step === "waiting" ? "Polling" : undefined,
    },
  ];
}

function AccessStep({
  connection,
  tab,
  credentials,
  onCredentials,
  onVerify,
  verifying,
  error,
}: {
  connection: ProviderConnection;
  tab: AccessTab;
  credentials: ProviderCredentials;
  onCredentials: (credentials: ProviderCredentials) => void;
  onVerify: (roleArn: string, regions: string[]) => void;
  verifying: boolean;
  error?: string;
}) {
  const [roleArn, setRoleArn] = useState("");
  const [regions, setRegions] = useState("us-east-1");
  const label = ACCESS_TABS.find((t) => t.id === tab)?.label ?? "";
  const scenario = currentScenario();
  return (
    <>
      <ProviderAndMode />
      <Card title="Access">
        <div className="af-card-body af-stack af-stack--loose">
          <RadioGroup
            label="Credentials"
            value={credentials}
            onValueChange={onCredentials}
            options={[
              { value: "role", label: "Assume a role", hint: "With an external ID" },
              {
                value: "instance",
                label: "This instance's role",
                hint: <span className="af-mono">{INSTANCE_ROLE}</span>,
              },
            ]}
          />
          {credentials === "role" ? (
            <dl className="af-kv af-kv--wide">
              <CopyValue label="Principal" value={connection.principal_arn} />
              <CopyValue label="External ID" value={connection.external_id} />
            </dl>
          ) : null}
          <Tabs
            label="Create the access with"
            current={tab}
            tabs={ACCESS_TABS.map((t) => ({
              id: t.id,
              label: t.label,
              href: accessHref(t.id, scenario),
            }))}
          />
          <section className="af-stack" aria-label={label}>
            <AccessSteps tab={tab} credentials={credentials} connection={connection} />
          </section>
        </div>
      </Card>
      <Card title="What Observe reads" aside={<p>Read-only in SES</p>}>
        <DataTable
          bare
          label="Permissions"
          columns={PERMISSION_COLUMNS}
          rows={PERMISSIONS}
          rowKey={(p) => p.action}
        />
      </Card>
      <Card title="Role" padded>
        <form
          className="af-form"
          onSubmit={(event) => {
            event.preventDefault();
            onVerify(roleArn.trim(), regionsOf(regions));
          }}
        >
          {error ? (
            <Alert tone="fail" title="The access was not verified.">
              {error}
            </Alert>
          ) : null}
          {credentials === "role" ? (
            <Field label="Role ARN" required>
              <Input
                mono
                name="role"
                required
                placeholder="arn:aws:iam::<account>:role/afluem-observe"
                value={roleArn}
                onChange={(event) => setRoleArn(event.currentTarget.value)}
              />
            </Field>
          ) : null}
          <Field label="Regions" required>
            <Input
              mono
              name="regions"
              required
              value={regions}
              onChange={(event) => setRegions(event.currentTarget.value)}
            />
          </Field>
          <div className="af-row">
            <Button type="submit" variant="primary" loading={verifying}>
              Verify access
            </Button>
          </div>
        </form>
      </Card>
    </>
  );
}

const checkGroups = (check: ProviderAccessCheck): CheckGroup[] =>
  check.groups.map((g) => ({
    id: g.id,
    title: g.title,
    checks: g.checks.map((c) => ({
      id: c.id,
      status: c.status,
      title: c.title,
      detail: c.detail,
      value: c.value,
    })),
  }));

function DiscoveryStep({
  discovery,
  onContinue,
}: {
  discovery: ProviderDiscovery;
  onContinue: () => void;
}) {
  const silent = discovery.identities.filter(
    (i) => i.status === "verified" && !i.default_configuration_set,
  );
  return (
    <>
      <Card title="Account" aside={<p>GetAccount</p>}>
        <DataTable
          bare
          label="Account by region"
          columns={REGION_HEALTH}
          rows={discovery.regions}
          rowKey={(r) => r.region}
        />
      </Card>
      {silent.map((i) => (
        <Alert
          key={`${i.region}:${i.name}`}
          tone="warn"
          title={`${i.name} sends without a configuration set.`}
        >
          Its events cannot reach Afluem until it has a default configuration set.
        </Alert>
      ))}
      <Card
        title="Identities"
        aside={<span className="af-count">{discovery.identities.length}</span>}
      >
        <DataTable
          bare
          label="Identities"
          columns={IDENTITY_COLUMNS}
          rows={discovery.identities}
          rowKey={(i) => `${i.region}:${i.name}`}
        />
      </Card>
      <Card
        title="Configuration sets"
        aside={<span className="af-count">{discovery.configuration_sets.length}</span>}
      >
        <DataTable
          bare
          label="Configuration sets"
          columns={SET_COLUMNS}
          rows={discovery.configuration_sets}
          rowKey={(s) => `${s.region}:${s.name}`}
        />
      </Card>
      <div className="af-row">
        <Button variant="primary" onClick={onContinue}>
          Continue to the event stream
        </Button>
      </div>
    </>
  );
}

function StreamStep({
  account,
  discovery,
  onConnect,
  connecting,
  error,
}: {
  account: string;
  discovery: ProviderDiscovery;
  onConnect: (route: ProviderEventRoute, queueUrl: string, sets: string[]) => void;
  connecting: boolean;
  error?: string;
}) {
  const production = new Set(discovery.regions.filter((r) => r.production).map((r) => r.region));
  const [route, setRoute] = useState<ProviderEventRoute>("sns");
  const [sets, setSets] = useState<Record<string, boolean>>(() =>
    Object.fromEntries(discovery.configuration_sets.map((s) => [s.name, production.has(s.region)])),
  );
  const home = discovery.regions.find((r) => r.production) ?? discovery.regions[0];
  const [queueUrl, setQueueUrl] = useState(queueUrlOf(home?.region ?? "us-east-1", account));
  const chosen = discovery.configuration_sets.filter((s) => sets[s.name]).map((s) => s.name);
  const types = [
    "SEND",
    "REJECT",
    "BOUNCE",
    "COMPLAINT",
    "DELIVERY",
    "OPEN",
    "CLICK",
    "RENDERING_FAILURE",
    "DELIVERY_DELAY",
    "SUBSCRIPTION",
  ] as const;
  return (
    <>
      <Card title="Route" padded>
        <div className="af-columns">
          <RadioGroup
            label="Route"
            value={route}
            onValueChange={setRoute}
            options={[
              {
                value: "sns",
                label: "SNS topic to SQS queue",
                hint: <span className="af-mono">SES -&gt; SNS -&gt; SQS</span>,
              },
              {
                value: "eventbridge",
                label: "EventBridge to SQS queue",
                hint: <span className="af-mono">SES -&gt; default bus -&gt; rule -&gt; SQS</span>,
              },
            ]}
          />
          <fieldset className="af-choices">
            <legend className="af-field-label">Configuration sets</legend>
            {discovery.configuration_sets.map((s) => (
              <Checkbox
                key={`${s.region}:${s.name}`}
                label={<span className="af-mono">{s.name}</span>}
                hint={s.region}
                checked={sets[s.name] ?? false}
                onChange={(event) => setSets({ ...sets, [s.name]: event.currentTarget.checked })}
              />
            ))}
          </fieldset>
        </div>
      </Card>
      <Card title="Event types" aside={<span className="af-count">{types.length}</span>} padded>
        <div className="af-row">
          {types.map((type) => (
            <Tag key={type}>{type}</Tag>
          ))}
        </div>
      </Card>
      <CodeBlock
        title="afluem-events.tf"
        code={streamHcl(route, account, chosen, [...types])}
        copy
      />
      <Card title="Queue" padded>
        <form
          className="af-form"
          onSubmit={(event) => {
            event.preventDefault();
            onConnect(route, queueUrl.trim(), chosen);
          }}
        >
          {error ? (
            <Alert tone="fail" title="The event stream was not connected.">
              {error}
            </Alert>
          ) : null}
          <Field label="Queue URL" required>
            <Input
              mono
              name="queue"
              required
              value={queueUrl}
              onChange={(event) => setQueueUrl(event.currentTarget.value)}
            />
          </Field>
          <div className="af-row">
            <Button
              type="submit"
              variant="primary"
              loading={connecting}
              disabled={chosen.length === 0}
            >
              Connect the event stream
            </Button>
          </div>
        </form>
      </Card>
    </>
  );
}

function WaitingStep({
  stream,
  discovery,
}: {
  stream: ProviderEventStream;
  discovery?: ProviderDiscovery;
}) {
  const set = stream.configuration_sets[0] ?? "";
  const region =
    discovery?.configuration_sets.find((s) => s.name === set)?.region ??
    stream.queue_url.split(".")[1] ??
    "us-east-1";
  const domain =
    discovery?.identities.find(
      (i) => i.kind === "domain" && i.status === "verified" && i.region === region,
    )?.name ?? "example.net";
  return (
    <>
      <Card
        title="Event stream"
        aside={<LiveState state="live" at={clock(stream.polled_at)} />}
        padded
      >
        <KeyValue
          wide
          items={[
            { label: "Queue", value: stream.queue_name, mono: true },
            { label: "Route", value: ROUTE_LABEL[stream.route] },
            { label: "Sets", value: stream.configuration_sets.join(", "), mono: true },
            { label: "In queue", value: count(stream.messages_in_queue), mono: true },
            { label: "Last poll", value: `${clock(stream.polled_at)} UTC`, mono: true },
          ]}
        />
      </Card>
      <CodeBlock
        title="Send one through the mailbox simulator"
        code={simulatorCommand(region, `ops@${domain}`, set)}
        copy
      />
    </>
  );
}

function ArrivingStep({ stream }: { stream: ProviderEventStream }) {
  const s = stream.since_first_event;
  const types = new Set(stream.events.map((e) => e.type)).size;
  const since = clock(stream.first_event_at).slice(0, 5);
  return (
    <>
      <Metrics>
        <Metric
          icon={<Inbox size={16} aria-hidden />}
          label="Events, 24h"
          value={count(stream.events_24h)}
          detail={`${types} types`}
        />
        <Metric
          icon={<Clock size={16} aria-hidden />}
          label="Queue lag"
          value={String(stream.lag_seconds)}
          unit="s"
          detail={`${count(stream.messages_in_queue)} in queue`}
        />
        <Metric
          icon={<CircleCheck size={16} aria-hidden />}
          label="Delivered"
          value={s.sent ? percentOf(s.delivered / s.sent, 1).slice(0, -1) : "-"}
          unit={s.sent ? "%" : undefined}
          detail={`since ${since}`}
        />
        <Metric
          icon={<CircleX size={16} aria-hidden />}
          label="Returned"
          value={s.sent ? percentOf(s.returned / s.sent, 1).slice(0, -1) : "-"}
          unit={s.sent ? "%" : undefined}
          detail={`since ${since}`}
        />
      </Metrics>
      <Card title="First events" aside={<LiveState state="live" at={clock(stream.polled_at)} />}>
        <DataTable
          bare
          label="First events"
          columns={EVENT_COLUMNS}
          rows={stream.events}
          rowKey={(e) => e.id}
        />
      </Card>
      <div className="af-row">
        <Button variant="primary" render={<a href={OVERVIEW_PATH} />}>
          Open Overview
        </Button>
      </div>
    </>
  );
}

export function ConnectProviderPage({ search }: { search: ConnectSearch }) {
  const tab = search.access ?? "terraform";
  const [step, setStep] = useState<ConnectStep>("access");
  const [credentials, setCredentials] = useState<ProviderCredentials>("role");
  const [check, setCheck] = useState<ProviderAccessCheck>();
  const started = useRef(false);

  useTitle("Connect a provider");

  const create = useMutation({
    mutationFn: () => api.createProviderConnection({ provider: "amazon_ses", mode: "observe" }),
  });
  const connection = create.data;
  const id = connection?.id ?? "";
  const start = create.mutate;

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    start();
  }, [start]);

  const verify = useMutation({
    mutationFn: ({ roleArn, regions }: { roleArn: string; regions: string[] }) =>
      api.verifyProviderAccess(id, {
        credentials,
        regions,
        ...(credentials === "role" ? { role_arn: roleArn } : {}),
      }),
    onSuccess: (result) => {
      setCheck(result);
      setStep("verify");
    },
  });
  const discovery = useQuery({
    ...providerDiscoveryQuery(id),
    enabled: CONNECT_STEPS.indexOf(step) >= 2 && id !== "",
  });
  const connect = useMutation({
    mutationFn: (body: {
      route: ProviderEventRoute;
      queue_url: string;
      configuration_sets: string[];
    }) => api.putProviderEventStream(id, body),
    onSuccess: () => setStep("waiting"),
  });
  const stream = useQuery({
    ...providerEventStreamQuery(id),
    enabled: (step === "waiting" || step === "arriving") && id !== "",
  });
  const shown: ConnectStep = step === "waiting" && stream.data?.first_event_at ? "arriving" : step;
  const go = setStep;

  const header = <PageHeader crumbs="Providers" title="Connect a provider" />;

  if (create.isError) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The connection did not start."
          description={failure(create.error)}
        />
      </>
    );
  }

  const latest = stream.data ?? connect.data;
  return (
    <>
      {header}
      <div className="af-split" aria-busy={!connection}>
        <div className="af-stack af-stack--loose">
          {connection && shown === "access" ? (
            <AccessStep
              connection={connection}
              tab={tab}
              credentials={credentials}
              onCredentials={setCredentials}
              onVerify={(roleArn, regions) => verify.mutate({ roleArn, regions })}
              verifying={verify.isPending}
              error={verify.isError ? verify.error.message : undefined}
            />
          ) : null}
          {shown === "verify" && check ? (
            <Checklist
              label="Access check"
              groups={checkGroups(check)}
              meta={`${check.role_arn ?? ""}, checked ${clock(check.checked_at).slice(0, 5)} UTC`}
              action={
                check.passed ? (
                  <Button size="sm" variant="secondary" onClick={() => go("discovery")}>
                    Continue to discovery
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    variant="primary"
                    loading={verify.isPending}
                    onClick={() => verify.variables && verify.mutate(verify.variables)}
                  >
                    Verify again
                  </Button>
                )
              }
            />
          ) : null}
          {shown === "discovery" ? (
            discovery.data ? (
              <DiscoveryStep discovery={discovery.data} onContinue={() => go("stream")} />
            ) : discovery.isError ? (
              <EmptyState
                icon={<CloudOff size={16} aria-hidden />}
                title="Discovery did not load."
                description={failure(discovery.error)}
              />
            ) : (
              <Card title="Account" aria-busy="true">
                <div className="h-32" />
              </Card>
            )
          ) : null}
          {shown === "stream" && discovery.data ? (
            <StreamStep
              account={connection?.account_id ?? check?.account_id ?? ""}
              discovery={discovery.data}
              onConnect={(route, queueUrl, sets) =>
                connect.mutate({ route, queue_url: queueUrl, configuration_sets: sets })
              }
              connecting={connect.isPending}
              error={connect.isError ? connect.error.message : undefined}
            />
          ) : null}
          {shown === "waiting" && latest ? (
            <WaitingStep stream={latest} discovery={discovery.data} />
          ) : null}
          {shown === "arriving" && stream.data ? <ArrivingStep stream={stream.data} /> : null}
        </div>
        <Panel label="Connection">
          <PanelSection title="Progress">
            <Timeline flush items={progress(shown, check, discovery.data, latest)} />
          </PanelSection>
          <PanelSection title="Connection">
            <PanelRow label="Provider">Amazon SES</PanelRow>
            <PanelRow label="Mode">Observe</PanelRow>
            <PanelRow label="Sends">
              <span className="af-muted">Nothing</span>
            </PanelRow>
            {check?.account_id ? (
              <PanelRow label="Account">
                <span className="af-mono">{check.account_id}</span>
              </PanelRow>
            ) : null}
          </PanelSection>
          {shown === "waiting" ? (
            <PanelSection title="Waiting">
              <PanelRow label="First event">
                <Status status="info">Not yet</Status>
              </PanelRow>
            </PanelSection>
          ) : null}
        </Panel>
      </div>
    </>
  );
}
