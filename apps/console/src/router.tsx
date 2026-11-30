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
  useNavigate,
  useRouterState,
} from "@tanstack/react-router";
import { useMemo, useState } from "react";
import { Overview } from "./overview.tsx";

const VIEWS: ShellView[] = [
  {
    id: "infrastructure",
    label: "Infrastructure",
    density: "dense",
    pages: [{ id: "overview", label: "Overview", href: "/", key: "o" }],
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
        settingsHref="/"
        onNavigate={go}
        renderLink={({ href, ...props }) => <Link {...splitHref(href)} {...props} />}
        onOpenCommandMenu={() => setCommandOpen(true)}
        onLogOut={() => {}}
      >
        <Outlet />
      </AppShell>
      <CommandMenu items={commands} open={commandOpen} onOpenChange={setCommandOpen} />
    </>
  );
}

const root = createRootRoute({ component: Shell });
const overview = createRoute({ getParentRoute: () => root, path: "/", component: Overview });

export const router = createRouter({ routeTree: root.addChildren([overview]) });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
