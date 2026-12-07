import type { ApiKey, Domain, InstanceSettings, IpAddress, IpPool } from "../api/index.ts";
import { DOCS } from "../docs.ts";
import { API_KEYS_SETTINGS_PATH, INSTANCE_SETTINGS_PATH } from "../settings/settings-model.ts";
import { DOMAINS_PATH, domainPath } from "./domains-model.ts";
import { IPS_PATH, ipLine, ipPath } from "./ips-model.ts";
import { formatCount } from "./metric-model.ts";

/** done: finished; working: the instance is on it; fix: needs a person; todo: not started. */
export type SetupState = "done" | "working" | "fix" | "todo";

export type SetupAction =
  | { kind: "link"; label: string; href: string; external?: boolean }
  | { kind: "send-test"; label: string };

export interface SetupStep {
  id: "instance" | "address" | "spf" | "domain" | "key" | "send";
  state: SetupState;
  title: string;
  detail?: string;
  actions: SetupAction[];
}

export interface SetupInput {
  settings: InstanceSettings;
  pools: IpPool[];
  domains: Domain[];
  keys: ApiKey[];
  /** Messages sent in the last 7 days. */
  sent: number;
}

const plural = (n: number, one: string, many: string) =>
  `${formatCount(n)} ${n === 1 ? one : many}`;

const READY = new Set<IpAddress["state"]>(["active", "warming"]);
const SENDING = new Set<Domain["status"]>(["verified", "attention"]);

function instanceStep({ settings }: SetupInput): SetupStep {
  const cert = settings.certificate;
  if (!settings.hostname) {
    return {
      id: "instance",
      state: "todo",
      title: "Name the instance",
      detail: "AFLUEM_HOSTNAME, then a restart",
      actions: [{ kind: "link", label: "Configuration", href: DOCS.configuration, external: true }],
    };
  }
  if (cert && cert.status !== "ok") {
    return {
      id: "instance",
      state: "fix",
      title: `The certificate of ${settings.hostname} needs a look`,
      detail: `Expires ${cert.expires_at.slice(0, 10)}`,
      actions: [{ kind: "link", label: "Instance settings", href: INSTANCE_SETTINGS_PATH }],
    };
  }
  return {
    id: "instance",
    state: "done",
    title: `Instance ${settings.hostname}`,
    detail: cert ? `Certificate until ${cert.expires_at.slice(0, 10)}` : undefined,
    actions: [],
  };
}

function addressStep({ pools }: SetupInput): SetupStep {
  const ips = pools.flatMap((p) => p.ips);
  const ready = ips.filter((ip) => READY.has(ip.state));
  if (ready.length > 0) {
    return {
      id: "address",
      state: "done",
      title:
        ready.length === 1
          ? `Sending address ${ready[0]?.address}`
          : `${plural(ready.length, "sending address", "sending addresses")} ready`,
      actions: [],
    };
  }
  const provisioning = ips.find((ip) => ip.state === "provisioning");
  if (provisioning) {
    return {
      id: "address",
      state: "working",
      title: `Sending address ${provisioning.address}`,
      detail: ipLine(provisioning),
      actions: [{ kind: "link", label: "Follow it", href: ipPath(provisioning.address) }],
    };
  }
  return {
    id: "address",
    state: "todo",
    title: "Add a sending address",
    detail: "The instance allocates it, sets its reverse DNS and starts its warm-up",
    actions: [
      { kind: "link", label: "IPs and pools", href: IPS_PATH },
      { kind: "link", label: "Amazon EC2", href: DOCS.amazonEc2, external: true },
    ],
  };
}

function spfStep({ settings, pools }: SetupInput): SetupStep {
  const { spf } = settings;
  if (spf.status === "ok") {
    const n = (spf.value.match(/ip4:/g) ?? []).length;
    return {
      id: "spf",
      state: "done",
      title: `SPF of the instance lists ${plural(n, "address", "addresses")}`,
      actions: [],
    };
  }
  const hasAddress = pools.some((p) => p.ips.length > 0);
  return {
    id: "spf",
    state: hasAddress ? "fix" : "todo",
    title: "Publish the instance's SPF record",
    detail: `TXT ${spf.host}`,
    actions: hasAddress
      ? [
          { kind: "link", label: "Instance settings", href: INSTANCE_SETTINGS_PATH },
          { kind: "link", label: "SPF record", href: DOCS.spfRecord, external: true },
        ]
      : [],
  };
}

function domainStep({ domains }: SetupInput): SetupStep {
  const sending = domains.filter((d) => SENDING.has(d.status));
  if (sending.length > 0) {
    const [first] = sending;
    return {
      id: "domain",
      state: "done",
      title:
        sending.length === 1
          ? `Sending domain ${first?.name}`
          : `${plural(sending.length, "sending domain", "sending domains")} verified`,
      actions: [],
    };
  }
  const waiting = domains[0];
  if (waiting) {
    return {
      id: "domain",
      state: "fix",
      title: `Publish the records of ${waiting.name}`,
      detail: waiting.status === "pending" ? "Not checked yet" : "A record does not match",
      actions: [
        { kind: "link", label: `Open ${waiting.name}`, href: domainPath(waiting.id) },
        { kind: "link", label: "Domain records", href: DOCS.domainRecords, external: true },
      ],
    };
  }
  return {
    id: "domain",
    state: "todo",
    title: "Add a sending domain",
    detail: "The domain in the From of your mail, or a subdomain such as news.example.com",
    actions: [
      { kind: "link", label: "Domains", href: DOMAINS_PATH },
      { kind: "link", label: "Domain records", href: DOCS.domainRecords, external: true },
    ],
  };
}

function keyStep({ keys }: SetupInput): SetupStep {
  const active = keys.filter((k) => !k.revoked_at);
  if (active.length > 0) {
    return {
      id: "key",
      state: "done",
      title:
        active.length === 1
          ? `API key ${active[0]?.name}`
          : `${plural(active.length, "API key", "API keys")}`,
      actions: [],
    };
  }
  return {
    id: "key",
    state: "todo",
    title: "Create an API key",
    detail: "For POST /v1/emails and SMTP on port 587",
    actions: [
      { kind: "link", label: "API keys", href: API_KEYS_SETTINGS_PATH },
      { kind: "link", label: "Create a key", href: DOCS.createKey, external: true },
    ],
  };
}

function sendStep({ sent }: SetupInput): SetupStep {
  if (sent > 0) {
    return {
      id: "send",
      state: "done",
      title: "First email sent",
      detail: `${formatCount(sent)} in 7 days`,
      actions: [],
    };
  }
  return {
    id: "send",
    state: "todo",
    title: "Send the first email",
    detail: "A test from the console, then from your code",
    actions: [
      { kind: "send-test", label: "Send test" },
      { kind: "link", label: "Send from code", href: DOCS.sendEmail, external: true },
    ],
  };
}

/**
 * What stands between the instance and its first email. The domain and the key can be done
 * while an address provisions; the first email waits for the rest, so it has no action before.
 */
export function setupSteps(input: SetupInput): SetupStep[] {
  const before = [
    instanceStep(input),
    addressStep(input),
    spfStep(input),
    domainStep(input),
    keyStep(input),
  ];
  const send = sendStep(input);
  const ready = before.every((s) => s.state === "done");
  return [...before, ready || send.state === "done" ? send : { ...send, actions: [] }];
}

/** Whether every step is done. */
export const setupDone = (steps: SetupStep[]) => steps.every((s) => s.state === "done");
