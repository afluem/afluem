import {
  AppShell,
  type CommandItem,
  CommandMenu,
  type ShellPage,
  type ShellView,
} from "@afluem/react";
import {
  createRootRoute,
  createRoute,
  createRouter,
  Link,
  Outlet,
  redirect,
  useNavigate,
  useRouterState,
} from "@tanstack/react-router";
import { Activity, Inbox, Layers } from "lucide-react";
import { useMemo, useState } from "react";
import { InstanceHealth } from "./infrastructure/instance-health.tsx";
import { Messages } from "./infrastructure/messages.tsx";
import { MESSAGES_PATH, parseMessagesSearch } from "./infrastructure/messages-model.ts";
import { Overview } from "./infrastructure/overview.tsx";
import { parseSearch, stringifySearch } from "./search.ts";
import { parseWindow } from "./windows.ts";

export const OVERVIEW_PATH = "/infrastructure/overview";

const VIEWS: ShellView[] = [
  {
    id: "infrastructure",
    label: "Infrastructure",
    icon: <Layers size={16} aria-hidden />,
    density: "dense",
    pages: [
      {
        id: "overview",
        label: "Overview",
        href: OVERVIEW_PATH,
        key: "o",
        icon: <Activity size={16} aria-hidden />,
      },
      {
        id: "messages",
        label: "Messages",
        href: MESSAGES_PATH,
        key: "m",
        icon: <Inbox size={16} aria-hidden />,
      },
    ],
  },
];

const PAGES = VIEWS.flatMap((view) =>
  view.pages.filter((page): page is ShellPage => page !== "separator"),
);

/**
 * Splits an href from the design system, which may carry ?sort=... or
 * #anchor, into the parts TanStack Router takes separately.
 */
export function splitHref(href: string) {
  const url = new URL(href, "http://console.local");
  return {
    to: url.pathname,
    search: Object.fromEntries(url.searchParams),
    hash: url.hash.replace(/^#/, ""),
  };
}

function Shell() {
  const navigate = useNavigate();
  const go = (href: string) => navigate(splitHref(href));
  const path = useRouterState({ select: (s) => s.location.pathname });
  const [commandOpen, setCommandOpen] = useState(false);
  const commands: CommandItem[] = useMemo(
    () =>
      PAGES.map((page) => ({
        id: page.href,
        label: page.label,
        group: "Go to",
        icon: page.icon,
        keys: `g ${page.key}`,
        onSelect: () => navigate(splitHref(page.href)),
      })),
    [navigate],
  );
  return (
    <>
      <AppShell
        workspace={{ name: "afluem", initials: "af" }}
        user={{ name: "Local instance", email: "Accounts are not available yet" }}
        views={VIEWS}
        view="infrastructure"
        page={PAGES.find((page) => page.href === path)?.id ?? ""}
        settingsHref={OVERVIEW_PATH}
        onNavigate={go}
        renderLink={({ href, ...props }) => <Link {...splitHref(href)} {...props} />}
        onOpenCommandMenu={() => setCommandOpen(true)}
        onLogOut={() => {}}
        sidebarFooter={<InstanceHealth />}
      >
        <Outlet />
      </AppShell>
      <CommandMenu items={commands} open={commandOpen} onOpenChange={setCommandOpen} />
    </>
  );
}

const root = createRootRoute({ component: Shell });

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
          navigate({ search: (prev) => ({ ...prev, window: next }), replace: true })
        }
      />
    );
  },
});

const messages = createRoute({
  getParentRoute: () => root,
  path: MESSAGES_PATH,
  validateSearch: (search: Record<string, unknown>) => ({
    ...parseMessagesSearch(search),
    scenario: typeof search.scenario === "string" ? search.scenario : undefined,
  }),
  component: function MessagesRoute() {
    const raw: Record<string, unknown> = messages.useSearch();
    const navigate = messages.useNavigate();
    const scenario = typeof raw.scenario === "string" ? raw.scenario : undefined;
    return (
      <Messages
        search={parseMessagesSearch(raw)}
        onSearchChange={(next) => navigate({ search: { ...next, scenario }, replace: true })}
      />
    );
  },
});

export const router = createRouter({
  routeTree: root.addChildren([home, overview, messages]),
  parseSearch,
  stringifySearch,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
