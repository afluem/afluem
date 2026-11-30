import { Alert, Button, Dialog, Field, Input, Select, useToast } from "@afluem/react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useRef, useState } from "react";
import { api, type Suppression } from "../api/index.ts";
import { suppressionQuery } from "../queries.ts";
import { topicLabel } from "./suppressions-model.ts";

const refresh = (queryClient: ReturnType<typeof useQueryClient>) =>
  queryClient.invalidateQueries({ queryKey: ["suppressions"] });

/** Add address: one manual record, for all mail or for marketing only. */
export function AddSuppression() {
  const [open, setOpen] = useState(false);
  const [recipient, setRecipient] = useState("");
  const [topic, setTopic] = useState("*");
  const [note, setNote] = useState("");
  const first = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    mutationFn: () => api.addSuppression({ recipient, topic, ...(note.trim() ? { note } : {}) }),
    onSuccess: (r) => {
      setOpen(false);
      setRecipient("");
      setNote("");
      toast.add({ kind: "ok", title: `Added ${r.recipient}` });
      return refresh(queryClient);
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
        Add address
      </Dialog.Trigger>
      <Dialog.Popup initialFocus={first}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            add.mutate();
          }}
        >
          <Dialog.Body className="af-form">
            <Dialog.Title>Add address</Dialog.Title>
            {add.isError ? (
              <Alert tone="fail" title="The address was not added.">
                {add.error.message}
              </Alert>
            ) : null}
            <Field label="Address">
              <Input
                ref={first}
                type="email"
                required
                className="af-mono"
                value={recipient}
                onChange={(event) => setRecipient(event.currentTarget.value)}
              />
            </Field>
            <Field label="Topic">
              <Select value={topic} onChange={(event) => setTopic(event.currentTarget.value)}>
                <option value="*">All mail</option>
                <option value="*marketing">Marketing</option>
              </Select>
            </Field>
            <Field label="Note">
              <Input
                maxLength={200}
                value={note}
                onChange={(event) => setNote(event.currentTarget.value)}
              />
            </Field>
          </Dialog.Body>
          <Dialog.Footer>
            <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
            <Button variant="primary" type="submit" loading={add.isPending}>
              Add address
            </Button>
          </Dialog.Footer>
        </form>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

const consequence = (r: Suppression) =>
  `${r.topic === "*" ? "Mail" : r.topic === "*marketing" ? "Marketing mail" : `Mail on ${r.topic}`} to ${r.recipient} is sent again, unless another record stops it.${
    r.reason === "hard_bounce"
      ? ` Its last message returned ${r.evidence?.replace("dsn:", "") ?? "5.1.1"}.`
      : ""
  }`;

/** Remove one record, after saying which mail goes out again. */
export function RemoveSuppression({ record }: { record: Suppression }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: () => api.removeSuppression(record.recipient, record.topic),
    onSuccess: () => {
      toast.add({
        kind: "ok",
        title: `Removed the ${topicLabel(record.topic).toLowerCase()} record of ${record.recipient}`,
      });
      return Promise.all([
        queryClient.resetQueries({ queryKey: suppressionQuery(record.recipient).queryKey }),
        refresh(queryClient),
      ]);
    },
    onError: (error: Error) =>
      toast.add({ kind: "fail", title: "The record was not removed.", description: error.message }),
  });
  return (
    <Dialog.Root>
      <Dialog.Trigger render={<Button size="sm" variant="ghost" loading={remove.isPending} />}>
        Remove
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body>
          <Dialog.Title>{`Remove the ${topicLabel(record.topic)} record of ${record.recipient}?`}</Dialog.Title>
          <Dialog.Description>{consequence(record)}</Dialog.Description>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Dialog.Close render={<Button variant="danger" onClick={() => remove.mutate()} />}>
            Remove record
          </Dialog.Close>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}
