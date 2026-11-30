import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { Overview } from "./overview.tsx";
import { createQueryClient } from "./queries.ts";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function renderOverview(fetch: (request: Request) => Promise<Response>) {
  const spy = vi.fn(fetch);
  vi.stubGlobal("fetch", spy);
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Overview />
    </QueryClientProvider>,
  );
  return spy;
}

test("shows the version the API reports", async () => {
  const fetch = renderOverview(async () => Response.json({ status: "ok", version: "v0.1.0" }));
  expect(screen.getByText("Checking")).toBeTruthy();
  expect(await screen.findByText("v0.1.0")).toBeTruthy();
  expect(screen.getByRole("status").textContent).toBe("Serving");
  const request = fetch.mock.calls[0]?.[0];
  expect(request?.method).toBe("GET");
  expect(new URL(request?.url ?? "").pathname).toBe("/v1/health");
});

test("reports the status code when the API answers with an error", async () => {
  renderOverview(
    async () =>
      new Response(JSON.stringify({ type: "about:blank", title: "Bad Gateway", status: 502 }), {
        status: 502,
        headers: { "Content-Type": "application/problem+json" },
      }),
  );
  expect(await screen.findByText("Error 502")).toBeTruthy();
});

test("handles an error answer without a problem body", async () => {
  renderOverview(async () => new Response("<html>bad gateway</html>", { status: 502 }));
  expect(await screen.findByText("Error 502")).toBeTruthy();
});

test("says the API is unreachable when the request fails", async () => {
  renderOverview(async () => {
    throw new TypeError("Failed to fetch");
  });
  expect(await screen.findByText("Unreachable", {}, { timeout: 3000 })).toBeTruthy();
});
