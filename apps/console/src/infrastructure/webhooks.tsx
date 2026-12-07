import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  EmptyState,
  Field,
  Input,
  LinkList,
  PageHeader,
  SecretDialog,
  Segmented,
  Status,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { api, type WebhookCreate, type WebhookCreated, type WebhookFormat } from "../api/index.ts";
import { useAdmin, webhooksQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { FORMATS, webhookLine, webhookPath, webhooksSummary } from "./webhooks-model.ts";

type EventChoice = WebhookCreate["events"][number];

const EVENT_CHOICES: { value: EventChoice; label: string }[] = [
  { value: "message.*", label: "Every message event" },
  { value: "message.delivered", label: "message.delivered" },
  { value: "message.deferred", label: "message.deferred" },
  { value: "message.returned", label: "message.returned" },
  { value: "message.complained", label: "message.complained" },
  { value: "message.unsubscribed", label: "message.unsubscribed, from provider connections" },
  { value: "message.opened", label: "message.opened" },
  { value: "message.clicked", label: "message.clicked" },
];

function CreateWebhook() {
  const [open, setOpen] = useState(false);
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<EventChoice[]>(["message.*"]);
  const [format, setFormat] = useState<WebhookFormat>("afluem");
  const [shown, setShown] = useState<WebhookCreated | null>(null);
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: () => api.createWebhook({ url, events, format }),
    onSuccess: (w) => {
      setOpen(false);
      setUrl("");
      setEvents(["message.*"]);
      setFormat("afluem");
      setShown(w);
      return queryClient.invalidateQueries({ queryKey: ["webhooks"] });
    },
  });
  const all = events.includes("message.*");
  const toggle = (value: EventChoice, on: boolean) =>
    setEvents((prev) => (on ? [...prev, value] : prev.filter((e) => e !== value)));
  return (
    <>
      <Dialog.Root
        open={open}
        onOpenChange={(next) => {
          setOpen(next);
          if (!next) create.reset();
        }}
      >
        <Dialog.Trigger render={<Button variant="primary" />}>
          <Plus size={16} aria-hidden />
          Add endpoint
        </Dialog.Trigger>
        <Dialog.Popup initialFocus={first}>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              create.mutate();
            }}
          >
            <Dialog.Body className="af-form">
              <Dialog.Title>Add webhook endpoint</Dialog.Title>
              {create.isError ? (
                <Alert tone="fail" title="The endpoint was not added.">
                  {errorText(create.error)}
                </Alert>
              ) : null}
              <Field label="URL" help="An https URL that answers 2xx to a POST.">
                <Input
                  ref={first}
                  type="url"
                  required
                  maxLength={2048}
                  placeholder="https://hooks.example.com/afluem"
                  value={url}
                  onChange={(event) => setUrl(event.currentTarget.value)}
                />
              </Field>
              <Field
                label="Format"
                help={
                  {
                    afluem: "Afluem's events, signed with Standard Webhooks headers.",
                    resend:
                      "Resend's event names and body, signed with svix-* headers, for code written for Resend's webhooks.",
                    postmark:
                      "Postmark's records, sent with HTTP basic auth, for code written for Postmark's webhooks. Postmark has no event for a deferral.",
                    sendgrid:
                      "SendGrid's Event Webhook, signed with an ECDSA key, for code written for SendGrid's Signed Event Webhook.",
                    mailgun:
                      "Mailgun's event-data, signed in the body with the signing key, for code written for Mailgun's webhooks.",
                  }[format]
                }
              >
                <Segmented
                  label="Format"
                  value={format}
                  onValueChange={(next) => setFormat(next as WebhookFormat)}
                  options={[
                    { value: "afluem", label: FORMATS.afluem.label },
                    { value: "resend", label: FORMATS.resend.label },
                    { value: "postmark", label: FORMATS.postmark.label },
                    { value: "sendgrid", label: FORMATS.sendgrid.label },
                    { value: "mailgun", label: FORMATS.mailgun.label },
                  ]}
                />
              </Field>
              <fieldset className="af-stack">
                <legend>Events</legend>
                {EVENT_CHOICES.map((c) => (
                  <Checkbox
                    key={c.value}
                    label={c.label}
                    checked={events.includes(c.value)}
                    disabled={all && c.value !== "message.*"}
                    onChange={(event) => toggle(c.value, event.currentTarget.checked)}
                  />
                ))}
              </fieldset>
            </Dialog.Body>
            <Dialog.Footer>
              <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
              <Button
                variant="primary"
                type="submit"
                loading={create.isPending}
                disabled={events.length === 0}
              >
                Add endpoint
              </Button>
            </Dialog.Footer>
          </form>
        </Dialog.Popup>
      </Dialog.Root>
      <SecretDialog
        open={shown !== null}
        onOpenChange={(next) => {
          if (!next) setShown(null);
        }}
        title="Webhook endpoint added"
        secret={shown?.secret ?? ""}
      >
        {
          {
            afluem: `Verify each request with this signing secret: the ${FORMATS.afluem.signature} header carries an HMAC-SHA256 of the webhook-id, the webhook-timestamp and the body.`,
            resend:
              "Verify each request with this signing secret, as for Resend: resend.webhooks.verify or the Svix library checks the svix-signature header.",
            postmark:
              "These are the endpoint's basic auth credentials, user:password: check that the Authorization header carries them, as for Postmark's webhooks.",
            sendgrid:
              "This is the endpoint's verification key, as SendGrid shows it under Mail Settings: EventWebhook.verifySignature checks the X-Twilio-Email-Event-Webhook-Signature header with it.",
            mailgun:
              "This is the endpoint's webhook signing key, as for Mailgun: the body's signature is the HMAC-SHA256 of its timestamp and token under it.",
          }[shown?.format ?? "afluem"]
        }{" "}
        The instance keeps the secret sealed and does not show it again.
      </SecretDialog>
    </>
  );
}

/** The endpoints that receive the instance's events; each opens to its deliveries. */
export function Webhooks() {
  const admin = useAdmin();
  const hooks = useQuery(webhooksQuery());
  const data = hooks.data?.data;

  useTitle("Webhooks");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Webhooks"
        description={
          data && data.length > 0 ? webhooksSummary(data.map((w) => w.status)) : "\u00a0"
        }
        actions={
          <>
            <ApiRequestButton requests={[read("/v1/webhooks"), write("POST", "/v1/webhooks")]} />
            {admin ? <CreateWebhook /> : null}
          </>
        }
      />
      {hooks.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Webhooks did not load."
          description={failure(hooks.error)}
        />
      ) : data && data.length === 0 ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="No webhook is set up."
          description="Add an endpoint to receive delivery, deferral and bounce events."
        />
      ) : (
        <LinkList
          label="Webhooks"
          aria-busy={!data}
          navigation
          rows={(data ?? []).map((w) => ({
            id: w.id,
            href: webhookPath(w.id),
            title: w.url,
            mono: true,
            detail: webhookLine(w),
            end:
              w.status === "enabled" ? (
                <Status status="ok">Enabled</Status>
              ) : (
                <Status status="fail">Disabled</Status>
              ),
          }))}
        />
      )}
    </>
  );
}
