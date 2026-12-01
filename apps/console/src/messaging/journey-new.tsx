import {
  Alert,
  Avatar,
  Button,
  Composer,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  RadioGroup,
  useLink,
} from "@afluem/react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, type JourneyRequest } from "../api/index.ts";
import { journeyPath } from "./journeys-model.ts";
import { JOURNEYS_PATH } from "./messaging-model.ts";

type Template = NonNullable<JourneyRequest["template"]>;

const TEMPLATES: {
  value: Template;
  label: string;
  hint: string;
  trigger: string;
  topic: string;
  steps: string;
}[] = [
  {
    value: "welcome",
    label: "Welcome series",
    hint: "Three emails over a week after a trial starts",
    trigger: "Event trial.started",
    topic: "Tips",
    steps: "3 emails, 2 waits, 1 condition",
  },
  {
    value: "win_back",
    label: "Win back",
    hint: "Two emails after a plan is canceled, the second with an offer",
    trigger: "Event subscription.canceled",
    topic: "Offers",
    steps: "2 emails, 1 wait, 1 condition",
  },
  {
    value: "event_follow_up",
    label: "Event follow-up",
    hint: "The recording, then the answers, after a webinar",
    trigger: "Event webinar.attended",
    topic: "Events",
    steps: "2 emails, 1 wait",
  },
  {
    value: "renewal",
    label: "Renewal reminders",
    hint: "Seven and two days before a plan renews",
    trigger: "7 days before renews_on",
    topic: "Product updates",
    steps: "2 emails, 1 wait, 1 condition",
  },
  {
    value: "blank",
    label: "Blank",
    hint: "One email and an exit",
    trigger: "Gets the topic Tips",
    topic: "Tips",
    steps: "1 email",
  },
];

export function NewJourney({ onNavigate }: { onNavigate: (href: string) => void }) {
  const [template, setTemplate] = useState<Template>("welcome");
  const [prompt, setPrompt] = useState("");
  const link = useLink();
  const queryClient = useQueryClient();
  const picked = TEMPLATES.find((t) => t.value === template) ?? TEMPLATES[0];
  const create = useMutation({
    mutationFn: (request: JourneyRequest) => api.createJourney(request),
    onSuccess: async (j) => {
      await queryClient.invalidateQueries({ queryKey: ["journeys"] });
      onNavigate(journeyPath(j.id));
    },
  });

  useEffect(() => {
    document.title = "New journey - afluem";
  }, []);

  return (
    <>
      <PageHeader
        crumbs="Journeys"
        title="New journey"
        actions={
          <>
            <Button render={(props) => link({ ...props, href: JOURNEYS_PATH })}>Cancel</Button>
            <Button
              variant="primary"
              loading={create.isPending && !prompt.trim()}
              onClick={() => create.mutate({ template })}
            >
              {`Use ${picked?.label ?? "template"}`}
            </Button>
          </>
        }
      />
      {create.isError ? (
        <Alert tone="fail" title="The journey was not made.">
          {create.error.message}
        </Alert>
      ) : null}
      <div className="af-split">
        <div className="af-stack af-stack--loose">
          <RadioGroup
            label="Start from"
            value={template}
            onValueChange={setTemplate}
            options={TEMPLATES.map(({ value, label, hint }) => ({ value, label, hint }))}
          />
          <div className="af-stack af-stack--tight">
            <span className="af-author">
              <Avatar kind="agent" />
              Ask the agent to build it
            </span>
            <Composer
              label="Ask the agent to build it"
              placeholder="Win back the trials that canceled this month, with an offer if they open the first email"
              value={prompt}
              onValueChange={setPrompt}
              onSend={(text) => create.mutate({ prompt: text })}
            />
          </div>
        </div>
        <Panel label={picked?.label ?? "Template"}>
          <PanelSection title="Starts on">
            <PanelRow label="Trigger">{picked?.trigger}</PanelRow>
            <PanelRow label="Topic">{picked?.topic}</PanelRow>
          </PanelSection>
          <PanelSection title="Steps">
            <PanelRow label={picked?.steps ?? "-"} />
          </PanelSection>
        </Panel>
      </div>
    </>
  );
}
