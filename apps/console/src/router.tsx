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
import { ArrowUpRight, BookOpen, CloudOff } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { ApiError } from "./api/errors.ts";
import { api, type User } from "./api/index.ts";
import { isAuthPath, LOGIN_PATH, parseAuthSearch, SIGNUP_PATH } from "./auth/auth-model.ts";
import { AuthPage } from "./auth/auth-page.tsx";
import { DOCS } from "./docs.ts";
import { MESSAGING } from "./features.ts";
import { Deferred } from "./infrastructure/deferred.tsx";
import { Delivered } from "./infrastructure/delivered.tsx";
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
import { ContactPage } from "./messaging/contact.tsx";
import { ContactImportPage, ContactImportStart } from "./messaging/contact-import.tsx";
import { Contacts } from "./messaging/contacts.tsx";
import {
  CONTACT_IMPORT_PATH,
  contactImportPath,
  contactPath,
  parseContactsSearch,
} from "./messaging/contacts-model.ts";
import { JourneyPage } from "./messaging/journey.tsx";
import { NewJourney } from "./messaging/journey-new.tsx";
import { Journeys } from "./messaging/journeys.tsx";
import {
  JOURNEY_TABS,
  type JourneyTab,
  journeyPath,
  NEW_JOURNEY_PATH,
  parseJourneyPageSearch,
  parseJourneysSearch,
} from "./messaging/journeys-model.ts";
import {
  CONTACTS_PATH,
  HOME_PATH,
  JOURNEYS_PATH,
  MESSAGING_PATH,
  NEW_NEWSLETTER_PATH,
  NEWSLETTER_TABS,
  NEWSLETTERS_PATH,
  type NewsletterTab,
  newsletterPath,
  parseNewslettersSearch,
  parseRecipientsSearch,
  parseTemplatePickSearch,
  REVIEW_PATH,
  TEMPLATES_PATH,
  TOPICS_PATH,
} from "./messaging/messaging-model.ts";
import { NewProvider } from "./messaging/new.tsx";
import { NewsletterPage } from "./messaging/newsletter.tsx";
import { Newsletters } from "./messaging/newsletters.tsx";
import { Home, Review, Templates, Topics } from "./messaging/pages.tsx";
import { TemplatePick } from "./messaging/template-pick.tsx";
import { authStateQuery, meQuery, newslettersQuery, queueQuery } from "./queries.ts";
import { parseSearch, stringifySearch } from "./search.ts";
import { ApiKeysPage } from "./settings/api-keys.tsx";
import { BrandSettingsPage } from "./settings/brand.tsx";
import { InstanceSettingsPage } from "./settings/instance.tsx";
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
  BRAND_SETTINGS_PATH,
  INSTANCE_SETTINGS_PATH,
  PROVIDERS_SETTINGS_PATH,
  SENDING_LIMITS_PATH,
  SETTINGS_PATH,
  SIGN_UP_SETTINGS_PATH,
} from "./settings/settings-model.ts";
import { SignUpSettingsPage } from "./settings/sign-up.tsx";
import { parseWindow } from "./windows.ts";

const OVERVIEW_PATH = "/infrastructure/overview";

/** The Infrastructure sidebar: what happens now, how delivery behaved, and (later) what is set up. */
function views(queued?: number, inReview?: number): ShellView[] {
  return allViews(queued, inReview).filter((v) => MESSAGING || v.id !== "messaging");
}

function allViews(queued?: number, inReview?: number): ShellView[] {
  return [
    {
      id: "messaging",
      label: "Messaging",
      icon: <PageIcon name="envelope" />,
      density: "comfortable",
      pages: [
        { group: "Now" },
        { id: "home", label: "Home", href: HOME_PATH, key: "h", icon: <PageIcon name="house" /> },
        {
          id: "review",
          label: "Review",
          href: REVIEW_PATH,
          key: "r",
          icon: <PageIcon name="receipt" />,
          count: inReview,
        },
        { group: "Send" },
        {
          id: "newsletters",
          label: "Newsletters",
          href: NEWSLETTERS_PATH,
          key: "n",
          icon: <PageIcon name="envelope" />,
        },
        {
          id: "journeys",
          label: "Journeys",
          href: JOURNEYS_PATH,
          key: "j",
          icon: <PageIcon name="loop" />,
        },
        {
          id: "templates",
          label: "Templates",
          href: TEMPLATES_PATH,
          key: "t",
          icon: <PageIcon name="page" />,
        },
        { group: "Audience" },
        {
          id: "contacts",
          label: "Contacts",
          href: CONTACTS_PATH,
          key: "c",
          icon: <PageIcon name="people" />,
        },
        {
          id: "topics",
          label: "Topics",
          href: TOPICS_PATH,
          key: "p",
          icon: <PageIcon name="signature" />,
        },
      ],
    },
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
      ],
    },
  ];
}

