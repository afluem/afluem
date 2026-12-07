import {
  Button,
  Card,
  CopyButton,
  DataTable,
  Dialog,
  EmptyState,
  Field,
  Input,
  KeyValue,
  LiveState,
  PageHeader,
  Panel,
  PanelRow,
  PanelSection,
  Status,
  Timeline,
  type TimelineItem,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, RefreshCw } from "lucide-react";
import { useState } from "react";
import {
  ApiError,
  api,
  type ProviderCheckRun,
  type ProviderConnectionDetail,
} from "../api/index.ts";
import { errorText, failure } from "../infrastructure/copy.ts";
import { providerConnectionQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { REGION_HEALTH } from "./providers.tsx";
import {
  CAPABILITY_LABEL,
  CAPABILITY_WORD,
  CREDENTIALS_LABEL,
  clock,
  count,
  MODE_LABEL,
  PROVIDER_LABEL,
  ROUTE_LABEL,
} from "./providers-model.ts";
import { PROVIDERS_SETTINGS_PATH } from "./settings-model.ts";

const minuteStamp = (iso: string) => `${iso.slice(5, 10)} ${iso.slice(11, 16)}`;

export const connectionName = (c: Pick<ProviderConnectionDetail, "provider" | "account_id">) =>
  `${PROVIDER_LABEL[c.provider]}, ${c.account_id ?? ""}`;

function runItem(run: ProviderCheckRun, credentials?: string): TimelineItem {
  const [first] = run.failures;
  if (first) {
    return {
      id: run.id,
      status: "fail",
      title: (
        <span className="wrap-anywhere">
          {run.failures.length === 1
            ? `${first.action} denied`
            : `${run.failures.length} permissions denied`}
        </span>
      ),
      detail: run.failures.map((f) => f.detail).join(" "),
      time: minuteStamp(run.checked_at),
    };
  }
  return {
    id: run.id,
    status: "ok",
    title:
      run.trigger === "connect" && credentials === "role"
        ? "Assumed with the external ID, refused without it"
        : `${run.passed} of ${run.total} passed`,
    time: minuteStamp(run.checked_at),
  };
}

export function CopyValue({ label, value }: { label: string; value: string }) {
  return (
    <>
      <dt>{label}</dt>
      <dd>
        <code>{value}</code>
        <CopyButton value={value} label={`Copy ${label}`} />
      </dd>
    </>
  );
}

export function DisconnectDialog({
  connection,
  open,
  onOpenChange,
  onDisconnected,
}: {
  connection: ProviderConnectionDetail;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDisconnected: () => void;
}) {
  const toast = useToast();
  const queryClient = useQueryClient();
  const [typed, setTyped] = useState("");
  const account = connection.account_id ?? "";
  const name = connectionName(connection);
  const disconnect = useMutation({
    mutationFn: () => api.disconnectProviderConnection(connection.id, { account_id: typed }),
    onSuccess: async () => {
      onOpenChange(false);
      setTyped("");
      toast.add({ kind: "ok", title: `Disconnected ${name}` });
      await queryClient.invalidateQueries({ queryKey: ["providers"] });
      onDisconnected();
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next);
        if (!next) {
          setTyped("");
          disconnect.reset();
        }
      }}
    >
      <Dialog.Popup>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (typed === account) disconnect.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>{`Disconnect ${name}?`}</Dialog.Title>
            <Dialog.Description>
              Afluem stops reading its events and account health at once. Nothing changes in AWS:
              the role, the queue and the event destinations stay until you remove them.
            </Dialog.Description>
            <Field
              label={`Type ${account} to confirm`}
              error={disconnect.isError ? errorText(disconnect.error) : undefined}
            >
              <Input
                mono
                autoComplete="off"
                value={typed}
                onChange={(event) => setTyped(event.currentTarget.value.trim())}
              />
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button
              type="submit"
              variant="danger"
              disabled={typed !== account}
              loading={disconnect.isPending}
            >
              Disconnect
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

export function ProviderPage({
  id,
  onNavigate,
}: {
  id: string;
  onNavigate: (href: string) => void;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const connection = useQuery(providerConnectionQuery(id));
  const c = connection.data;
  const [disconnecting, setDisconnecting] = useState(false);
  const verify = useMutation({
    mutationFn: () => api.checkProviderConnection(id),
    onSuccess: (next) => queryClient.setQueryData(providerConnectionQuery(id).queryKey, next),
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The checks did not run.", description: errorText(error) }),
  });

  useTitle(c ? connectionName(c) : "Provider");

  if (connection.isError && !c) {
    const missing = connection.error instanceof ApiError && connection.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Providers" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            missing ? "This connection is not on this instance." : "The connection did not load."
          }
          description={missing ? undefined : failure(connection.error)}
          action={
            <Button size="sm" render={<a href={PROVIDERS_SETTINGS_PATH} />}>
              All providers
            </Button>
          }
        />
      </>
    );
  }

  const stream = c?.event_stream;
  return (
    <>
      <PageHeader
        crumbs="Providers"
        title={c ? connectionName(c) : "-"}
        description={
          c
            ? `${MODE_LABEL[c.mode]} since ${c.created_at.slice(0, 10)}${c.created_by ? `, connected by ${c.created_by}` : ""}`
            : undefined
        }
        actions={
          <>
            <Button
              onClick={() => verify.mutate()}
              loading={verify.isPending}
              disabled={c?.status !== "connected"}
            >
              <RefreshCw size={16} aria-hidden />
              Verify now
            </Button>
            <Button variant="danger" onClick={() => setDisconnecting(true)} disabled={!c}>
              Disconnect
            </Button>
          </>
        }
      />
      <div className="af-split" aria-busy={!c}>
        <div className="af-stack af-stack--loose">
          <Card title="Regions" aside={<p>Now</p>}>
            <DataTable
              bare
              label="Account health by region"
              columns={REGION_HEALTH}
              rows={c?.regions ?? []}
              rowKey={(r) => r.region}
            />
          </Card>
          <Card
            title="Event stream"
            aside={stream ? <LiveState state="live" at={clock(stream.polled_at)} /> : undefined}
            padded
          >
            <KeyValue
              wide
              items={
                stream
                  ? [
                      { label: "Route", value: ROUTE_LABEL[stream.route] },
                      { label: "Queue", value: stream.queue_name, mono: true },
                      { label: "Sets", value: stream.configuration_sets.join(", "), mono: true },
                      { label: "In queue", value: count(stream.messages_in_queue), mono: true },
                      { label: "Lag", value: `${stream.lag_seconds} s`, mono: true },
                      { label: "Events, 24h", value: count(stream.events_24h), mono: true },
                    ]
                  : [{ label: "Route", value: c ? "Not set up" : "-" }]
              }
            />
          </Card>
          <Card title="Permission checks" aside={<p>Every 15m</p>}>
            <Timeline items={(c?.checks ?? []).map((run) => runItem(run, c?.credentials))} />
          </Card>
        </div>
        <Panel label="Connection">
          <PanelSection title="Connection">
            <PanelRow label="Provider">{c ? PROVIDER_LABEL[c.provider] : "-"}</PanelRow>
            <PanelRow label="Mode">{c ? MODE_LABEL[c.mode] : "-"}</PanelRow>
            <PanelRow label="Account">
              <span className="af-mono">{c?.account_id ?? "-"}</span>
            </PanelRow>
            <PanelRow label="Credentials">
              {c?.credentials ? CREDENTIALS_LABEL[c.credentials] : "-"}
            </PanelRow>
          </PanelSection>
          {c?.role_arn ? (
            <PanelSection title="Role">
              <dl className="af-kv af-kv--wide">
                <CopyValue label="Role ARN" value={c.role_arn} />
                {c.credentials === "role" ? (
                  <CopyValue label="External ID" value={c.external_id} />
                ) : null}
              </dl>
            </PanelSection>
          ) : null}
          <PanelSection title="Capabilities">
            {(c?.capabilities ?? []).map((cap) => (
              <PanelRow key={cap.id} label={CAPABILITY_LABEL[cap.id]}>
                {cap.state === "on" ? (
                  <Status status="ok">{CAPABILITY_WORD.on}</Status>
                ) : (
                  <span className="af-muted">{CAPABILITY_WORD[cap.state]}</span>
                )}
              </PanelRow>
            ))}
          </PanelSection>
        </Panel>
      </div>
      {c ? (
        <DisconnectDialog
          connection={c}
          open={disconnecting}
          onOpenChange={setDisconnecting}
          onDisconnected={() => onNavigate(PROVIDERS_SETTINGS_PATH)}
        />
      ) : null}
    </>
  );
}
