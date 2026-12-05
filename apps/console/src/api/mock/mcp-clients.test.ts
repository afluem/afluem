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
  disconnectMcpClient("mcp_02");
  expect(listMcpClients({}).data.map((c) => c.id)).toEqual(["mcp_03", "mcp_01"]);
  expect(() => disconnectMcpClient("mcp_02")).toThrow("no MCP client mcp_02");
});
