import { expect, test } from "vitest";
import type { ApiKey, Domain, InstanceSettings, IpAddress, IpPool } from "../api/index.ts";
import { type SetupInput, setupDone, setupSteps } from "./setup-model.ts";

const settings = (spf: "ok" | "warn", value = ""): InstanceSettings =>
  ({
    hostname: "mail.example.com",
    certificate: {
      names: ["mail.example.com"],
      issuer: "Example CA",
      expires_at: "2026-12-28T00:00:00Z",
      status: "ok",
    },
    spf: { host: "_spf.mail.example.com", value, status: spf },
  }) as InstanceSettings;

const ip = (address: string, state: IpAddress["state"]): IpAddress =>
  ({ address, state, ptr_state: "matches", sent_24h: 0 }) as IpAddress;

const pool = (...ips: IpAddress[]): IpPool => ({ name: "default", sources: [], ips });

const domain = (name: string, status: Domain["status"]): Domain => ({
  id: `dom_${name}`,
  name,
  tracking: {
    opens: false,
    clicks: false,
    subdomain: "click",
    host: `click.${name}`,
    state: "off",
  },
  status,
  records: [],
  created_at: "2026-12-01T00:00:00Z",
});

const key = (name: string, revoked = false): ApiKey => ({
  id: name,
  name,
  prefix: "afl_abcdefgh",
  permission: "sending_access",
  created_at: "2026-12-01T00:00:00Z",
  ...(revoked ? { revoked_at: "2026-12-02T00:00:00Z" } : {}),
});

const fresh: SetupInput = {
  settings: settings("warn"),
  pools: [pool()],
  domains: [],
  keys: [],
  sent: 0,
};

const state = (input: SetupInput) => setupSteps(input).map((s) => `${s.id}:${s.state}`);

test("a fresh instance has its name and everything else to do; SPF waits for an address", () => {
  const steps = setupSteps(fresh);
  expect(state(fresh)).toEqual([
    "instance:done",
    "address:todo",
    "spf:todo",
    "domain:todo",
    "key:todo",
    "send:todo",
  ]);
  expect(steps.find((s) => s.id === "spf")?.actions).toEqual([]);
  expect(steps.find((s) => s.id === "send")?.actions).toEqual([]);
  expect(steps.find((s) => s.id === "domain")?.actions[0]).toMatchObject({
    href: "/infrastructure/domains",
  });
});

test("a provisioning address is the instance's work, and the SPF to publish becomes a fix", () => {
  const input = { ...fresh, pools: [pool(ip("203.0.113.30", "provisioning"))] };
  const steps = setupSteps(input);
  expect(state(input).slice(1, 3)).toEqual(["address:working", "spf:fix"]);
  expect(steps[1]?.actions[0]).toMatchObject({ href: "/infrastructure/ips/203.0.113.30" });
});

test("a domain that does not verify yet opens that domain", () => {
  const input = { ...fresh, domains: [domain("example.com", "failing")] };
  const step = setupSteps(input).find((s) => s.id === "domain");
  expect(step).toMatchObject({ state: "fix", title: "Publish the records of example.com" });
  expect(step?.actions[0]).toMatchObject({ href: "/infrastructure/domains/dom_example.com" });
});

test("revoked keys do not count, and the first send opens once the rest is done", () => {
  const ready: SetupInput = {
    settings: settings("ok", "v=spf1 ip4:203.0.113.24 ip4:203.0.113.25 -all"),
    pools: [pool(ip("203.0.113.24", "active"), ip("203.0.113.25", "warming"))],
    domains: [domain("example.net", "verified"), domain("example.org", "attention")],
    keys: [key("old", true), key("prod-billing")],
    sent: 0,
  };
  const steps = setupSteps(ready);
  expect(steps.map((s) => s.title)).toEqual([
    "Instance mail.example.com",
    "2 sending addresses ready",
    "SPF of the instance lists 2 addresses",
    "2 sending domains verified",
    "API key prod-billing",
    "Send the first email",
  ]);
  expect(steps[5]?.actions.map((a) => a.kind)).toEqual(["send-test", "link"]);
  expect(setupDone(steps)).toBe(false);
  expect(setupDone(setupSteps({ ...ready, sent: 12 }))).toBe(true);
});
