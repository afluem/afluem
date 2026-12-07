import { Alert, Button, Dialog, Field, Input, Select, useToast } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRightLeft, Pause, Play, Plus, Trash2 } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { api, type IpAddress, type IpPool } from "../api/index.ts";
import { ipPoolsQuery } from "../queries.ts";
import { errorText } from "./copy.ts";

/** A dialog with one form: the trigger, a title, what happens, the fields, and the action. */
function ActionDialog({
  trigger,
  title,
  description,
  failed,
  action,
  danger,
  disabled,
  run,
  children,
  initialFocus,
  onClosed,
}: {
  trigger: ReactNode;
  title: string;
  description: string;
  failed: string;
  action: string;
  danger?: boolean;
  disabled?: boolean;
  run: {
    mutate: (_: undefined, o: { onSuccess: () => void }) => void;
    isPending: boolean;
    error: Error | null;
    reset: () => void;
  };
  children?: ReactNode;
  initialFocus?: React.RefObject<HTMLElement | null>;
  onClosed?: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) {
          run.reset();
          onClosed?.();
        }
      }}
    >
      <Dialog.Trigger render={<Button />}>{trigger}</Dialog.Trigger>
      <Dialog.Popup initialFocus={initialFocus}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            run.mutate(undefined, {
              onSuccess: () => {
                setOpen(false);
                onClosed?.();
              },
            });
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>{title}</Dialog.Title>
            <Dialog.Description>{description}</Dialog.Description>
            {run.error ? (
              <Alert tone="fail" title={failed}>
                {errorText(run.error)}
              </Alert>
            ) : null}
            {children}
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button
              type="submit"
              variant={danger ? "danger" : "primary"}
              loading={run.isPending}
              disabled={disabled}
            >
              {action}
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

function useIpMutation<T>(fn: () => Promise<T>, done: (out: T) => string) {
  const toast = useToast();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: async (out) => {
      toast.add({ kind: "ok", title: done(out) });
      await queryClient.invalidateQueries({ queryKey: ["ip-pools"] });
      await queryClient.invalidateQueries({ queryKey: ["ips"] });
    },
  });
}

/** New pool: an empty pool that Add IP, Adopt IP or Move fills. */
export function NewPool() {
  const [name, setName] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const create = useIpMutation(
    () => api.createIpPool(name),
    (p: IpPool) => `Created pool ${p.name}`,
  );
  return (
    <ActionDialog
      trigger={
        <>
          <Plus size={16} aria-hidden />
          New pool
        </>
      }
      title="New pool"
      description="An empty pool. Add, adopt or move addresses into it."
      failed="The pool was not created."
      action="Create pool"
      disabled={name === ""}
      run={create}
      initialFocus={first}
      onClosed={() => setName("")}
    >
      <Field label="Name" help="Lowercase letters, digits and hyphens">
        <Input
          ref={first}
          required
          mono
          value={name}
          onChange={(event) => setName(event.currentTarget.value.trim())}
        />
      </Field>
    </ActionDialog>
  );
}

/** Delete pool: only an empty pool. */
export function DeletePool({ pool }: { pool: IpPool }) {
  const remove = useIpMutation(
    () => api.deleteIpPool(pool.name),
    () => `Deleted pool ${pool.name}`,
  );
  return (
    <ActionDialog
      trigger={
        <>
          <Trash2 size={16} aria-hidden />
          Delete
        </>
      }
      title={`Delete pool ${pool.name}?`}
      description="The pool has no addresses. Nothing changes in Amazon EC2."
      failed="The pool was not deleted."
      action="Delete pool"
      danger
      run={remove}
    />
  );
}

/** Move: the address sends for another pool from its next message. */
export function MoveIp({ ip, pool }: { ip: IpAddress; pool: string }) {
  const pools = useQuery(ipPoolsQuery());
  const others = (pools.data?.data ?? []).filter((p) => p.name !== pool);
  const [to, setTo] = useState("");
  const first = useRef<HTMLSelectElement>(null);
  const chosen = to || others[0]?.name || "";
  const name = chosen;
  const move = useIpMutation(
    () => api.moveIp(ip.address, chosen),
    () => `Moved ${ip.address} to ${name}`,
  );
  return (
    <ActionDialog
      trigger={
        <>
          <ArrowRightLeft size={16} aria-hidden />
          Move
        </>
      }
      title={`Move ${ip.address}`}
      description="It sends for the new pool from its next message. Its warm-up goes on where it was."
      failed="The address was not moved."
      action="Move"
      disabled={!chosen}
      run={move}
      initialFocus={first}
    >
      {others.length === 0 ? (
        <p>There is no other pool. Create one first.</p>
      ) : (
        <Field label="To pool">
          <Select ref={first} value={chosen} onChange={(event) => setTo(event.currentTarget.value)}>
            {others.map((p) => (
              <option key={p.name} value={p.name}>
                {`${p.name}, ${p.ips.length} IPs`}
              </option>
            ))}
          </Select>
        </Field>
      )}
    </ActionDialog>
  );
}

/** Pause: the pool sends from its other addresses until Resume. */
export function PauseIp({ ip }: { ip: IpAddress }) {
  const [reason, setReason] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const pause = useIpMutation(
    () => api.pauseIp(ip.address, reason || undefined),
    () => `Paused ${ip.address}`,
  );
  return (
    <ActionDialog
      trigger={
        <>
          <Pause size={16} aria-hidden />
          Pause
        </>
      }
      title={`Pause ${ip.address}?`}
      description="It sends nothing until it is resumed; its pool sends from its other addresses. Provisioning goes on."
      failed="The address was not paused."
      action="Pause"
      danger
      run={pause}
      initialFocus={first}
    >
      <Field label="Reason" help="Optional, shown on the address">
        <Input
          ref={first}
          maxLength={200}
          value={reason}
          onChange={(event) => setReason(event.currentTarget.value)}
        />
      </Field>
    </ActionDialog>
  );
}

/** Resume: sends from a paused address again, at once. */
export function ResumeIp({ ip }: { ip: IpAddress }) {
  const resume = useIpMutation(
    () => api.resumeIp(ip.address),
    () => `Resumed ${ip.address}`,
  );
  return (
    <Button loading={resume.isPending} onClick={() => resume.mutate()}>
      <Play size={16} aria-hidden />
      Resume
    </Button>
  );
}
