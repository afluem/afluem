import {
  Alert,
  Button,
  type Column,
  DataTable,
  Dialog,
  EmptyState,
  Field,
  Input,
  PageHeader,
  SecretDialog,
  Status,
  Toolbar,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { type ApiKey, type ApiKeyCreated, api } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { stamp } from "../infrastructure/messages-model.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { apiKeysQuery } from "../queries.ts";
import { useTitle } from "../title.ts";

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
      toast.add({ kind: "fail", title: "The key was not revoked.", description: error.message }),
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

function CreateApiKey() {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [shown, setShown] = useState<ApiKeyCreated | null>(null);
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: () => api.createApiKey(name),
    onSuccess: (k) => {
      setOpen(false);
      setName("");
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
                  {create.error.message}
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
        Send it as Authorization: Bearer to POST /v1/emails. The instance keeps only its hash, so
        this is the only time it is shown.
      </SecretDialog>
    </>
  );
}

const COLUMNS: Column<ApiKey>[] = [
  { id: "name", header: "Name", width: 200, cell: (k) => k.name },
  { id: "prefix", header: "Key", width: 170, mono: true, cell: (k) => `${k.prefix}_...` },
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
    cell: (k) => (k.revoked_at ? dash : <RevokeApiKey apiKey={k} />),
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
