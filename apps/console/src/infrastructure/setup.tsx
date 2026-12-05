import { Button, Card, Timeline, type TimelineStatus } from "@afluem/react";
import { useQueries } from "@tanstack/react-query";
import { ArrowRight, ArrowUpRight, Send } from "lucide-react";
import { useState } from "react";
import { DOCS } from "../docs.ts";
import {
  apiKeysQuery,
  deliveryStatsQuery,
  domainsQuery,
  instanceSettingsQuery,
  ipPoolsQuery,
} from "../queries.ts";
import { SendTestDialog } from "./send-test.tsx";
import {
  type SetupAction,
  type SetupState,
  type SetupStep,
  setupDone,
  setupSteps,
} from "./setup-model.ts";

const STATUS: Record<SetupState, TimelineStatus> = {
  done: "ok",
  working: "waiting",
  fix: "warn",
  todo: "pending",
};

/** The setup the overview reads; undefined until every part answered. */
export function useSetup(): SetupStep[] | undefined {
  const [settings, pools, domains, keys, week] = useQueries({
    queries: [
      instanceSettingsQuery(),
      ipPoolsQuery(),
      domainsQuery(),
      apiKeysQuery(),
      deliveryStatsQuery("7d"),
    ],
  });
  if (!settings.data || !pools.data || !domains.data || !keys.data || !week.data) return undefined;
  return setupSteps({
    settings: settings.data,
    pools: pools.data.data,
    domains: domains.data.data,
    keys: keys.data.data,
    sent: week.data.totals.sent,
  });
}

function Action({
  action,
  primary,
  onSendTest,
}: {
  action: SetupAction;
  primary: boolean;
  onSendTest: () => void;
}) {
  const variant = primary ? "primary" : "secondary";
  if (action.kind === "send-test") {
    return (
      <Button size="sm" variant={variant} onClick={onSendTest}>
        <Send size={16} aria-hidden />
        {action.label}
      </Button>
    );
  }
  return (
    <Button
      size="sm"
      variant={variant}
      render={
        <a
          href={action.href}
          {...(action.external ? { target: "_blank", rel: "noreferrer" } : {})}
        />
      }
    >
      {action.label}
      {action.external ? (
        <ArrowUpRight size={16} aria-hidden />
      ) : (
        <ArrowRight size={16} aria-hidden />
      )}
    </Button>
  );
}

/** The steps to the first email, while one is not done. */
export function SetupChecklist({ steps }: { steps: SetupStep[] }) {
  const [testing, setTesting] = useState(false);
  if (setupDone(steps)) return null;
  const done = steps.filter((s) => s.state === "done").length;
  const next = steps.find((s) => s.state !== "done" && s.actions.length > 0)?.id;
  return (
    <div className="grid items-start gap-4 min-[1000px]:grid-cols-[minmax(0,2fr)_minmax(240px,1fr)]">
      <Card
        title="Set up sending"
        aside={<p className="af-muted">{`${done} of ${steps.length} done`}</p>}
        aria-label="Set up sending"
      >
        <Timeline
          items={steps.map((s) => ({
            id: s.id,
            status: STATUS[s.state],
            title: s.title,
            detail:
              s.detail || s.actions.length > 0 ? (
                <span className="flex flex-col items-start gap-2">
                  {s.detail ? <span>{s.detail}</span> : null}
                  {s.actions.length > 0 ? (
                    <span className="flex flex-wrap gap-2">
                      {s.actions.map((a, i) => (
                        <Action
                          key={a.label}
                          action={a}
                          primary={s.id === next && i === 0}
                          onSendTest={() => setTesting(true)}
                        />
                      ))}
                    </span>
                  ) : null}
                </span>
              ) : undefined,
          }))}
        />
        <SendTestDialog open={testing} onOpenChange={setTesting} />
      </Card>
      <DocsCard />
    </div>
  );
}

const DOC_LINKS = [
  { href: DOCS.quickstart, title: "Quickstart", detail: "From an empty server to the first email" },
  { href: DOCS.setUpSending, title: "Set up sending", detail: "What each step needs" },
  { href: DOCS.sendEmail, title: "Send from code", detail: "POST /v1/emails with an API key" },
  { href: DOCS.smtp, title: "Send over SMTP", detail: "Port 587, the API key as the password" },
  { href: DOCS.mcp, title: "Connect an agent", detail: "The MCP server at /mcp" },
  { href: DOCS.apiReference, title: "API reference", detail: "Every /v1 operation" },
];

/** Where the documentation answers what the steps leave open. */
export function DocsCard() {
  return (
    <Card title="Docs">
      <ul className="divide-y divide-line">
        {DOC_LINKS.map((d) => (
          <li key={d.href}>
            <a
              href={d.href}
              target="_blank"
              rel="noreferrer"
              className="group flex items-center justify-between gap-3 px-4 py-3 hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-focus"
            >
              <span className="min-w-0">
                <span className="block font-semibold">{d.title}</span>
                <span className="block text-ink-muted">{d.detail}</span>
              </span>
              <ArrowUpRight size={16} aria-hidden className="shrink-0 text-ink-muted" />
            </a>
          </li>
        ))}
      </ul>
    </Card>
  );
}
