import {
  Alert,
  Button,
  Checkbox,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  Field,
  Input,
  PageHeader,
  SecretDialog,
  Status,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { api, type Webhook, type WebhookCreate, type WebhookCreated } from "../api/index.ts";
import { webhooksQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { dash, placeholder } from "./placeholder.tsx";
import { webhookPath } from "./webhooks-model.ts";

const COLUMNS: Column<Webhook>[] = [
  {
    id: "url",
    header: "Endpoint",
    mono: true,
    cell: (w) => w.url,
  },
  {
    id: "status",
    header: "Status",
    width: 120,
    cell: (w) =>
      w.status === "enabled" ? (
        <Status status="ok">Enabled</Status>
      ) : (
        <Status status="fail">Disabled</Status>
      ),
  },
  { id: "events", header: "Events", width: 260, mono: true, cell: (w) => w.events.join(", ") },
  {
    id: "deliveries",
    header: "Deliveries, 24h",
    width: 130,
    align: "end",
    mono: true,
    cell: (w) => formatCount(w.deliveries_24h),
  },
  {
    id: "success",
    header: "Success, 24h",
    width: 120,
    align: "end",
    mono: true,
    cell: (w) =>
      w.success_rate_24h === undefined ? dash : `${formatPercent(w.success_rate_24h)}%`,
  },
  {
    id: "last",
    header: "Last delivery, UTC",
    width: 160,
    align: "end",
    mono: true,
    cell: (w) => (w.last_delivery_at ? stamp(w.last_delivery_at) : dash),
  },
];

type EventChoice = WebhookCreate["events"][number];

const EVENT_CHOICES: { value: EventChoice; label: string }[] = [
  { value: "message.*", label: "Every message event" },
  { value: "message.delivered", label: "message.delivered" },
  { value: "message.deferred", label: "message.deferred" },
  { value: "message.returned", label: "message.returned" },
  { value: "message.complained", label: "message.complained" },
];

function CreateWebhook() {
  const [open, setOpen] = useState(false);
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<EventChoice[]>(["message.*"]);
  const [shown, setShown] = useState<WebhookCreated | null>(null);
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: () => api.createWebhook({ url, events }),
    onSuccess: (w) => {
      setOpen(false);
      setUrl("");
      setEvents(["message.*"]);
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
                  {create.error.message}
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
        Verify each request with this signing secret: the webhook-signature header carries an
        HMAC-SHA256 of the webhook-id, the webhook-timestamp and the body. The instance keeps the
        secret sealed and does not show it again.
      </SecretDialog>
    </>
  );
}

/** The endpoints that receive the instance's events, and how their deliveries went. */
export function Webhooks() {
  const hooks = useQuery(webhooksQuery());
  const data = hooks.data?.data;

  useTitle("Webhooks");

  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Webhooks"
        count={data ? formatCount(data.length) : undefined}
        actions={<CreateWebhook />}
      />
      {hooks.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Webhooks did not load."
          description={failure(hooks.error)}
        />
      ) : (
        <DataTable
          label="Webhooks"
          columns={COLUMNS}
          rows={data ?? []}
          rowKey={(w) => w.id}
          rowHref={(w) => webhookPath(w.id)}
          rowNavigation
          {...(data ? {} : placeholder(COLUMNS, 2))}
          empty={
            data ? (
              <EmptyState
                icon={<CloudOff size={16} aria-hidden />}
                title="No webhook is set up."
                description="Add an endpoint to receive delivery, deferral and bounce events."
              />
            ) : undefined
          }
        />
      )}
    </>
  );
}
