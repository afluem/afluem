import {
  Alert,
  Button,
  EmptyState,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  Switch,
  Tabs,
  TemplatePicker,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect, useState } from "react";
import { api, type NewsletterTemplate } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { brandQuery, templatesQuery } from "../queries.ts";
import {
  blockSummary,
  FONT_LABEL,
  NEWSLETTERS_PATH,
  newsletterPath,
  type TemplatePickSearch,
  templatePickHref,
  topicFor,
} from "./messaging-model.ts";

const AGENT_PROMPT = "Draft from the changelog, Nov 3 to 30";

const inTab = (tab: TemplatePickSearch["tab"]) => (t: NewsletterTemplate) =>
  tab === "yours" ? t.kind === "saved" : t.kind !== "saved";

export function TemplatePick({
  search,
  onNavigate,
}: {
  search: TemplatePickSearch;
  onNavigate: (href: string) => void;
}) {
  const templates = useQuery(templatesQuery());
  const brand = useQuery(brandQuery());
  const queryClient = useQueryClient();
  const [picked, setPicked] = useState("");
  const [agent, setAgent] = useState(true);
  const all = templates.data?.data ?? [];
  const shown = all.filter(inTab(search.tab));
  const chosen = shown.find((t) => t.id === picked) ?? shown[0];
  const create = useMutation({
    mutationFn: (t: NewsletterTemplate) =>
      api.createNewsletter({
        template: t.id,
        topic: topicFor(t.id),
        ...(agent ? { prompt: AGENT_PROMPT } : {}),
      }),
    onSuccess: async (n) => {
      await queryClient.invalidateQueries({ queryKey: ["newsletters"] });
      onNavigate(newsletterPath(n.id));
    },
  });

  useEffect(() => {
    document.title = "Start from a template - afluem";
  }, []);

  const b = brand.data;
  return (
    <>
      <PageHeader
        crumbs="Newsletters"
        title="Start from a template"
        actions={
          <>
            <Button render={<a href={NEWSLETTERS_PATH} />}>Back</Button>
            <Button
              variant="primary"
              disabled={!chosen}
              loading={create.isPending}
              onClick={() => chosen && create.mutate(chosen)}
            >
              {chosen ? `Use ${chosen.name}` : "Use"}
            </Button>
          </>
        }
      />
      <Tabs
        label="Templates"
        current={search.tab ?? "ready"}
        tabs={[
          {
            id: "ready",
            label: "Ready to use",
            href: templatePickHref("ready"),
            count: all.filter((t) => t.kind === "starter").length,
          },
          {
            id: "yours",
            label: "Yours",
            href: templatePickHref("yours"),
            count: all.filter((t) => t.kind === "saved").length,
          },
        ]}
      />
      {create.isError ? (
        <Alert tone="fail" title="The draft was not made.">
          {create.error.message}
        </Alert>
      ) : null}
      {templates.isError && !templates.data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Templates did not load."
          description={failure(templates.error)}
        />
      ) : (
        <div className="af-split" aria-busy={!templates.data}>
          <TemplatePicker
            label="Template"
            value={chosen?.id ?? ""}
            onValueChange={setPicked}
            options={shown.map((t) => ({
              value: t.id,
              label: t.name,
              hint: t.hint,
              blocks: t.blocks,
            }))}
          />
          <Panel label={chosen?.name ?? "Template"}>
            <PanelSection title="Blocks">
              <ol className="af-stack af-stack--tight">
                {chosen
                  ? [...blockSummary(chosen.blocks), { id: "footer", label: "Footer" }].map((b) => (
                      <li key={b.id}>{b.label}</li>
                    ))
                  : null}
              </ol>
            </PanelSection>
            <PanelSection title="Brand">
              <PanelRow label="Logo">
                <span className="af-mono">{b?.logo ?? "-"}</span>
              </PanelRow>
              <PanelRow label="Color">
                <span className="af-mono">{b?.primary_color ?? "-"}</span>
              </PanelRow>
              <PanelRow label="Font">{b ? FONT_LABEL[b.font] : "-"}</PanelRow>
              <PanelRow label="Footer address">{b?.postal_address ?? "-"}</PanelRow>
            </PanelSection>
            <PanelSection title="Checks it passes as is">
              <PanelRow label="Plain text, no SVG, under 102 KB, footer">
                <span className="af-ok">
                  {chosen ? `${chosen.checks_passed} of ${chosen.checks_total}` : "-"}
                </span>
              </PanelRow>
            </PanelSection>
            <PanelSection title="Fill it with the agent">
              <Switch label={AGENT_PROMPT} checked={agent} onCheckedChange={setAgent} />
            </PanelSection>
          </Panel>
        </div>
      )}
    </>
  );
}
