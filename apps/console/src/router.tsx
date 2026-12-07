import {
  AppShell,
  type CommandItem,
  CommandMenu,
  EmptyState,
  PageIcon,
  type SettingsGroup,
  SettingsShell,
  type ShellPage,
  type ShellView,
} from "@afluem/react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createRootRoute,
  createRoute,
  createRouter,
  Link,
  Navigate,
  Outlet,
  redirect,
  useNavigate,
  useRouterState,
  useSearch,
} from "@tanstack/react-router";
import { BookOpen, CloudOff } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { ApiError } from "./api/errors.ts";
import { api, type User } from "./api/index.ts";
import { isAuthPath, LOGIN_PATH, parseAuthSearch, SIGNUP_PATH } from "./auth/auth-model.ts";
import { AuthPage } from "./auth/auth-page.tsx";
import { CONSENT_PATH, parseConsentSearch, takeReturn } from "./auth/consent-model.ts";
import { ConsentPage } from "./auth/consent-page.tsx";
import { DOCS } from "./docs.ts";
import { DocsFooter } from "./docs-footer.tsx";
import { errorText } from "./infrastructure/copy.ts";
import { Deferred } from "./infrastructure/deferred.tsx";
import { Delivered } from "./infrastructure/delivered.tsx";
import { Developers, RequestLogPage, RequestLogs } from "./infrastructure/developers.tsx";
import {
  DEVELOPERS_PATH,
  parseRequestLogsSearch,
  REQUEST_LOGS_PATH,
} from "./infrastructure/developers-model.ts";
import { Dmarc } from "./infrastructure/dmarc.tsx";
import { DMARC_PATH, parseDmarcSearch } from "./infrastructure/dmarc-model.ts";
import { DomainPage } from "./infrastructure/domain.tsx";
import { Domains } from "./infrastructure/domains.tsx";
import { DOMAINS_PATH, domainPath } from "./infrastructure/domains-model.ts";
import { InstanceHealth } from "./infrastructure/instance-health.tsx";
import { IpPage } from "./infrastructure/ip.tsx";
import { Ips } from "./infrastructure/ips.tsx";
import { IPS_PATH, ipPath } from "./infrastructure/ips-model.ts";
import { Message } from "./infrastructure/message.tsx";
import { Messages } from "./infrastructure/messages.tsx";
import { MESSAGES_PATH, parseMessagesSearch } from "./infrastructure/messages-model.ts";
import {
  METRICS_PATH,
  type MetricPageId,
  type MetricSearch,
  metricPath,
  parseMetricSearch,
} from "./infrastructure/metric-model.ts";
import { MetricLiveProvider } from "./infrastructure/metric-page.tsx";
import { Overview } from "./infrastructure/overview.tsx";
import { QueuePage } from "./infrastructure/queue.tsx";
import { QUEUES_PATH, Queues } from "./infrastructure/queues.tsx";
import { ReportPage } from "./infrastructure/report.tsx";
import { Reports } from "./infrastructure/reports.tsx";
import { REPORTS_PATH, reportPath } from "./infrastructure/reports-model.ts";
import { Returned } from "./infrastructure/returned.tsx";
import { Sent } from "./infrastructure/sent.tsx";
import { SuppressionPage } from "./infrastructure/suppression.tsx";
import { Suppressions } from "./infrastructure/suppressions.tsx";
import { parseSuppressionsSearch, SUPPRESSIONS_PATH } from "./infrastructure/suppressions-model.ts";
import { TlsReports } from "./infrastructure/tls-reports.tsx";
import { parseTlsReportsSearch, TLS_REPORTS_PATH } from "./infrastructure/tls-reports-model.ts";
import { WebhookPage } from "./infrastructure/webhook.tsx";
import { WebhookDeliveryPage } from "./infrastructure/webhook-delivery.tsx";
import { Webhooks } from "./infrastructure/webhooks.tsx";
import { parseDeliveriesSearch, WEBHOOKS_PATH } from "./infrastructure/webhooks-model.ts";
import { authStateQuery, meQuery, queueQuery } from "./queries.ts";
import { parseSearch, stringifySearch } from "./search.ts";
import { ApiKeysPage } from "./settings/api-keys.tsx";
import { InstanceSettingsPage } from "./settings/instance.tsx";
import { McpSettingsPage } from "./settings/mcp.tsx";
import { parseMcpSearch } from "./settings/mcp-model.ts";
import { ProviderPage } from "./settings/provider.tsx";
import { ConnectProviderPage } from "./settings/provider-connect.tsx";
import { ProvidersPage } from "./settings/providers.tsx";
import {
  CONNECT_PROVIDER_PATH,
  parseConnectSearch,
  parseProvidersSearch,
  providerPath,
} from "./settings/providers-model.ts";
import { SendingLimitsPage } from "./settings/sending-limits.tsx";
import {
  API_KEYS_SETTINGS_PATH,
  INSTANCE_SETTINGS_PATH,
  MCP_SETTINGS_PATH,
  PROVIDERS_SETTINGS_PATH,
  SENDING_LIMITS_PATH,
  SETTINGS_PATH,
  SIGN_UP_SETTINGS_PATH,
} from "./settings/settings-model.ts";
import { SignUpSettingsPage } from "./settings/sign-up.tsx";
import { parseWindow } from "./windows.ts";

