import {
  Button,
  Card,
  CodeBlock,
  EmptyState,
  FilterChip,
  Highlight,
  KeyValue,
  LinkList,
  ListSearch,
  LoadMore,
  Menu,
  PageHeader,
  Panel,
  PanelSection,
  Peek,
  Segmented,
  Status,
  Tabs,
  Timestamp,
  Toolbar,
} from "@afluem/react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { CloudOff, Inbox, RefreshCw, Search } from "lucide-react";
import { useState } from "react";
import { ApiError, type RequestLog, STATS_WINDOWS, type StatsWindow } from "../api/index.ts";
import { DOCS } from "../docs.ts";
import {
  domainsQuery,
  instanceSettingsQuery,
  meQuery,
  recentFailuresQuery,
  requestLogQuery,
  requestLogsQuery,
  useWantedPages,
} from "../queries.ts";
import { keySnippets } from "../settings/key-snippets.ts";
import { mcpUrl } from "../settings/mcp-model.ts";
import { API_KEYS_SETTINGS_PATH, MCP_SETTINGS_PATH } from "../settings/settings-model.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment } from "./api-requests.ts";
import { COMPAT_PROVIDERS, compatUrl } from "./compat-model.ts";
import { failure } from "./copy.ts";
import {
  ACTOR_LABEL,
  actorText,
  changeRequestLogsSearch,
  cutText,
  DEVELOPERS_PATH,
  durationText,
  requestLogsQuery as listQuery,
  REQUEST_LOGS_PATH,
  REQUEST_SOURCES,
  type RequestLogsSearch,
  requestLine,
  requestLogHref,
  requestLogsCount,
  requestLogsHref,
  requestText,
  responseText,
  SOURCE_LABEL,
  STATUS_CLASSES,
  statusKind,
} from "./developers-model.ts";
import { MESSAGES_PATH, messageTime, stamp } from "./messages-model.ts";

function DevelopersTabs({ current }: { current: "overview" | "logs" }) {
  return (
    <Tabs
      label="Developers"
      current={current}
      tabs={[
        { id: "overview", label: "Overview", href: DEVELOPERS_PATH },
        { id: "logs", label: "Logs", href: REQUEST_LOGS_PATH },
      ]}
    />
  );
}

function RequestEnd({ r, window }: { r: RequestLog; window: StatsWindow }) {
  return (
    <span className="inline-flex items-center gap-4">
      <Status status={statusKind(r.status)}>{String(r.status)}</Status>
      <span className="af-mono hidden w-[64px] text-right text-ink-muted md:inline-block">
        {durationText(r.duration_ms)}
      </span>
      <Timestamp
        plain
        value={r.received_at}
        className={`af-mono hidden text-right text-ink-muted sm:inline-block ${window === "7d" ? "w-[104px]" : "w-[72px]"}`}
      >
        {messageTime(r.received_at, window)}
      </Timestamp>
    </span>
  );
}

function RequestDetail({ r, window, q }: { r: RequestLog; window: StatsWindow; q?: string }) {
  return (
    <>
      <span className="af-mono mr-2 sm:hidden">{messageTime(r.received_at, window)}</span>
      {r.source === "api_key" || r.source === "console" ? (
        <span className="mr-2">{SOURCE_LABEL[r.source]}</span>
      ) : null}
      <Highlight text={actorText(r)} query={q} />
    </>
  );
}

function requestFacts(r: RequestLog) {
  return [
    { label: "Id", value: r.id, mono: true, copy: true },
    {
      label: "Received",
      value: <Timestamp value={r.received_at}>{`${stamp(r.received_at)} UTC`}</Timestamp>,
      mono: true,
    },
    { label: "Source", value: SOURCE_LABEL[r.source] },
    ...(r.operation ? [{ label: "Operation", value: r.operation, mono: true }] : []),
    { label: "Duration", value: durationText(r.duration_ms), mono: true },
  ];
}

/** A request beside the log, opened with Space on its row. */
function RequestPeek({ r, href, onClose }: { r?: RequestLog; href: string; onClose: () => void }) {
  return (
    <Peek
      open={Boolean(r)}
      aria-label="Request preview"
      title={r ? requestLine(r) : ""}
      description={r ? actorText(r) : undefined}
      onClose={onClose}
      footer={
        <>
          <span>J and K move, Esc closes</span>
          <Button size="sm" variant="primary" render={<a href={href} />}>
            Open
          </Button>
        </>
      }
    >
      {r ? (
        <>
          <Status status={statusKind(r.status)}>{String(r.status)}</Status>
          <KeyValue wide items={requestFacts(r)} />
        </>
      ) : null}
    </Peek>
  );
}

