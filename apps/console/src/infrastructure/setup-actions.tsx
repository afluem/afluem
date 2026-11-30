import { Alert, Button, Dialog, Field, Input, Select, useToast } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { api } from "../api/index.ts";
import { ipPoolsQuery } from "../queries.ts";

function AddDialog({
  label,
  title,
  failed,
  pending,
  error,
  onSubmit,
  onOpenChange,
  open,
  first,
  children,
}: {
  label: string;
  title: string;
  failed: string;
  pending: boolean;
  error: Error | null;
  onSubmit: () => void;
  onOpenChange: (open: boolean) => void;
  open: boolean;
  first: React.RefObject<HTMLInputElement | null>;
  children: ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Trigger render={<Button variant="primary" />}>
        <Plus size={16} aria-hidden />
        {label}
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            onSubmit();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>{title}</Dialog.Title>
            {error ? (
              <Alert tone="fail" title={failed}>
                {error.message}
              </Alert>
            ) : null}
            {children}
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={pending}>
              {label}
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

/** Add domain: a sending domain, pending until its records are published and checked. */
export function AddDomain({ onAdded }: { onAdded?: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    mutationFn: () => api.addDomain(name),
    onSuccess: async (d) => {
      setOpen(false);
      setName("");
      toast.add({ kind: "ok", title: `Added ${d.name}` });
      await queryClient.invalidateQueries({ queryKey: ["domains"] });
      onAdded?.(d.id);
    },
  });
  return (
    <AddDialog
      label="Add domain"
      title="Add domain"
      failed="The domain was not added."
      pending={add.isPending}
      error={add.error}
      onSubmit={() => add.mutate()}
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) add.reset();
      }}
      first={first}
    >
      <Field label="Domain">
        <Input
          ref={first}
          required
          className="af-mono"
          value={name}
          onChange={(event) => setName(event.currentTarget.value)}
        />
      </Field>
    </AddDialog>
  );
}

/** Add IP: an address in a pool, warming from day 1. */
export function AddIp() {
  const pools = useQuery(ipPoolsQuery());
  const [open, setOpen] = useState(false);
  const [pool, setPool] = useState("");
  const [address, setAddress] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const list = pools.data?.data ?? [];
  const chosen = pool || list[0]?.id || "";
  const add = useMutation({
    mutationFn: () => api.addIp(chosen, address),
    onSuccess: (ip) => {
      setOpen(false);
      setAddress("");
      toast.add({
        kind: "ok",
        title: `Added ${ip.address} to ${list.find((p) => p.id === chosen)?.name ?? chosen}`,
      });
      return queryClient.invalidateQueries({ queryKey: ["ip-pools"] });
    },
  });
  return (
    <AddDialog
      label="Add IP"
      title="Add IP"
      failed="The IP was not added."
      pending={add.isPending}
      error={add.error}
      onSubmit={() => add.mutate()}
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) add.reset();
      }}
      first={first}
    >
      <Field label="Address">
        <Input
          ref={first}
          required
          className="af-mono"
          value={address}
          onChange={(event) => setAddress(event.currentTarget.value)}
        />
      </Field>
      <Field label="Pool">
        <Select value={chosen} onChange={(event) => setPool(event.currentTarget.value)}>
          {list.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
      </Field>
    </AddDialog>
  );
}
