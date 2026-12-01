import {
  Alert,
  Avatar,
  Button,
  Composer,
  Dialog,
  RadioGroup,
  Tag,
  useShortcut,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, type ReactNode, useCallback, useContext, useMemo, useState } from "react";
import { api } from "../api/index.ts";
import { templatesQuery } from "../queries.ts";
import { journeyPath, NEW_JOURNEY_PATH } from "./journeys-model.ts";
import {
  NEW_NEWSLETTER_PATH,
  newsletterPath,
  TEMPLATES_PATH,
  templateForPrompt,
  topicFor,
} from "./messaging-model.ts";

type Kind = "newsletter" | "journey" | "template";

const KINDS = [
  { value: "newsletter", label: "Newsletter", hint: "One email to a topic, now or at a set time" },
  {
    value: "journey",
    label: "Journey",
    hint: "Emails that follow an event, with waits and conditions",
  },
  { value: "template", label: "Template", hint: "A layout and its blocks, reused by both" },
] satisfies { value: Kind; label: string; hint: string }[];

const PAGE: Record<Kind, string> = {
  newsletter: NEW_NEWSLETTER_PATH,
  journey: NEW_JOURNEY_PATH,
  template: TEMPLATES_PATH,
};

const NewContext = createContext<() => void>(() => {});

export const useNewDialog = () => useContext(NewContext);

export function NewDialog({
  open,
  onOpenChange,
  onNavigate,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onNavigate: (href: string) => void;
}) {
  const [kind, setKind] = useState<Kind>("newsletter");
  const [prompt, setPrompt] = useState("");
  const queryClient = useQueryClient();
  const templates = useQuery({ ...templatesQuery(), enabled: open });
  const guess = templateForPrompt(prompt);
  const guessName = templates.data?.data.find((t) => t.id === guess)?.name;
  const close = () => {
    onOpenChange(false);
    setPrompt("");
  };
  const draft = useMutation({
    mutationFn: (text: string) => {
      const template = templateForPrompt(text);
      return api.createNewsletter({ template, topic: topicFor(template), prompt: text });
    },
    onSuccess: async (n) => {
      close();
      await queryClient.invalidateQueries({ queryKey: ["newsletters"] });
      onNavigate(newsletterPath(n.id));
    },
  });
  const build = useMutation({
    mutationFn: (text: string) => api.createJourney({ prompt: text }),
    onSuccess: async (j) => {
      close();
      await queryClient.invalidateQueries({ queryKey: ["journeys"] });
      onNavigate(journeyPath(j.id));
    },
  });
  const failed = draft.isError ? draft.error : build.isError ? build.error : undefined;
  const send = (text: string) => {
    if (kind === "newsletter") draft.mutate(text);
    else if (kind === "journey") build.mutate(text);
    else go();
  };
  const go = () => {
    close();
    onNavigate(PAGE[kind]);
  };
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next);
        if (!next) {
          draft.reset();
          build.reset();
        }
      }}
    >
      <Dialog.Popup wide>
        <Dialog.Body className="af-form">
          <Dialog.Title>New</Dialog.Title>
          {failed ? (
            <Alert tone="fail" title="The draft was not made.">
              {failed.message}
            </Alert>
          ) : null}
          <RadioGroup label="Kind" value={kind} onValueChange={setKind} options={KINDS} />
          <div className="af-stack af-stack--tight">
            <span className="af-author">
              <Avatar kind="agent" />
              Ask the agent to draft it
            </span>
            <Composer
              label="Ask the agent to draft it"
              placeholder={
                kind === "journey"
                  ? "Win back the trials that canceled, with an offer if they open the first email"
                  : "Write the November product update from the changelog since Nov 3"
              }
              value={prompt}
              onValueChange={setPrompt}
              onSend={send}
              tools={
                kind === "newsletter" && prompt.trim() && guessName ? (
                  <Tag>{`Template: ${guessName}`}</Tag>
                ) : undefined
              }
            />
          </div>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Button variant="primary" onClick={go} loading={draft.isPending || build.isPending}>
            {kind === "newsletter" ? "Choose a template" : "Continue"}
          </Button>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

export function NewProvider({
  children,
  onNavigate,
}: {
  children: ReactNode;
  onNavigate: (href: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const show = useCallback(() => setOpen(true), []);
  useShortcut(
    useMemo(() => ({ keys: "c", description: "New", group: "Messaging", run: show }), [show]),
  );
  return (
    <NewContext.Provider value={show}>
      {children}
      <NewDialog open={open} onOpenChange={setOpen} onNavigate={onNavigate} />
    </NewContext.Provider>
  );
}
