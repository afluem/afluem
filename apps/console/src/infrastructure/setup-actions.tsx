import { Alert, Button, Dialog, Field, Input, Select, useToast } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Plus } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { api } from "../api/index.ts";
import { discoveredIpsQuery, ipPoolsQuery } from "../queries.ts";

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

/** Add IP: the instance allocates an address in the pool, provisions it and starts its warm-up. */
export function AddIp({ onAdded }: { onAdded?: (address: string) => void }) {
  const pools = useQuery(ipPoolsQuery());
  const [open, setOpen] = useState(false);
  const [pool, setPool] = useState("");
  const first = useRef<HTMLSelectElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const list = pools.data?.data ?? [];
  const chosen = pool || list[0]?.id || "";
  const name = list.find((p) => p.id === chosen)?.name ?? chosen;
  const add = useMutation({
    mutationFn: () => api.addIp(chosen),
    onSuccess: async (ip) => {
      setOpen(false);
      toast.add({ kind: "ok", title: `Provisioning ${ip.address} in ${name}` });
      await queryClient.invalidateQueries({ queryKey: ["ip-pools"] });
      onAdded?.(ip.address);
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) add.reset();
      }}
    >
      <Dialog.Trigger render={<Button variant="primary" />}>
        <Plus size={16} aria-hidden />
        Add IP
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            add.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Add IP</Dialog.Title>
            <Dialog.Description>
              The instance allocates an address, checks it against the blocklists, sets its reverse
              DNS, adds it to the instance's SPF record and starts a 30-day warm-up at 50 messages a
              day.
            </Dialog.Description>
            {add.isError ? (
              <Alert tone="fail" title="The IP was not added.">
                {add.error.message}
              </Alert>
            ) : null}
            <Field label="Pool">
              <Select
                ref={first}
                value={chosen}
                onChange={(event) => setPool(event.currentTarget.value)}
              >
                {list.map((p) => (
                  <option key={p.id} value={p.id}>
                    {`${p.name}, ${p.ips.length} IPs`}
                  </option>
                ))}
              </Select>
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={add.isPending} disabled={!chosen}>
              Add IP
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

/** Adopt IP: an Elastic IP of the Region tagged afluem=sending joins a pool and keeps its reverse DNS. */
export function AdoptIp({ onAdopted }: { onAdopted?: (address: string) => void }) {
  const [open, setOpen] = useState(false);
  const [pool, setPool] = useState("");
  const [allocation, setAllocation] = useState("");
  const first = useRef<HTMLSelectElement>(null);
  const pools = useQuery(ipPoolsQuery());
  const discovered = useQuery({ ...discoveredIpsQuery(), enabled: open });
  const queryClient = useQueryClient();
  const toast = useToast();
  const list = pools.data?.data ?? [];
  const found = discovered.data?.data ?? [];
  const adoptable = found.filter((d) => d.adoptable);
  const blocked = found.filter((d) => !d.adoptable);
  const chosenPool = pool || list[0]?.id || "";
  const chosen = allocation || adoptable[0]?.allocation_id || "";
  const name = list.find((p) => p.id === chosenPool)?.name ?? chosenPool;
  const adopt = useMutation({
    mutationFn: () => api.adoptIp(chosenPool, chosen),
    onSuccess: async (ip) => {
      setOpen(false);
      toast.add({ kind: "ok", title: `Adopted ${ip.address} into ${name}` });
      await queryClient.invalidateQueries({ queryKey: ["ip-pools"] });
      await queryClient.invalidateQueries({ queryKey: ["ips", "discovered"] });
      onAdopted?.(ip.address);
    },
  });
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) {
          adopt.reset();
          setAllocation("");
        }
      }}
    >
      <Dialog.Trigger render={<Button />}>
        <Download size={16} aria-hidden />
        Adopt IP
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (chosen) adopt.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Adopt IP</Dialog.Title>
            <Dialog.Description>
              An Elastic IP you already have, such as one warmed on another server, joins a pool. It
              keeps its reverse DNS, is checked against the blocklists, and Afluem never releases
              it.
            </Dialog.Description>
            {adopt.isError ? (
              <Alert tone="fail" title="The IP was not adopted.">
                {adopt.error.message}
              </Alert>
            ) : null}
            {discovered.isError ? (
              <Alert tone="fail" title="The Elastic IPs did not load.">
                {discovered.error.message}
              </Alert>
            ) : null}
            {discovered.isSuccess && found.length === 0 ? (
              <p>Every Elastic IP of the Region is already in a pool.</p>
            ) : null}
            {adoptable.length > 0 ? (
              <>
                <Field label="Elastic IP">
                  <Select
                    ref={first}
                    className="af-mono"
                    value={chosen}
                    onChange={(event) => setAllocation(event.currentTarget.value)}
                  >
                    {adoptable.map((d) => (
                      <option key={d.allocation_id} value={d.allocation_id}>
                        {`${d.address}, ${d.allocation_id}`}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label="Pool">
                  <Select
                    value={chosenPool}
                    onChange={(event) => setPool(event.currentTarget.value)}
                  >
                    {list.map((p) => (
                      <option key={p.id} value={p.id}>
                        {`${p.name}, ${p.ips.length} IPs`}
                      </option>
                    ))}
                  </Select>
                </Field>
              </>
            ) : null}
            {blocked.length > 0 ? (
              <Alert tone="warn" title={`${blocked.length} more cannot be adopted yet`}>
                <ul>
                  {blocked.map((d) => (
                    <li key={d.allocation_id}>
                      <code>{d.address}</code> {d.reason}
                    </li>
                  ))}
                </ul>
              </Alert>
            ) : null}
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button
              variant="primary"
              type="submit"
              loading={adopt.isPending}
              disabled={!chosen || !chosenPool}
            >
              Adopt IP
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}