const OVERVIEW_PATH = "/infrastructure/overview";

/** The Infrastructure sidebar: what happens now, how delivery behaved, and what is set up. */
function views(queued?: number): ShellView[] {
  return [
    {
      id: "infrastructure",
      label: "Infrastructure",
      icon: <PageIcon name="queue" />,
      density: "dense",
      pages: [
        { group: "Now" },
        {
          id: "overview",
          label: "Overview",
          href: OVERVIEW_PATH,
          key: "o",
          icon: <PageIcon name="sparkline" />,
        },
        {
          id: "messages",
          label: "Messages",
          href: MESSAGES_PATH,
          key: "m",
          icon: <PageIcon name="envelope" />,
        },
        {
          id: "queues",
          label: "Queues",
          href: QUEUES_PATH,
          key: "q",
          icon: <PageIcon name="queue" />,
          count: queued,
        },
        { group: "Delivery" },
        {
          id: "metrics",
          label: "Metrics",
          href: METRICS_PATH,
          key: "e",
          icon: <PageIcon name="bars" />,
        },
        {
          id: "dmarc",
          label: "DMARC",
          href: DMARC_PATH,
          key: "a",
          icon: <PageIcon name="receipt" />,
        },
        {
          id: "tls-reports",
          label: "TLS reports",
          href: TLS_REPORTS_PATH,
          key: "l",
          icon: <PageIcon name="lock" />,
        },
        {
          id: "reports",
          label: "Reports",
          href: REPORTS_PATH,
          key: "b",
          icon: <PageIcon name="page" />,
        },
        { group: "Setup" },
        {
          id: "domains",
          label: "Domains",
          href: DOMAINS_PATH,
          key: "d",
          icon: <PageIcon name="at" />,
        },
        {
          id: "ips",
          label: "IPs and pools",
          href: IPS_PATH,
          key: "i",
          icon: <PageIcon name="pin" />,
        },
        {
          id: "suppressions",
          label: "Suppressions",
          href: SUPPRESSIONS_PATH,
          key: "u",
          icon: <PageIcon name="ban" />,
        },
        {
          id: "webhooks",
          label: "Webhooks",
          href: WEBHOOKS_PATH,
          key: "w",
          icon: <PageIcon name="hook" />,
        },
        {
          id: "developers",
          label: "Developers",
          href: DEVELOPERS_PATH,
          key: "v",
          icon: <PageIcon name="loop" />,
        },
      ],
    },
  ];
}

const pagesOf = (list: ShellView[]) =>
  list.flatMap((view) =>
    view.pages.filter((page): page is ShellPage => page !== "separator" && !("group" in page)),
  );

/** The pages the menus offer. */
const PAGES = pagesOf(views());

/** The documentation in the command menu, opened in a new tab. */
const HELP = [
  { label: "Docs", href: DOCS.home, keywords: ["help", "documentation"] },
  { label: "Quickstart", href: DOCS.quickstart, keywords: ["help", "start"] },
  { label: "Send from code", href: DOCS.sendEmail, keywords: ["api", "curl", "emails"] },
  { label: "Send over SMTP", href: DOCS.smtp, keywords: ["smtp", "587"] },
  { label: "Connect an agent", href: DOCS.mcp, keywords: ["mcp", "claude", "agent"] },
  { label: "API reference", href: DOCS.apiReference, keywords: ["openapi", "api"] },
  { label: "Console guide", href: DOCS.console, keywords: ["help", "pages", "keyboard"] },
];

