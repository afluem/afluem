import { beforeEach, expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import {
  checkProviderConnection,
  createProviderConnection,
  disconnectProviderConnection,
  getProviderConnection,
  getProviderDiscovery,
  getProviderEventStream,
  listProviderConnections,
  putProviderEventStream,
  resetProviders,
  verifyProviderAccess,
} from "./providers.ts";

const NOW = Date.parse("2026-11-30T14:37:12Z") / 1000;

beforeEach(resetProviders);

const refusal = (run: () => unknown) => {
  try {
    run();
  } catch (error) {
    return error instanceof ApiError ? error.status : -1;
  }
  return 0;
};

test("the seeded account lists one row per region, and none in first-run", () => {
  const page = listProviderConnections({}, NOW, true);
  expect(page.data.map((r) => [r.region, r.production])).toEqual([
    ["us-east-1", true],
    ["eu-west-1", false],
  ]);
  expect(page.data[0]).toMatchObject({ bounce_rate: 0.012, complaint_rate: 0.0004 });
  expect(listProviderConnections({}, NOW, false)).toMatchObject({ data: [], total: 0 });
  expect(refusal(() => listProviderConnections({ limit: 0 }, NOW, true))).toBe(400);
});

test("a connection is observe only, and its first verify finds a permission denied", () => {
  const c = createProviderConnection({ provider: "amazon_ses", mode: "observe" }, NOW);
  expect(c).toMatchObject({ status: "pending", mode: "observe" });
  expect(c.external_id).toMatch(/^afl-ext-[0-9a-f]{24}$/);
  const request = {
    credentials: "role" as const,
    role_arn: "arn:aws:iam::210987654321:role/afluem-observe",
    regions: ["us-east-1"],
  };
  expect(refusal(() => getProviderDiscovery(c.id, NOW, true))).toBe(409);
  expect(verifyProviderAccess(c.id, request, NOW, true).passed).toBe(false);
  const second = verifyProviderAccess(c.id, request, NOW, true);
  expect(second).toMatchObject({ passed: true, account_id: "210987654321" });
  expect(
    getProviderDiscovery(c.id, NOW, true).identities.every((i) => i.region === "us-east-1"),
  ).toBe(true);
});

test("an account already connected is refused, and so is a role ARN that is not one", () => {
  const c = createProviderConnection({ provider: "amazon_ses", mode: "observe" }, NOW);
  const regions = ["us-east-1"];
  expect(
    refusal(() =>
      verifyProviderAccess(c.id, { credentials: "role", role_arn: "afluem", regions }, NOW, true),
    ),
  ).toBe(400);
  expect(
    refusal(() =>
      verifyProviderAccess(
        c.id,
        { credentials: "role", role_arn: "arn:aws:iam::123456789012:role/x", regions },
        NOW,
        true,
      ),
    ),
  ).toBe(409);
});

test("a new event stream reports its first event from its second read", () => {
  const c = createProviderConnection({ provider: "amazon_ses", mode: "observe" }, NOW);
  const access = { credentials: "instance" as const, regions: ["us-east-1"] };
  verifyProviderAccess(c.id, access, NOW, false);
  verifyProviderAccess(c.id, access, NOW, false);
  const body = {
    route: "sns" as const,
    queue_url: "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events",
    configuration_sets: ["prod-transactional"],
  };
  expect(
    refusal(() =>
      putProviderEventStream(c.id, { ...body, queue_url: "https://example.net/q" }, NOW, false),
    ),
  ).toBe(400);
  expect(
    refusal(() =>
      putProviderEventStream(c.id, { ...body, configuration_sets: ["staging"] }, NOW, false),
    ),
  ).toBe(422);
  const put = putProviderEventStream(c.id, body, NOW, false);
  expect(put.first_event_at).toBeUndefined();
  expect(put.publishing).toEqual([
    {
      configuration_set: "prod-transactional",
      region: "us-east-1",
      routes: ["sns"],
      event_destinations: ["SNS ses-events-legacy"],
    },
  ]);
  expect(getProviderEventStream(c.id, NOW, false).first_event_at).toBeUndefined();
  const arrived = getProviderEventStream(c.id, NOW, false);
  expect(arrived.first_event_at).toBeDefined();
  expect(arrived.events[0]?.type).toBe("DELIVERY");
  expect(listProviderConnections({}, NOW, false).data).toHaveLength(1);
});

test("Verify now adds a run, and Disconnect needs the account ID", () => {
  const runs = getProviderConnection("00000001-0000-7000-8000-0000000000b1", NOW, true).checks
    .length;
  expect(
    checkProviderConnection("00000001-0000-7000-8000-0000000000b1", NOW, true).checks,
  ).toHaveLength(runs + 1);
  expect(
    refusal(() =>
      disconnectProviderConnection(
        "00000001-0000-7000-8000-0000000000b1",
        "210987654321",
        NOW,
        true,
      ),
    ),
  ).toBe(422);
  expect(
    refusal(() =>
      disconnectProviderConnection("00000001-0000-7000-8000-0000000000b1", "1234", NOW, true),
    ),
  ).toBe(400);
  disconnectProviderConnection("00000001-0000-7000-8000-0000000000b1", "123456789012", NOW, true);
  expect(
    refusal(() => getProviderConnection("00000001-0000-7000-8000-0000000000b1", NOW, true)),
  ).toBe(404);
});