const pagesOf = (list: ShellView[]) =>
  list.flatMap((view) =>
    view.pages.filter((page): page is ShellPage => page !== "separator" && !("group" in page)),
  );

/** The pages the menus offer; ALL_PAGES also holds the ones a feature flag hides, so a path still names its page. */
const PAGES = pagesOf(views());

/** The documentation in the command menu, opened in a new tab. */
const HELP = [
  { label: "Docs", href: DOCS.home, keywords: ["help", "documentation"] },
  { label: "Quickstart", href: DOCS.quickstart, keywords: ["help", "start"] },
  { label: "Send from code", href: DOCS.sendEmail, keywords: ["api", "curl", "emails"] },
  { label: "Send over SMTP", href: DOCS.smtp, keywords: ["smtp", "587"] },
  { label: "Connect an agent", href: DOCS.mcp, keywords: ["mcp", "claude", "agent"] },
  { label: "API reference", href: DOCS.apiReference, keywords: ["openapi", "api"] },
];
const ALL_PAGES = pagesOf(allViews());

/** The sidebar page of a path: a metric tab is Metrics. */
export function pageOf(path: string) {
  if (path.startsWith(`${NEWSLETTERS_PATH}/`)) return "newsletters";
  if (path.startsWith(`${JOURNEYS_PATH}/`)) return "journeys";
  if (path.startsWith(`${CONTACTS_PATH}/`)) return "contacts";
  if (path === METRICS_PATH || path.startsWith(`${METRICS_PATH}/`)) return "metrics";
  if (path.startsWith(`${MESSAGES_PATH}/`)) return "messages";
  if (path.startsWith(`${DOMAINS_PATH}/`)) return "domains";
  if (path.startsWith(`${WEBHOOKS_PATH}/`)) return "webhooks";
  if (path.startsWith(`${REPORTS_PATH}/`)) return "reports";
  if (path.startsWith(`${QUEUES_PATH}/`)) return "queues";
  if (path.startsWith(`${IPS_PATH}/`)) return "ips";
  if (path.startsWith(`${SUPPRESSIONS_PATH}/`)) return "suppressions";
  return ALL_PAGES.find((page) => page.href === path)?.id ?? "";
}

export const viewOf = (path: string) =>
  path === MESSAGING_PATH || path.startsWith(`${MESSAGING_PATH}/`) ? "messaging" : "infrastructure";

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

const WORKSPACE_SETTINGS: SettingsGroup = {
  label: "Workspace",
  pages: [
    {
      id: "brand",
      label: "Brand",
      href: BRAND_SETTINGS_PATH,
      icon: <PageIcon name="signature" />,
    },
  ],
};

const SETTINGS: SettingsGroup[] = [
  ...(MESSAGING ? [WORKSPACE_SETTINGS] : []),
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
        id: "sign-up",
        label: "Sign up",
        href: SIGN_UP_SETTINGS_PATH,
        icon: <PageIcon name="people" />,
      },
    ],
  },
];

export const settingsPageOf = (path: string) =>
  path.startsWith(`${PROVIDERS_SETTINGS_PATH}/`)
    ? "providers"
    : (SETTINGS.flatMap((g) => g.pages).find((p) => p.href === path)?.id ?? "");

