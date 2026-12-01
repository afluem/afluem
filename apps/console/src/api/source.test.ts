import { expect, test, vi } from "vitest";
import contract from "../../../../api/openapi.yaml?raw";
import { apiSource, createApi, SERVED } from "./index.ts";
import { mockApi } from "./mock/index.ts";
import type { Api } from "./types.ts";

function operations(yaml: string) {
  const found: { id: string; alpha: boolean }[] = [];
  for (const line of yaml.split("\n")) {
    if (/^ {4}(get|post|put|patch|delete):/.test(line)) found.push({ id: "", alpha: false });
    const current = found.at(-1);
    if (!current) continue;
    const id = line.match(/^ {6}operationId: (\w+)/)?.[1];
    if (id) current.id = id;
    if (/^ {6}x-stability-level: alpha/.test(line)) current.alpha = true;
  }
  return found;
}

test("the console reads from the server exactly the operations the contract marks stable", () => {
  const ops = operations(contract);
  const consoleOps = new Set(Object.keys(mockApi));
  const stable = ops.filter((op) => !op.alpha && consoleOps.has(op.id)).map((op) => op.id);
  expect(ops.filter((op) => op.alpha).length).toBeGreaterThan(0);
  expect([...SERVED].sort()).toEqual(stable.sort());
});

test("a scenario and the dev server keep the mock unless the URL asks for the server", () => {
  expect(apiSource("", "server", false)).toBe("server");
  expect(apiSource("", undefined, false)).toBe("mock");
  expect(apiSource("", "mock", false)).toBe("mock");
  expect(apiSource("", "server", true)).toBe("mock");
  expect(apiSource("?api=server", undefined, true)).toBe("server");
  expect(apiSource("?api=mock", "server", false)).toBe("mock");
  expect(apiSource("?scenario=empty&api=server", "server", false)).toBe("mock");
});

test("the server answers the served operations and the mock the rest", async () => {
  const listProviderConnections = vi.fn(async () => ({ data: [], next_cursor: null }));
  const server = { ...mockApi, listProviderConnections } as unknown as Api;
  expect(createApi("mock", server)).toBe(mockApi);
  const api = createApi("server", server);
  await api.listProviderConnections({});
  expect(listProviderConnections).toHaveBeenCalledOnce();
  expect(api.listDomains).toBe(mockApi.listDomains);
});
