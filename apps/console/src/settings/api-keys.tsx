import {
  Alert,
  Button,
  CodeBlock,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  Field,
  Input,
  PageHeader,
  SecretDialog,
  Segmented,
  Status,
  Toolbar,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { type ApiKey, type ApiKeyCreated, type ApiKeyPermission, api } from "../api/index.ts";
import { DOCS } from "../docs.ts";
import { errorText, failure } from "../infrastructure/copy.ts";
import { stamp } from "../infrastructure/messages-model.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { apiKeysQuery, domainsQuery, instanceSettingsQuery, meQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { keySnippets, type SnippetId } from "./key-snippets.ts";

function RevokeApiKey({ apiKey }: { apiKey: ApiKey }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const revoke = useMutation({
    mutationFn: () => api.revokeApiKey(apiKey.id),
    onSuccess: () => {
      toast.add({ kind: "ok", title: `Revoked ${apiKey.name}` });
      return queryClient.invalidateQueries({ queryKey: ["api-keys"] });
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The key was not revoked.", description: errorText(error) }),
  });
  return (
    <Dialog.Root>
      <Dialog.Trigger render={<Button size="sm" variant="ghost" loading={revoke.isPending} />}>
        Revoke
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body>
          <Dialog.Title>{`Revoke ${apiKey.name}?`}</Dialog.Title>
          <Dialog.Description>
            {`Requests that send ${apiKey.prefix}_... get 401 from now on. A revoked key cannot be restored.`}
          </Dialog.Description>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Dialog.Close render={<Button variant="danger" onClick={() => revoke.mutate()} />}>
            Revoke key
          </Dialog.Close>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

const hourly = (k: ApiKey) =>
  k.messages_per_hour ? `${formatCount(k.messages_per_hour)}/h` : "None";

function LimitApiKey({ apiKey }: { apiKey: ApiKey }) {
  const [open, setOpen] = useState(false);
  const [limit, setLimit] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const update = useMutation({
    mutationFn: () => api.updateApiKey(apiKey.id, { messages_per_hour: Number(limit || 0) }),
    onSuccess: (k) => {
      setOpen(false);
      toast.add({ kind: "ok", title: `${k.name}: ${hourly(k)}` });
      return queryClient.invalidateQueries({ queryKey: ["api-keys"] });
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) setLimit(apiKey.messages_per_hour ? String(apiKey.messages_per_hour) : "");
        else update.reset();
      }}
    >
      <Dialog.Trigger render={<Button size="sm" variant="ghost" />}>Limit</Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            update.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>{`Hourly limit of ${apiKey.name}`}</Dialog.Title>
            {update.isError ? (
              <Alert tone="fail" title="The limit was not saved.">
                {errorText(update.error)}
              </Alert>
            ) : null}
            <Field
              label="Messages per hour"
              help="Each recipient counts as one. A send past it gets 429. Empty removes the limit."
            >
              <Input
                ref={first}
                type="number"
                min={0}
                value={limit}
                onChange={(event) => setLimit(event.currentTarget.value)}
              />
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={update.isPending}>
              Save limit
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

/** How to use a new key: the API and SMTP, with the key in $AFLUEM_API_KEY. */
function KeyUse() {
  const domains = useQuery(domainsQuery());
  const settings = useQuery(instanceSettingsQuery());
  const me = useQuery(meQuery());
  const snippets = keySnippets({
    origin: window.location.origin,
    hostname: settings.data?.hostname,
    domains: domains.data?.data ?? [],
    to: me.data?.email,
  });
  const [tab, setTab] = useState<SnippetId>("api");
  const current = snippets.find((x) => x.id === tab) ?? snippets[0];
  const docs = tab === "smtp" ? DOCS.smtp : DOCS.sendEmail;
  return (
    <span className="flex min-w-0 max-w-full flex-col items-start gap-2">
      <Segmented
        label="Use it with"
        value={tab}
        onValueChange={(next) => setTab(next as SnippetId)}
        options={snippets.map((x) => ({ value: x.id, label: x.label }))}
      />
      {current ? (
        <CodeBlock
          className="w-full min-w-0 max-w-full [&_pre]:overflow-x-auto"
          title={current.title}
          code={current.code}
          copy
        />
      ) : null}
      <a className="af-link" href={docs} target="_blank" rel="noreferrer">
        Read the docs
      </a>
    </span>
  );
}

function CreateApiKey() {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [limit, setLimit] = useState("");
  const [permission, setPermission] = useState<ApiKeyPermission>("sending_access");
  const [shown, setShown] = useState<ApiKeyCreated | null>(null);
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: () =>
      api.createApiKey({
        name,
        permission,
        ...(limit ? { messages_per_hour: Number(limit) } : {}),
      }),
    onSuccess: (k) => {
      setOpen(false);
      setName("");
      setLimit("");
      setPermission("sending_access");
      setShown(k);
      return queryClient.invalidateQueries({ queryKey: ["api-keys"] });
    },
  });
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
          Create key
        </Dialog.Trigger>
        <Dialog.Popup initialFocus={first}>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              create.mutate();
            }}
          >
            <Dialog.Body className="af-form">
              <Dialog.Title>Create API key</Dialog.Title>
              {create.isError ? (
                <Alert tone="fail" title="The key was not created.">
                  {errorText(create.error)}
                </Alert>
              ) : null}
              <Field
                label="Name"
                help="What the key is for, such as the application that holds it."
              >
                <Input
                  ref={first}
                  required
                  maxLength={64}
                  value={name}
                  onChange={(event) => setName(event.currentTarget.value)}
                />
              </Field>
              <Field label="Access" help={PERMISSION_HELP[permission]}>
                <Segmented
                  label="Access"
                  value={permission}
                  onValueChange={(next) => setPermission(next as ApiKeyPermission)}
                  options={[
                    { value: "sending_access", label: PERMISSION_LABEL.sending_access },
                    { value: "full_access", label: PERMISSION_LABEL.full_access },
                  ]}
                />
              </Field>
              <Field
                label="Messages per hour"
                help="Optional. Each recipient counts as one; a send past it gets 429."
              >
                <Input
                  type="number"
                  min={1}
                  value={limit}
                  onChange={(event) => setLimit(event.currentTarget.value)}
                />
              </Field>
            </Dialog.Body>
            <Dialog.Footer>
              <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
              <Button variant="primary" type="submit" loading={create.isPending}>
                Create key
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
        title={`API key ${shown?.name ?? ""} created`}
        secret={shown?.key ?? ""}
      >
        {shown ? <KeyUse /> : null}
      </SecretDialog>
    </>
  );
}

