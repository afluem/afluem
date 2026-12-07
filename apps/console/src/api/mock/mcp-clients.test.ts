import { expect, test } from "vitest";
import { disconnectMcpClient, listMcpClients, resetMcpClients } from "./mcp-clients.ts";

test("lists the connected clients newest first, one page at a time", () => {
  resetMcpClients();
  expect(listMcpClients({}).data.map((c) => c.name)).toEqual(["Claude Code", "Cursor", "Claude"]);
  expect(listMcpClients({ limit: 2 })).toMatchObject({
    total: 3,
    has_more: true,
    next_cursor: "o2",
  });
  expect(listMcpClients({}, false)).toMatchObject({ data: [], total: 0 });
  expect(() => listMcpClients({ limit: 0 })).toThrow();
});

test("disconnect removes the client, and an unknown one is 404", () => {
  resetMcpClients();
  disconnectMcpClient("00000002-0000-7000-8000-0000000000c1");
  expect(listMcpClients({}).data.map((c) => c.id)).toEqual([
    "00000003-0000-7000-8000-0000000000c1",
    "00000001-0000-7000-8000-0000000000c1",
  ]);
  expect(() => disconnectMcpClient("00000002-0000-7000-8000-0000000000c1")).toThrow(
    "no MCP client 00000002-0000-7000-8000-0000000000c1",
  );
});