/** The sidebar page of a path: a metric tab is Metrics. */
export function pageOf(path: string) {
  if (path === METRICS_PATH || path.startsWith(`${METRICS_PATH}/`)) return "metrics";
  if (path.startsWith(`${MESSAGES_PATH}/`)) return "messages";
  if (path.startsWith(`${DOMAINS_PATH}/`)) return "domains";
  if (path.startsWith(`${WEBHOOKS_PATH}/`)) return "webhooks";
  if (path.startsWith(`${DEVELOPERS_PATH}/`)) return "developers";
  if (path.startsWith(`${REPORTS_PATH}/`)) return "reports";
  if (path.startsWith(`${QUEUES_PATH}/`)) return "queues";
  if (path.startsWith(`${IPS_PATH}/`)) return "ips";
  if (path.startsWith(`${SUPPRESSIONS_PATH}/`)) return "suppressions";
  return PAGES.find((page) => page.href === path)?.id ?? "";
}

/**
 * Splits an href from the design system, which may carry ?sort=... or
 * #anchor, into the parts TanStack Router takes separately.
 */
/** A link to the page on screen, such as a tab or a filter, keeps the scroll; one to another page starts at the top. */
export function splitHref(href: string) {
  const url = new URL(href, "http://console.local");
  return {
    to: url.pathname,
    search: Object.fromEntries(url.searchParams),
    hash: url.hash.replace(/^#/, ""),
    resetScroll: url.pathname !== globalThis.location?.pathname,
  };
}

const SETTINGS: SettingsGroup[] = [
  {
    label: "Infrastructure",
    pages: [
      {
        id: "instance",
        label: "Instance",
        href: INSTANCE_SETTINGS_PATH,
        icon: <PageIcon name="flag" />,
      },
      {
        id: "sending-limits",
        label: "Sending limits",
        href: SENDING_LIMITS_PATH,
        icon: <PageIcon name="gauge" />,
      },
      {
        id: "providers",
        label: "Providers",
        href: PROVIDERS_SETTINGS_PATH,
        icon: <PageIcon name="hook" />,
      },
      {
        id: "api-keys",
        label: "API keys",
        href: API_KEYS_SETTINGS_PATH,
        icon: <PageIcon name="key" />,
      },
      {
        id: "mcp",
        label: "MCP",
        href: MCP_SETTINGS_PATH,
        icon: <PageIcon name="bubble" />,
      },
      {
        id: "sign-up",
        label: "Sign up",
        href: SIGN_UP_SETTINGS_PATH,
        icon: <PageIcon name="people" />,
      },
    ],
  },
];

/** Every page the console shows, in the sidebar and in Settings, with its id and path. */
export const CONSOLE_PAGES = [...PAGES, ...SETTINGS.flatMap((g) => g.pages)].map((p) => ({
  id: p.id,
  href: p.href,
}));

export const settingsPageOf = (path: string) =>
  path.startsWith(`${PROVIDERS_SETTINGS_PATH}/`)
    ? "providers"
    : (SETTINGS.flatMap((g) => g.pages).find((p) => p.href === path)?.id ?? "");

function Root() {
  const path = useRouterState({ select: (s) => s.location.pathname });
  return isAuthPath(path) || path === CONSENT_PATH ? <Outlet /> : <SignedIn />;
}

/** The console for the user of the session; without one, Log in, or Sign up while there is no admin. */
function SignedIn() {
  const me = useQuery(meQuery());
  const signedOut = me.error instanceof ApiError && me.error.status === 401;
  const state = useQuery({ ...authStateQuery(), enabled: signedOut });
  if (me.data) return <Shell user={me.data} />;
  if (signedOut && state.data)
    return <Navigate to={state.data.setup_required ? SIGNUP_PATH : LOGIN_PATH} replace />;
  if (me.isError && !signedOut)
    return (
      <main className="grid min-h-dvh place-items-center px-4">
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The console could not reach the API."
          description={errorText(me.error)}
        />
      </main>
    );
  return null;
}

function Shell({ user }: { user: User }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const go = (href: string) => navigate(splitHref(href));
  const path = useRouterState({ select: (s) => s.location.pathname });
  const href = useRouterState({ select: (s) => s.location.href });
  const [commandOpen, setCommandOpen] = useState(false);
  const [appHref, setAppHref] = useState(OVERVIEW_PATH);
  const inSettings = path === SETTINGS_PATH || path.startsWith(`${SETTINGS_PATH}/`);
  useEffect(() => {
    if (!inSettings) setAppHref(href);
  }, [inSettings, href]);
  const queue = useQuery(queueQuery({}));
  const commands: CommandItem[] = useMemo(
    () => [
      ...PAGES.map((page) => ({
        id: page.href,
        label: page.label,
        group: "Go to",
        icon: page.icon,
        keys: `g ${page.key}`,
        onSelect: () => navigate(splitHref(page.href)),
      })),
      ...HELP.map((h) => ({
        id: h.href,
        label: h.label,
        group: "Docs",
        keywords: h.keywords,
        icon: <BookOpen size={16} aria-hidden />,
        onSelect: () => window.open(h.href, "_blank", "noopener"),
      })),
    ],
    [navigate],
  );
  if (inSettings) {
    return (
      <SettingsShell
        workspace={{ name: "afluem" }}
        groups={SETTINGS}
        page={settingsPageOf(path)}
        backHref={appHref}
        onNavigate={go}
        renderLink={({ href: to, ...props }) => (
          <Link {...splitHref(to)} activeOptions={{ exact: true }} {...props} />
        )}
      >
        <Outlet />
        <DocsFooter page={settingsPageOf(path)} />
      </SettingsShell>
    );
  }
  return (
    <>
      <AppShell
        workspace={{ name: "afluem", initials: "af" }}
        user={{ name: user.name, email: user.email }}
        views={views(queue.data?.total)}
        view="infrastructure"
        page={pageOf(path)}
        settingsHref={INSTANCE_SETTINGS_PATH}
        onNavigate={go}
        renderLink={({ href, ...props }) => (
          <Link {...splitHref(href)} activeOptions={{ exact: true }} {...props} />
        )}
        onOpenCommandMenu={() => setCommandOpen(true)}
        onLogOut={async () => {
          await api.logOut().catch(() => undefined);
          queryClient.clear();
          navigate({ to: LOGIN_PATH, replace: true });
        }}
        sidebarFooter={<InstanceHealth />}
      >
        <Outlet />
        <DocsFooter page={pageOf(path)} />
      </AppShell>
      <CommandMenu items={commands} open={commandOpen} onOpenChange={setCommandOpen} />
    </>
  );
}

const scenarioOf = (search: Record<string, unknown>) =>
  typeof search.scenario === "string" ? search.scenario : undefined;

const withScenario =
  <T,>(parse: (search: Record<string, unknown>) => T) =>
  (search: Record<string, unknown>) => ({ ...parse(search), scenario: scenarioOf(search) });

/** A path the console does not have, such as a bookmark to a removed page. */
function NotFound() {
  return (
    <EmptyState
      icon={<CloudOff size={16} aria-hidden />}
      title="This page does not exist."
      action={
        <Link className="af-link" to={OVERVIEW_PATH} search={{ window: parseWindow(undefined) }}>
          Overview
        </Link>
      }
    />
  );
}

const root = createRootRoute({ component: Root, notFoundComponent: NotFound });

function authRoute<P extends string>(path: P, mode: "login" | "signup") {
  return createRoute({
    getParentRoute: () => root,
    path,
    validateSearch: parseAuthSearch,
    component: function AuthRoute() {
      const navigate = useNavigate();
      const { error } = useSearch({ strict: false });
      return (
        <AuthPage
          mode={mode}
          error={error}
          onSignedIn={() => navigate({ to: "/", replace: true })}
          onNavigate={(href) => navigate({ to: href })}
        />
      );
    },
  });
}

const login = authRoute(LOGIN_PATH, "login");
const signup = authRoute(SIGNUP_PATH, "signup");

const consent = createRoute({
  getParentRoute: () => root,
  path: CONSENT_PATH,
  validateSearch: (search: Record<string, unknown>): Record<string, string | undefined> =>
    Object.fromEntries(
      Object.entries(search).flatMap(([k, v]) => (typeof v === "string" ? [[k, v]] : [])),
    ),
  component: function ConsentRoute() {
    const raw: Record<string, unknown> = consent.useSearch();
    const href = useRouterState({ select: (s) => s.location.href });
    const navigate = useNavigate();
    return (
      <ConsentPage
        search={parseConsentSearch(raw)}
        href={href}
        onNavigate={(to) => navigate({ to, replace: true })}
        onLeave={(to) => window.location.assign(to)}
      />
    );
  },
});

const home = createRoute({
  getParentRoute: () => root,
  path: "/",
  beforeLoad: ({ location }) => {
    const back = takeReturn();
    if (back) throw redirect({ href: back, replace: true });
    const search: Record<string, unknown> = location.search;
    throw redirect({
      to: OVERVIEW_PATH,
      search: { ...search, window: parseWindow(search.window) },
      replace: true,
    });
  },
});

const overview = createRoute({
  getParentRoute: () => root,
  path: OVERVIEW_PATH,
  validateSearch: (search: Record<string, unknown>) => ({
    ...search,
    window: parseWindow(search.window),
  }),
  component: function OverviewRoute() {
    const { window } = overview.useSearch();
    const navigate = overview.useNavigate();
    return (
      <Overview
        window={window}
        onWindowChange={(next) =>
          navigate({
            search: (prev) => ({ ...prev, window: next }),
            replace: true,
            resetScroll: false,
          })
        }
      />
    );
  },
});

const messages = createRoute({
  getParentRoute: () => root,
  path: MESSAGES_PATH,
  validateSearch: withScenario(parseMessagesSearch),
  component: function MessagesRoute() {
    const raw: Record<string, unknown> = messages.useSearch();
    const navigate = messages.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <Messages
        search={parseMessagesSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const METRIC_COMPONENTS: Record<
  MetricPageId,
  (props: { search: MetricSearch; onSearchChange: (next: MetricSearch) => void }) => ReactNode
> = { sent: Sent, delivered: Delivered, deferred: Deferred, returned: Returned };

const metricRoutes = (Object.keys(METRIC_COMPONENTS) as MetricPageId[]).map((id) => {
  const route = createRoute({
    getParentRoute: () => root,
    path: metricPath(id),
    validateSearch: withScenario(parseMetricSearch),
    component: function MetricRoute() {
      const raw: Record<string, unknown> = route.useSearch();
      const navigate = route.useNavigate();
      const scenario = scenarioOf(raw);
      const Page = METRIC_COMPONENTS[id];
      return (
        <MetricLiveProvider>
          <Page
            search={parseMetricSearch(raw)}
            onSearchChange={(next) =>
              navigate({ search: { ...next, scenario }, resetScroll: false })
            }
          />
        </MetricLiveProvider>
      );
    },
  });
  return route;
});

const metrics = createRoute({
  getParentRoute: () => root,
  path: METRICS_PATH,
  beforeLoad: ({ location }) => {
    throw redirect({ to: metricPath("sent"), search: location.search as never, replace: true });
  },
});

const messageRoute = (tab: "timeline" | "headers") => {
  const route = createRoute({
    getParentRoute: () => root,
    path: tab === "headers" ? `${MESSAGES_PATH}/$id/headers` : `${MESSAGES_PATH}/$id`,
    validateSearch: withScenario(parseMessagesSearch),
    component: function MessageRoute() {
      const raw: Record<string, unknown> = route.useSearch();
      const { id } = route.useParams();
      const navigate = useNavigate();
      return (
        <Message
          id={id}
          tab={tab}
          search={parseMessagesSearch(raw)}
          onNavigate={(href) => navigate(splitHref(href))}
        />
      );
    },
  });
  return route;
};

const domains = createRoute({
  getParentRoute: () => root,
  path: DOMAINS_PATH,
  component: function DomainsRoute() {
    const navigate = domains.useNavigate();
    return <Domains onAdded={(id) => navigate({ to: domainPath(id) })} />;
  },
});

const domain = createRoute({
  getParentRoute: () => root,
  path: `${DOMAINS_PATH}/$id`,
  component: function DomainRoute() {
    const { id } = domain.useParams();
    return <DomainPage id={id} />;
  },
});

const queue = createRoute({
  getParentRoute: () => root,
  path: `${QUEUES_PATH}/$mailbox`,
  component: function QueueRoute() {
    const { mailbox } = queue.useParams();
    return <QueuePage mailbox={mailbox} />;
  },
});

const ipRoute = createRoute({
  getParentRoute: () => root,
  path: `${IPS_PATH}/$address`,
  component: function IpRoute() {
    const { address } = ipRoute.useParams();
    const navigate = ipRoute.useNavigate();
    return <IpPage address={address} onReplaced={(next) => navigate({ to: ipPath(next) })} />;
  },
});

const suppression = createRoute({
  getParentRoute: () => root,
  path: `${SUPPRESSIONS_PATH}/$recipient`,
  component: function SuppressionRoute() {
    const { recipient } = suppression.useParams();
    return <SuppressionPage recipient={recipient} />;
  },
});

const reports = createRoute({
  getParentRoute: () => root,
  path: REPORTS_PATH,
  component: Reports,
});

const report = createRoute({
  getParentRoute: () => root,
  path: `${REPORTS_PATH}/$id`,
  component: function ReportRoute() {
    const { id } = report.useParams();
    const raw: Record<string, unknown> = report.useSearch();
    const navigate = report.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <ReportPage
        key={id}
        id={id}
        onSaved={(saved) => navigate({ to: reportPath(saved), search: { scenario } })}
        onRemoved={() => navigate({ to: REPORTS_PATH, search: { scenario }, replace: true })}
      />
    );
  },
});

const developers = createRoute({
  getParentRoute: () => root,
  path: DEVELOPERS_PATH,
  component: Developers,
});

const requestLogs = createRoute({
  getParentRoute: () => root,
  path: REQUEST_LOGS_PATH,
  validateSearch: withScenario(parseRequestLogsSearch),
  component: function RequestLogsRoute() {
    const raw: Record<string, unknown> = requestLogs.useSearch();
    const navigate = requestLogs.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <RequestLogs
        search={parseRequestLogsSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const requestLog = createRoute({
  getParentRoute: () => root,
  path: `${REQUEST_LOGS_PATH}/$id`,
  validateSearch: withScenario(parseRequestLogsSearch),
  component: function RequestLogRoute() {
    const { id } = requestLog.useParams();
    const raw: Record<string, unknown> = requestLog.useSearch();
    return <RequestLogPage key={id} id={id} search={parseRequestLogsSearch(raw)} />;
  },
});

const webhooks = createRoute({
  getParentRoute: () => root,
  path: WEBHOOKS_PATH,
  component: Webhooks,
});

const webhook = createRoute({
  getParentRoute: () => root,
  path: `${WEBHOOKS_PATH}/$id`,
  validateSearch: withScenario(parseDeliveriesSearch),
  component: function WebhookRoute() {
    const { id } = webhook.useParams();
    const raw: Record<string, unknown> = webhook.useSearch();
    const navigate = webhook.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <WebhookPage
        id={id}
        search={parseDeliveriesSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
        onRemoved={() => navigate({ to: WEBHOOKS_PATH, search: { scenario }, replace: true })}
      />
    );
  },
});

const webhookDelivery = createRoute({
  getParentRoute: () => root,
  path: `${WEBHOOKS_PATH}/$id/deliveries/$deliveryId`,
  component: function WebhookDeliveryRoute() {
    const { id, deliveryId } = webhookDelivery.useParams();
    return <WebhookDeliveryPage id={id} deliveryId={deliveryId} />;
  },
});

const settings = createRoute({
  getParentRoute: () => root,
  path: SETTINGS_PATH,
  beforeLoad: () => {
    throw redirect({ to: INSTANCE_SETTINGS_PATH, replace: true });
  },
});

const instanceSettings = createRoute({
  getParentRoute: () => root,
  path: INSTANCE_SETTINGS_PATH,
  component: InstanceSettingsPage,
});

const signUpSettings = createRoute({
  getParentRoute: () => root,
  path: SIGN_UP_SETTINGS_PATH,
  component: SignUpSettingsPage,
});

const apiKeysSettings = createRoute({
  getParentRoute: () => root,
  path: API_KEYS_SETTINGS_PATH,
  component: ApiKeysPage,
});

const mcpSettings = createRoute({
  getParentRoute: () => root,
  path: MCP_SETTINGS_PATH,
  validateSearch: withScenario(parseMcpSearch),
  component: function McpSettingsRoute() {
    const raw: Record<string, unknown> = mcpSettings.useSearch();
    const navigate = mcpSettings.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <McpSettingsPage
        search={parseMcpSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const sendingLimits = createRoute({
  getParentRoute: () => root,
  path: SENDING_LIMITS_PATH,
  component: SendingLimitsPage,
});

const ips = createRoute({
  getParentRoute: () => root,
  path: IPS_PATH,
  component: function IpsRoute() {
    const navigate = ips.useNavigate();
    return <Ips onAdded={(address) => navigate({ to: ipPath(address) })} />;
  },
});

const suppressions = createRoute({
  getParentRoute: () => root,
  path: SUPPRESSIONS_PATH,
  validateSearch: withScenario(parseSuppressionsSearch),
  component: function SuppressionsRoute() {
    const raw: Record<string, unknown> = suppressions.useSearch();
    const navigate = suppressions.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <Suppressions
        search={parseSuppressionsSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const dmarc = createRoute({
  getParentRoute: () => root,
  path: DMARC_PATH,
  validateSearch: withScenario(parseDmarcSearch),
  component: function DmarcRoute() {
    const raw: Record<string, unknown> = dmarc.useSearch();
    const navigate = dmarc.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <Dmarc
        search={parseDmarcSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const tlsReports = createRoute({
  getParentRoute: () => root,
  path: TLS_REPORTS_PATH,
  validateSearch: withScenario(parseTlsReportsSearch),
  component: function TlsReportsRoute() {
    const raw: Record<string, unknown> = tlsReports.useSearch();
    const navigate = tlsReports.useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <TlsReports
        search={parseTlsReportsSearch(raw)}
        onSearchChange={(next) =>
          navigate({ search: { ...next, scenario }, replace: true, resetScroll: false })
        }
      />
    );
  },
});

const providersSettings = createRoute({
  getParentRoute: () => root,
  path: PROVIDERS_SETTINGS_PATH,
  validateSearch: withScenario(parseProvidersSearch),
  component: function ProvidersRoute() {
    const raw: Record<string, unknown> = providersSettings.useSearch();
    const navigate = useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <ProvidersPage
        search={parseProvidersSearch(raw)}
        onSearchChange={(next) =>
          navigate({ to: PROVIDERS_SETTINGS_PATH, search: { ...next, scenario }, replace: true })
        }
        onNavigate={(href) => navigate({ ...splitHref(href), search: { scenario } })}
      />
    );
  },
});

const connectProvider = createRoute({
  getParentRoute: () => root,
  path: CONNECT_PROVIDER_PATH,
  validateSearch: withScenario(parseConnectSearch),
  component: function ConnectProviderRoute() {
    const raw: Record<string, unknown> = connectProvider.useSearch();
    return <ConnectProviderPage search={parseConnectSearch(raw)} />;
  },
});

const providerSettings = createRoute({
  getParentRoute: () => root,
  path: providerPath("$id"),
  component: function ProviderRoute() {
    const { id } = providerSettings.useParams() as { id: string };
    const navigate = useNavigate();
    return <ProviderPage id={id} onNavigate={(href) => navigate(splitHref(href))} />;
  },
});

const queues = createRoute({
  getParentRoute: () => root,
  path: QUEUES_PATH,
  component: Queues,
});

export const router = createRouter({
  routeTree: root.addChildren([
    home,
    overview,
    messages,
    messageRoute("timeline"),
    messageRoute("headers"),
    metrics,
    queues,
    domains,
    domain,
    dmarc,
    tlsReports,
    ips,
    settings,
    login,
    signup,
    consent,
    instanceSettings,
    sendingLimits,
    apiKeysSettings,
    mcpSettings,
    signUpSettings,
    queue,
    ipRoute,
    suppression,
    reports,
    report,
    webhooks,
    developers,
    requestLogs,
    requestLog,
    webhook,
    webhookDelivery,
    suppressions,
    ...metricRoutes,
    providersSettings,
    connectProvider,
    providerSettings,
  ]),
  parseSearch,
  stringifySearch,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
