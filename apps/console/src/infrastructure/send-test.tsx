import {
  Alert,
  Button,
  Dialog,
  EmailInput,
  Field,
  InTransit,
  KeyValue,
  Receipt,
  RubberStamp,
  Select,
  useLink,
  useShortcut,
} from "@afluem/react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api, type MessageDetail, type MessageStatus } from "../api/index.ts";
import { domainsQuery, instanceQuery, ipPoolsQuery, messageQuery } from "../queries.ts";
import { errorText } from "./copy.ts";
import { receiptLines } from "./message.tsx";
import { messageHref, STATUS_WORD } from "./messages-model.ts";

const TONE: Record<MessageStatus, "ok" | "warn" | "fail"> = {
  sent: "ok",
  delivered: "ok",
  deferred: "warn",
  returned: "fail",
};

export function SendTestButton({ onOpen }: { onOpen: () => void }) {
  useShortcut({ keys: "c", description: "Send test", group: "Infrastructure", run: onOpen });
  return (
    <Button variant="primary" onClick={onOpen}>
      <Send size={16} aria-hidden />
      Send test
    </Button>
  );
}

const WINDOW = { window: "24h" } as const;

/** The first attempt has finished once the message has a session, or a final status. */
const attempted = (m: MessageDetail | undefined) =>
  Boolean(m && (m.sessions.length > 0 || m.status === "delivered" || m.status === "returned"));

function Result({ to, message }: { to: string; message: MessageDetail }) {
  const s = message.sessions.at(-1);
  const link = useLink();
  return (
    <>
      <Dialog.Title>{`Test to ${to}`}</Dialog.Title>
      <div className="af-verdict">
        <div>
          <RubberStamp
            tone={TONE[message.status]}
            code={s?.reply ? String(s.reply.code) : undefined}
          >
            {STATUS_WORD[message.status]}
          </RubberStamp>
          <KeyValue
            items={[
              {
                label: "Message",
                value: link({
                  href: messageHref(message.id, WINDOW),
                  className: "af-link af-mono",
                  children: message.id,
                }),
              },
              ...(s ? [{ label: "Took", value: `${s.duration_ms}ms`, mono: true }] : []),
            ]}
          />
        </div>
        {s ? (
          <div className="af-tray">
            <Receipt target={s.mx} lines={receiptLines(s)} />
          </div>
        ) : null}
      </div>
    </>
  );
}

/** Send test: one message to an address, queued ahead of the rest, then the receiver's answer read from the message as the delivery node tries it. */
export function SendTestDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const instance = useQuery(instanceQuery());
  const domains = useQuery(domainsQuery());
  const pools = useQuery(ipPoolsQuery());
  const ready = Boolean(instance.data && domains.data && pools.data);
  const hostname = instance.data?.hostname ?? "mail.example.com";
  const senders = [
    `postmaster@${hostname}`,
    ...(domains.data?.data ?? [])
      .filter((d) => d.status !== "pending")
      .map((d) => `postmaster@${d.name}`),
  ];
  const poolList = pools.data?.data ?? [];
  const [to, setTo] = useState("");
  const [from, setFrom] = useState("");
  const [pool, setPool] = useState("");
  const chosenFrom = from || senders[0] || "";
  const chosenPool = pool || poolList[0]?.name || "";
  const send = useMutation({
    mutationFn: () => api.sendTest({ to, from: chosenFrom, ip_pool: chosenPool }),
  });
  const messageId = send.data?.message_id ?? "";
  const message = useQuery({
    ...messageQuery(messageId, WINDOW),
    enabled: messageId !== "",
    placeholderData: undefined,
    refetchInterval: (query) => (attempted(query.state.data) ? false : 1000),
  });
  const finished = attempted(message.data) ? message.data : undefined;
  const phase =
    send.isPending || (send.data && !finished) ? "sending" : finished ? "result" : "form";
  const first = useRef<HTMLInputElement>(null);
  const done = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    if (phase === "result") done.current?.focus();
    if (phase === "form") first.current?.focus();
  }, [open, phase]);

  const ip = poolList.find((p) => p.name === chosenPool)?.ips[0]?.address ?? "";
  const stages = [
    `connect ${ip} -> mx.${to.split("@")[1] ?? ""}:25`,
    `EHLO ${hostname}`,
    "STARTTLS",
    `MAIL FROM:<${chosenFrom}>`,
    `RCPT TO:<${to}>`,
    "DATA",
  ];
  const [stage, setStage] = useState(0);
  useEffect(() => {
    if (phase !== "sending") return;
    setStage(0);
    const timer = window.setInterval(() => setStage((at) => Math.min(at + 1, 5)), 260);
    return () => window.clearInterval(timer);
  }, [phase]);

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        onOpenChange(next);
        if (!next) send.reset();
      }}
    >
      <Dialog.Popup
        className={phase === "result" ? "af-paper af-dialog--lg" : "af-paper"}
        wide
        initialFocus={phase === "result" ? done : first}
      >
        {phase === "result" && finished ? (
          <>
            <Dialog.Body className="af-form">
              <Result to={to} message={finished} />
            </Dialog.Body>
            <Dialog.Footer>
              <Button onClick={() => send.reset()}>Send another</Button>
              <Dialog.Close
                render={
                  <Button ref={done} variant="primary">
                    Done
                  </Button>
                }
              />
            </Dialog.Footer>
          </>
        ) : (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              send.mutate();
            }}
          >
            <Dialog.Body className="af-form">
              <Dialog.Title>Send test</Dialog.Title>
              {phase === "sending" ? (
                <InTransit
                  label={send.isPending ? `Queuing to ${to}` : `Sending to ${to}`}
                  stage={
                    <>
                      <span className="af-c">C:</span> {stages[stage]}
                    </>
                  }
                />
              ) : (
                <>
                  {send.isError ? (
                    <Alert tone="fail" title="The test was not sent.">
                      {errorText(send.error)}
                    </Alert>
                  ) : null}
                  <Field label="To">
                    <EmailInput
                      ref={first}
                      required
                      value={to}
                      onValueChange={setTo}
                      domains={(domains.data?.data ?? []).map((d) => d.name)}
                    />
                  </Field>
                  <Field label="From">
                    <Select
                      value={chosenFrom}
                      onChange={(event) => setFrom(event.currentTarget.value)}
                    >
                      {senders.map((s) => (
                        <option key={s}>{s}</option>
                      ))}
                    </Select>
                  </Field>
                  <Field label="IP pool">
                    <Select
                      value={chosenPool}
                      onChange={(event) => setPool(event.currentTarget.value)}
                    >
                      {poolList.map((p) => (
                        <option key={p.name} value={p.name}>
                          {`${p.name}, ${p.ips.map((x) => x.address).join(", ")}`}
                        </option>
                      ))}
                    </Select>
                  </Field>
                </>
              )}
            </Dialog.Body>
            <Dialog.Footer>
              <Dialog.Close render={<Button>Cancel</Button>} />
              <Button
                variant="primary"
                type="submit"
                loading={phase === "sending"}
                disabled={!ready && phase === "form"}
              >
                Send test
              </Button>
            </Dialog.Footer>
          </form>
        )}
      </Dialog.Popup>
    </Dialog.Root>
  );
}
