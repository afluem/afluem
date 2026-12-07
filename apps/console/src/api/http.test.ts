import { afterEach, expect, test, vi } from "vitest";
import { ApiError } from "./errors.ts";
import { createHttpApi } from "./http.ts";

afterEach(() => {
  vi.unstubAllGlobals();
});

function stubFetch(answer: () => Response) {
  const fetch = vi.fn(async (_request: Request) => answer());
  vi.stubGlobal("fetch", fetch);
  return () => {
    const request = fetch.mock.calls.at(-1)?.[0];
    const url = new URL(request?.url ?? "");
    return `${request?.method} ${url.pathname}${url.search}`;
  };
}

test("calls each operation at its path with its query", async () => {
  const last = stubFetch(() => Response.json({ data: [] }));
  const api = createHttpApi("http://instance.example");
  await api.getInstance();
  expect(last()).toBe("GET /v1/instance");
  await api.getDeliveryStats("7d");
  expect(last()).toBe("GET /v1/stats/delivery?window=7d");
  await api.listSourceStats("1h", 10);
  expect(last()).toBe("GET /v1/stats/sources?window=1h&limit=10");
  await api.listReplyStats({ window: "24h", limit: 5 });
  expect(last()).toBe("GET /v1/stats/replies?window=24h&limit=5");
  await api.listFindings();
  expect(last()).toBe("GET /v1/findings");
  await api.listDmarcSources({
    window: "30d",
    domain: "00000001-0000-7000-8000-0000000000d0",
    limit: 100,
  });
  expect(last()).toBe(
    "GET /v1/dmarc/sources?window=30d&domain=00000001-0000-7000-8000-0000000000d0&limit=100",
  );
  await api.getDmarcSeries({ window: "30d", domain: "00000001-0000-7000-8000-0000000000d0" });
  expect(last()).toBe(
    "GET /v1/dmarc/series?window=30d&domain=00000001-0000-7000-8000-0000000000d0",
  );
  await api.listDmarcReports({ window: "7d", limit: 100 });
  expect(last()).toBe("GET /v1/dmarc/reports?window=7d&limit=100");
  await api.listTlsReports({ window: "30d", limit: 100 });
  expect(last()).toBe("GET /v1/tlsrpt/reports?window=30d&limit=100");
  await api.getReportCatalog();
  expect(last()).toBe("GET /v1/reports/catalog");
  await api.queryReport({ dataset: "deliveries", metrics: ["sent"] });
  expect(last()).toBe("POST /v1/reports/query");
  await api.listReports();
  expect(last()).toBe("GET /v1/reports");
  await api.getReport("00000000-0000-7000-8000-000000000004");
  expect(last()).toBe("GET /v1/reports/00000000-0000-7000-8000-000000000004");
  await api.updateReport("00000001-0000-7000-b000-000000000001", { name: "Week" });
  expect(last()).toBe("PATCH /v1/reports/00000001-0000-7000-b000-000000000001");
  await api.listMessages({
    window: "24h",
    q: "lena",
    status: ["deferred", "returned"],
    source: ["00000001-0000-7000-8000-0000000000a1"],
    limit: 25,
    cursor: "o25",
  });
  expect(last()).toBe(
    "GET /v1/messages?window=24h&q=lena&status=deferred&status=returned&source=00000001-0000-7000-8000-0000000000a1&limit=25&cursor=o25",
  );
});

test("turns a problem answer into an ApiError with its detail", async () => {
  stubFetch(
    () =>
      new Response(
        JSON.stringify({
          type: "about:blank",
          title: "Not Implemented",
          status: 501,
          detail: "not yet",
        }),
        { status: 501, headers: { "Content-Type": "application/problem+json" } },
      ),
  );
  const error = await createHttpApi("http://instance.example")
    .listFindings()
    .catch((e) => e);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 501, message: "not yet" });
});

test("carries the problem type and the Retry-After seconds of a 429", async () => {
  stubFetch(
    () =>
      new Response(
        JSON.stringify({
          type: "about:blank",
          title: "Too Many Requests",
          status: 429,
        }),
        {
          status: 429,
          headers: { "Content-Type": "application/problem+json", "Retry-After": "30" },
        },
      ),
  );
  const error = await createHttpApi("http://instance.example")
    .listFindings()
    .catch((e) => e);
  expect(error).toMatchObject({
    status: 429,
    message: "Too Many Requests",
    type: "about:blank",
    retryAfter: 30,
  });
});

test("keeps the status when the error answer has no problem body", async () => {
  stubFetch(() => new Response("<html>bad gateway</html>", { status: 502 }));
  const error = await createHttpApi("http://instance.example")
    .getInstance()
    .catch((e) => e);
  expect(error).toMatchObject({ status: 502, type: undefined, retryAfter: undefined });
});

test("calls the provider operations at their paths", async () => {
  const last = stubFetch(() => Response.json({}));
  const api = createHttpApi("http://instance.example");
  await api.listProviderConnections({ limit: 25, cursor: "o25" });
  expect(last()).toBe("GET /v1/providers?limit=25&cursor=o25");
  await api.verifyProviderAccess("00000002-0000-7000-8000-0000000000b1", {
    credentials: "instance",
    regions: ["us-east-1"],
  });
  expect(last()).toBe("POST /v1/providers/00000002-0000-7000-8000-0000000000b1/verify");
  await api.putProviderEventStream("00000002-0000-7000-8000-0000000000b1", {
    route: "sns",
    queue_url: "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events",
    configuration_sets: ["prod-transactional"],
  });
  expect(last()).toBe("PUT /v1/providers/00000002-0000-7000-8000-0000000000b1/event-stream");
  await api.updateMtaStsSettings("enforce");
  expect(last()).toBe("PUT /v1/settings/mta-sts");
  await api.disconnectProviderConnection("00000001-0000-7000-8000-0000000000b1", {
    account_id: "123456789012",
  });
  expect(last()).toBe("POST /v1/providers/00000001-0000-7000-8000-0000000000b1/disconnect");
});