function Root() {
  const path = useRouterState({ select: (s) => s.location.pathname });
  return isAuthPath(path) ? <Outlet /> : <SignedIn />;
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
          description={me.error.message}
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
  const newsletters = useQuery(newslettersQuery());
  const view = viewOf(path);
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
        renderLink={({ href: to, ...props }) => <Link {...splitHref(to)} {...props} />}
      >
        <Outlet />
      </SettingsShell>
    );
  }
  return (
    <>
      <AppShell
        workspace={{ name: "afluem", initials: "af" }}
        user={{ name: user.name, email: user.email }}
        views={views(queue.data?.total, newsletters.data?.counts.in_review)}
        view={view}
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
        sidebarFooter={
          view === "infrastructure" ? (
            <>
              <a
                className="mb-2 flex h-9 items-center gap-3 rounded-sm px-2 text-ink-muted hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-focus"
                href={DOCS.home}
                target="_blank"
                rel="noreferrer"
              >
                <BookOpen size={18} aria-hidden />
                Docs
                <ArrowUpRight size={14} aria-hidden className="ml-auto" />
              </a>
              <InstanceHealth />
            </>
          ) : undefined
        }
      >
        {view === "messaging" ? (
          <NewProvider onNavigate={go}>
            <Outlet />
          </NewProvider>
        ) : (
          <Outlet />
        )}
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

const root = createRootRoute({ component: Root });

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

const home = createRoute({
  getParentRoute: () => root,
  path: "/",
  beforeLoad: ({ location }) => {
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
  path: `${QUEUES_PATH}/$provider`,
  component: function QueueRoute() {
    const { provider } = queue.useParams();
    return <QueuePage provider={provider} />;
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

const messaging = createRoute({
  getParentRoute: () => root,
  path: MESSAGING_PATH,
  beforeLoad: () => {
    throw redirect({ to: HOME_PATH, replace: true });
  },
});

const simple = <Path extends string>(path: Path, component: () => ReactNode) =>
  createRoute({ getParentRoute: () => root, path, component });

const newsletters = createRoute({
  getParentRoute: () => root,
  path: NEWSLETTERS_PATH,
  validateSearch: withScenario(parseNewslettersSearch),
  component: function NewslettersRoute() {
    const raw: Record<string, unknown> = newsletters.useSearch();
    return <Newsletters search={parseNewslettersSearch(raw)} />;
  },
});

const newNewsletter = createRoute({
  getParentRoute: () => root,
  path: NEW_NEWSLETTER_PATH,
  validateSearch: withScenario(parseTemplatePickSearch),
  component: function NewNewsletterRoute() {
    const raw: Record<string, unknown> = newNewsletter.useSearch();
    const navigate = useNavigate();
    return (
      <TemplatePick
        search={parseTemplatePickSearch(raw)}
        onNavigate={(href) => navigate(splitHref(href))}
      />
    );
  },
});

const newsletterRoute = (tab: NewsletterTab) => {
  const route = createRoute({
    getParentRoute: () => root,
    path: newsletterPath("$id", tab),
    validateSearch: withScenario((search) =>
      tab === "recipients" ? parseRecipientsSearch(search) : {},
    ),
    component: function NewsletterRoute() {
      const { id } = route.useParams() as { id: string };
      const raw: Record<string, unknown> = route.useSearch();
      const navigate = useNavigate();
      const scenario = scenarioOf(raw);
      return (
        <NewsletterPage
          id={id}
          tab={tab}
          onNavigate={(href) => navigate(splitHref(href))}
          search={parseRecipientsSearch(raw)}
          onSearchChange={(next) =>
            navigate({
              to: newsletterPath(id, "recipients"),
              search: { ...next, scenario },
              replace: true,
            })
          }
        />
      );
    },
  });
  return route;
};

const journeys = createRoute({
  getParentRoute: () => root,
  path: JOURNEYS_PATH,
  validateSearch: withScenario(parseJourneysSearch),
  component: function JourneysRoute() {
    const raw: Record<string, unknown> = journeys.useSearch();
    const navigate = useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <Journeys
        search={parseJourneysSearch(raw)}
        onSearchChange={(next) =>
          navigate({ to: JOURNEYS_PATH, search: { ...next, scenario }, replace: true })
        }
      />
    );
  },
});

const newJourney = createRoute({
  getParentRoute: () => root,
  path: NEW_JOURNEY_PATH,
  component: function NewJourneyRoute() {
    const navigate = useNavigate();
    return <NewJourney onNavigate={(href) => navigate(splitHref(href))} />;
  },
});

const journeyRoute = (tab: JourneyTab, step = false) => {
  const route = createRoute({
    getParentRoute: () => root,
    path: step ? `${JOURNEYS_PATH}/$id/steps/$step` : journeyPath("$id", tab),
    validateSearch: withScenario(parseJourneyPageSearch),
    component: function JourneyRoute() {
      const params = route.useParams() as { id: string; step?: string };
      const raw: Record<string, unknown> = route.useSearch();
      const navigate = useNavigate();
      const scenario = scenarioOf(raw);
      return (
        <JourneyPage
          id={params.id}
          tab={tab}
          step={params.step}
          search={parseJourneyPageSearch(raw)}
          onSearchChange={(next) =>
            navigate({
              to: journeyPath(params.id, tab),
              search: { ...next, scenario },
              replace: true,
            })
          }
          onNavigate={(href) => navigate(splitHref(href))}
        />
      );
    },
  });
  return route;
};

const contacts = createRoute({
  getParentRoute: () => root,
  path: CONTACTS_PATH,
  validateSearch: withScenario(parseContactsSearch),
  component: function ContactsRoute() {
    const raw: Record<string, unknown> = contacts.useSearch();
    const navigate = useNavigate();
    const scenario = scenarioOf(raw);
    return (
      <Contacts
        search={parseContactsSearch(raw)}
        onSearchChange={(next) =>
          navigate({ to: CONTACTS_PATH, search: { ...next, scenario }, replace: true })
        }
        onNavigate={(href) => navigate(splitHref(href))}
      />
    );
  },
});

const contact = createRoute({
  getParentRoute: () => root,
  path: contactPath("$id"),
  component: function ContactRoute() {
    const { id } = contact.useParams() as { id: string };
    return <ContactPage id={id} />;
  },
});

const contactImportStart = createRoute({
  getParentRoute: () => root,
  path: CONTACT_IMPORT_PATH,
  component: function ContactImportStartRoute() {
    const navigate = useNavigate();
    return <ContactImportStart onNavigate={(href) => navigate(splitHref(href))} />;
  },
});

const contactImport = createRoute({
  getParentRoute: () => root,
  path: contactImportPath("$id"),
  component: function ContactImportRoute() {
    const { id } = contactImport.useParams() as { id: string };
    return <ContactImportPage id={id} />;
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

const brandSettings = createRoute({
  getParentRoute: () => root,
  path: BRAND_SETTINGS_PATH,
  component: BrandSettingsPage,
});

const queues = createRoute({
  getParentRoute: () => root,
  path: QUEUES_PATH,
  component: Queues,
});

/** The Messaging pages and the brand, which only they use. */
function messagingRoutes() {
  return [
    messaging,
    simple(HOME_PATH, Home),
    simple(REVIEW_PATH, Review),
    journeys,
    newJourney,
    ...JOURNEY_TABS.map((tab) => journeyRoute(tab)),
    journeyRoute("journey", true),
    simple(TEMPLATES_PATH, Templates),
    contacts,
    contactImportStart,
    contactImport,
    contact,
    simple(TOPICS_PATH, Topics),
    newsletters,
    newNewsletter,
    ...NEWSLETTER_TABS.map(newsletterRoute),
    brandSettings,
  ];
}

/** While Messaging is off, its paths and the brand open the Overview. */
const messagingOff = [
  createRoute({
    getParentRoute: () => root,
    path: MESSAGING_PATH,
    beforeLoad: () => {
      throw redirect({
        to: OVERVIEW_PATH,
        search: { window: parseWindow(undefined) },
        replace: true,
      });
    },
  }),
  createRoute({
    getParentRoute: () => root,
    path: `${MESSAGING_PATH}/$`,
    beforeLoad: () => {
      throw redirect({
        to: OVERVIEW_PATH,
        search: { window: parseWindow(undefined) },
        replace: true,
      });
    },
  }),
  createRoute({
    getParentRoute: () => root,
    path: BRAND_SETTINGS_PATH,
    beforeLoad: () => {
      throw redirect({
        to: OVERVIEW_PATH,
        search: { window: parseWindow(undefined) },
        replace: true,
      });
    },
  }),
];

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
    instanceSettings,
    sendingLimits,
    apiKeysSettings,
    signUpSettings,
    queue,
    ipRoute,
    suppression,
    reports,
    report,
    webhooks,
    webhook,
    webhookDelivery,
    suppressions,
    ...metricRoutes,
    ...(MESSAGING ? messagingRoutes() : messagingOff),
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