export const PERMISSION_LABEL: Record<ApiKeyPermission, string> = {
  sending_access: "Sending",
  full_access: "Full access",
};

const PERMISSION_HELP: Record<ApiKeyPermission, string> = {
  sending_access: "Sends mail through the API, SMTP and the compatible APIs.",
  full_access: "Also manages domains and API keys through the compatible APIs, with your role.",
};

const COLUMNS: Column<ApiKey>[] = [
  { id: "name", header: "Name", width: 200, cell: (k) => k.name },
  { id: "prefix", header: "Key", width: 170, mono: true, cell: (k) => `${k.prefix}_...` },
  { id: "access", header: "Access", width: 120, cell: (k) => PERMISSION_LABEL[k.permission] },
  {
    id: "status",
    header: "Status",
    width: 110,
    cell: (k) =>
      k.revoked_at ? (
        <Status status="unknown">Revoked</Status>
      ) : (
        <Status status="ok">Active</Status>
      ),
  },
  {
    id: "limit",
    header: "Hourly limit",
    width: 120,
    align: "end",
    mono: true,
    cell: hourly,
  },
  {
    id: "created",
    header: "Created, UTC",
    width: 150,
    mono: true,
    cell: (k) => stamp(k.created_at),
  },
  {
    id: "used",
    header: "Last used, UTC",
    width: 150,
    mono: true,
    cell: (k) => (k.last_used_at ? stamp(k.last_used_at) : "Never"),
  },
  {
    id: "actions",
    header: "",
    align: "end",
    cell: (k) =>
      k.revoked_at ? (
        dash
      ) : (
        <>
          <LimitApiKey apiKey={k} />
          <RevokeApiKey apiKey={k} />
        </>
      ),
  },
];

/** The keys that send mail through POST /v1/emails. */
export function ApiKeysPage() {
  const keys = useQuery(apiKeysQuery());
  const k = keys.data;

  useTitle("API keys");

  if (keys.isError && !k) {
    return (
      <>
        <PageHeader crumbs="Settings" title="API keys" />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The API keys did not load."
          description={failure(keys.error)}
        />
      </>
    );
  }

  return (
    <>
      <PageHeader crumbs="Settings" title="API keys" actions={<CreateApiKey />} />
      <section className="af-stack" aria-labelledby="keys-heading">
        <Toolbar>
          <h2 id="keys-heading">Keys</h2>
        </Toolbar>
        <DataTable
          label="API keys"
          columns={COLUMNS}
          rows={k?.data ?? []}
          rowKey={(row) => row.id}
          empty="No keys yet. Create one to send mail through the API."
          {...(k ? {} : placeholder(COLUMNS, 4))}
        />
      </section>
    </>
  );
}