/** What the log reads: its first page, with the filters of the URL. */
export const requestLogsRequests = (search: RequestLogsSearch) => [
  read("/v1/request-logs", { ...listQuery(search), limit: 25 }),
];

export interface RequestLogsProps {
  search: RequestLogsSearch;
  onSearchChange: (next: RequestLogsSearch) => void;
}

/** Every request the instance answered, newest first, with the filters in the URL. */
export function RequestLogs({ search, onSearchChange }: RequestLogsProps) {
  const { window, q, source, status, actor, start, end } = search;
  const wanted = search.page ?? 1;
  const go = (changes: Partial<RequestLogsSearch>) =>
    onSearchChange(changeRequestLogsSearch(search, changes));
  const list = useInfiniteQuery(requestLogsQuery(listQuery(search)));
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);
  const [peeked, setPeeked] = useState<string>();
  const peekedRow = rows.find((r) => r.id === peeked);

  useTitle("Logs");

  const filtered = Boolean(q || source || status || actor);
  const actorName = rows.find((r) => r.actor?.id === actor)?.actor?.name ?? actor;
  const span = start && end ? Date.parse(end) - Date.parse(start) : 0;
  const shown: StatsWindow = start && end ? (span > 86_400_000 ? "7d" : "24h") : window;
  const header = (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Developers"
        actions={<ApiRequestButton requests={requestLogsRequests(search)} />}
        description={
          data
            ? requestLogsCount(total, more.totalCapped ?? false, {
                filtered,
                window,
                range: Boolean(start && end),
              })
            : " "
        }
      />
      <DevelopersTabs current="logs" />
    </>
  );

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The request log did not load."
          description={failure(list.error)}
          action={
            <Button size="sm" onClick={() => void list.refetch()}>
              <RefreshCw size={16} aria-hidden />
              Retry
            </Button>
          }
        />
      </>
    );
  }

  return (
    <>
      {header}
      <Toolbar
        end={
          <Segmented
            label="Range"
            value={window}
            onValueChange={(next) => go({ window: next })}
            options={STATS_WINDOWS.map((value) => ({ value, label: value }))}
          />
        }
      >
        <ListSearch
          value={q ?? ""}
          onSearch={(next) => go({ q: next })}
          label="Search path, actor or request id"
        />
        {source ? (
          <FilterChip
            label="Source"
            value={source.map((s) => SOURCE_LABEL[s]).join(" or ")}
            onRemove={() => go({ source: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Source" />} />
            <Menu.Popup align="start">
              {REQUEST_SOURCES.map((s) => (
                <Menu.Item key={s} onClick={() => go({ source: [s] })}>
                  {SOURCE_LABEL[s]}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
        {status ? (
          <FilterChip
            label="Status"
            value={status.join(" or ")}
            onRemove={() => go({ status: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Status" />} />
            <Menu.Popup align="start">
              {STATUS_CLASSES.map((s) => (
                <Menu.Item key={s} onClick={() => go({ status: [s] })}>
                  {s}
                </Menu.Item>
              ))}
              <Menu.Item onClick={() => go({ status: ["4xx", "5xx"] })}>Failed</Menu.Item>
            </Menu.Popup>
          </Menu.Root>
        )}
        {actor ? (
          <FilterChip label="Actor" value={actorName} onRemove={() => go({ actor: undefined })} />
        ) : null}
        {start && end ? (
          <FilterChip
            label="Range"
            value={`${start.slice(5, 16).replace("T", " ")} to ${end.slice(5, 16).replace("T", " ")}`}
            onRemove={() => go({ start: undefined, end: undefined })}
          />
        ) : null}
      </Toolbar>
      {data && rows.length === 0 ? (
        filtered ? (
          <EmptyState
            icon={<Search size={16} aria-hidden />}
            title={q ? `No request matches "${q}".` : "No request matches these filters."}
            action={
              <Button
                size="sm"
                onClick={() =>
                  go({ q: undefined, source: undefined, status: undefined, actor: undefined })
                }
              >
                Clear filters
              </Button>
            }
          />
        ) : (
          <EmptyState
            icon={<Inbox size={16} aria-hidden />}
            title="No request in this window."
            description="Requests appear here once an API key, SMTP, the console or an MCP client calls the instance."
          />
        )
      ) : (
        <>
          <LinkList
            label="Requests"
            aria-busy={!data || isPlaceholderData}
            navigation
            onPeek={setPeeked}
            peeked={peekedRow ? peeked : undefined}
            rows={rows.map((r) => ({
              id: r.id,
              href: requestLogHref(r.id, search),
              title: (
                <span className="af-mono">
                  <Highlight text={requestLine(r)} query={q} />
                </span>
              ),
              detail: <RequestDetail r={r} window={shown} q={q} />,
              end: <RequestEnd r={r} window={shown} />,
            }))}
            footer={
              data && total > 0 ? (
                <LoadMore {...more} onLoadMore={() => go({ page: wanted + 1 })} keysHint />
              ) : undefined
            }
          />
          <RequestPeek
            r={peekedRow}
            href={peekedRow ? requestLogHref(peekedRow.id, search) : ""}
            onClose={() => setPeeked(undefined)}
          />
        </>
      )}
    </>
  );
}

/** The latest refusals and failures, each a link to its request. */
function RecentFailures() {
  const failures = useQuery(recentFailuresQuery());
  const rows = failures.data?.data ?? [];
  const all = requestLogsHref({ window: "24h", status: ["4xx", "5xx"] });
  return (
    <Card
      title="Failed requests, last 24h"
      aside={
        <span className="flex gap-3">
          <a className="af-link" href={DOCS.errors} target="_blank" rel="noreferrer">
            Errors
          </a>
          <a className="af-link" href={all}>
            {failures.data ? `All ${failures.data.total.toLocaleString("en-US")}` : "All"}
          </a>
        </span>
      }
    >
      {failures.data && rows.length === 0 ? (
        <p className="af-muted px-4 py-3">No request failed in the last 24 hours.</p>
      ) : (
        <LinkList
          label="Failed requests"
          aria-busy={!failures.data}
          rows={rows.map((r) => ({
            id: r.id,
            href: requestLogHref(r.id, { window: "24h", status: ["4xx", "5xx"] }),
            title: <span className="af-mono">{requestLine(r)}</span>,
            detail: actorText(r),
            end: <RequestEnd r={r} window="24h" />,
          }))}
        />
      )}
    </Card>
  );
}

/** What the overview reads: the failures of the last 24 hours. */
export const developersRequests = [
  read("/v1/request-logs", { window: "24h", status: ["4xx", "5xx"], limit: 5 }),
];

/** How to reach the instance from code, over SMTP and from an agent, and what failed lately. */
export function Developers() {
  const domains = useQuery(domainsQuery());
  const settings = useQuery(instanceSettingsQuery());
  const me = useQuery(meQuery());
  const origin = window.location.origin;
  const [api] = keySnippets({
    origin,
    hostname: settings.data?.hostname,
    domains: domains.data?.data ?? [],
    to: me.data?.email,
  });
  const host = settings.data?.hostname || new URL(origin).hostname;

  useTitle("Developers");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Developers"
        description="Send from code, over SMTP or from an agent, and see every request the instance answered."
        actions={<ApiRequestButton requests={developersRequests} />}
      />
      <DevelopersTabs current="overview" />
      <div className="grid gap-4 lg:grid-cols-3">
        <Card title="API" padded>
          <div className="af-stack">
            <KeyValue
              items={[
                { label: "Base URL", value: origin, mono: true, copy: true },
                { label: "Sign in", value: "An API key as a bearer token" },
              ]}
            />
            <p className="af-muted">
              <a className="af-link" href={API_KEYS_SETTINGS_PATH}>
                API keys
              </a>
              {" - "}
              <a className="af-link" href={DOCS.apiReference} target="_blank" rel="noreferrer">
                API reference
              </a>
            </p>
          </div>
        </Card>
        <Card title="SMTP" padded>
          <div className="af-stack">
            <KeyValue
              items={[
                { label: "Host", value: host, mono: true, copy: true },
                { label: "Port", value: "587", mono: true },
                { label: "Security", value: "STARTTLS" },
                { label: "Sign in", value: "Any username, an API key as the password" },
              ]}
            />
            <p className="af-muted">
              <a className="af-link" href={DOCS.smtp} target="_blank" rel="noreferrer">
                Send over SMTP
              </a>
            </p>
          </div>
        </Card>
        <Card title="MCP" padded>
          <div className="af-stack">
            <KeyValue
              items={[
                { label: "URL", value: mcpUrl(origin), mono: true, copy: true },
                { label: "Sign in", value: "OAuth, in the browser" },
              ]}
            />
            <p className="af-muted">
              <a className="af-link" href={MCP_SETTINGS_PATH}>
                Connect a client
              </a>
            </p>
          </div>
        </Card>
      </div>
      <Card title="Compatible APIs" padded>
        <div className="af-stack">
          <KeyValue
            items={COMPAT_PROVIDERS.map((p) => ({
              label: p.label,
              value: compatUrl(origin, p.name),
              mono: true,
              copy: true,
            }))}
          />
          <p className="af-muted">
            Code written for these providers sends through this instance with the base URL above and
            an API key of this instance. Set it in {COMPAT_PROVIDERS.map((p) => p.env).join(", ")}.{" "}
            {COMPAT_PROVIDERS.map((p) => (
              <a key={p.name} className="af-link" href={p.guide} target="_blank" rel="noreferrer">
                {`Migrate from ${p.label}`}
              </a>
            ))}
            {" - "}
            <a className="af-link" href={DOCS.compatibility} target="_blank" rel="noreferrer">
              Coverage
            </a>
          </p>
        </div>
      </Card>
      {api ? (
        <CodeBlock
          className="min-w-0 max-w-full [&_pre]:overflow-x-auto"
          title={api.title}
          code={api.code}
          copy
        />
      ) : null}
      <RecentFailures />
    </>
  );
}

/** What a request's page reads. */
export const requestLogRequests = (id: string) => [read(`/v1/request-logs/${segment(id)}`)];

export interface RequestLogPageProps {
  id: string;
  search: RequestLogsSearch;
}

/** One request: what arrived and what the instance answered, with who made it. */
export function RequestLogPage({ id, search }: RequestLogPageProps) {
  const request = useQuery(requestLogQuery(id));
  const r = request.data;
  const back = { label: "Logs", href: requestLogsHref(search) };

  useTitle(r ? requestLine(r) : "Request");

  if (request.isError && !r) {
    const notFound = request.error instanceof ApiError && request.error.status === 404;
    return (
      <>
        <PageHeader
          back={back}
          title={id}
          mono
          actions={<ApiRequestButton requests={requestLogRequests(id)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This request is not in the log." : "The request did not load."}
          description={
            notFound
              ? "The log keeps requests for the retention the instance is set to, 21 days by default."
              : failure(request.error)
          }
          action={
            <Button size="sm" render={<a href={requestLogsHref(search)} />}>
              All requests
            </Button>
          }
        />
      </>
    );
  }

  return (
    <>
      <PageHeader
        back={back}
        title={r ? requestLine(r) : " "}
        mono
        description={r ? actorText(r) : " "}
        actions={<ApiRequestButton requests={requestLogRequests(id)} />}
      />
      {!r ? (
        <div aria-busy="true" className="af-split af-split--narrow">
          <Card title="Request" className="af-paper">
            <div className="h-64" />
          </Card>
        </div>
      ) : (
        <div className="af-split af-split--narrow">
          <div className="af-stack af-stack--loose">
            <CodeBlock
              className="min-w-0 max-w-full [&_pre]:overflow-x-auto"
              title={`Request${cutText(r.request)}`}
              code={requestText(r)}
              copy
            />
            <CodeBlock
              className="min-w-0 max-w-full [&_pre]:overflow-x-auto"
              title={`Response, ${r.status} in ${durationText(r.duration_ms)}${cutText(r.response)}`}
              code={responseText(r)}
              copy
            />
          </div>
          <Panel label="Request facts">
            <PanelSection title="Request">
              <KeyValue
                wide
                items={[
                  ...requestFacts(r),
                  {
                    label: "Status",
                    value: <Status status={statusKind(r.status)}>{String(r.status)}</Status>,
                  },
                  ...(r.ip ? [{ label: "Address", value: r.ip, mono: true, copy: true }] : []),
                  ...(r.user_agent ? [{ label: "User agent", value: r.user_agent }] : []),
                ]}
              />
            </PanelSection>
            <PanelSection title="Actor">
              {r.actor ? (
                <KeyValue
                  wide
                  items={[
                    { label: ACTOR_LABEL[r.actor.type], value: r.actor.name },
                    ...(r.actor.on_behalf_of
                      ? [{ label: "For", value: r.actor.on_behalf_of }]
                      : []),
                    ...(r.actor.grant_id
                      ? [{ label: "Grant", value: r.actor.grant_id, mono: true }]
                      : []),
                    {
                      label: "Requests",
                      value: (
                        <a
                          className="af-link"
                          href={requestLogsHref({ window: "24h", actor: r.actor.id })}
                        >
                          All of this actor
                        </a>
                      ),
                    },
                  ]}
                />
              ) : (
                <p className="af-muted">
                  No actor: the request carried no valid key, session or token.
                </p>
              )}
            </PanelSection>
            {r.message_ids?.length ? (
              <PanelSection title="Queued">
                <KeyValue
                  wide
                  items={r.message_ids.map((m) => ({
                    label: "Message",
                    value: (
                      <a className="af-link af-mono" href={`${MESSAGES_PATH}/${m}`}>
                        {m}
                      </a>
                    ),
                  }))}
                />
              </PanelSection>
            ) : null}
          </Panel>
        </div>
      )}
    </>
  );
}
