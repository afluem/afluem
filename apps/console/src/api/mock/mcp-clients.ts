import { ApiError } from "../errors.ts";
import type { ListMcpClientsQuery, McpClient, McpClientList } from "../types.ts";
import { checkLimit, pageOf } from "./wire.ts";

const INITIAL: McpClient[] = [
  {
    id: "00000003-0000-7000-8000-0000000000c1",
    name: "Claude Code",
    authorized_by: "ana@example.com",
    created_at: "2026-12-04T16:20:00Z",
    last_used_at: "2026-12-05T14:52:00Z",
  },
  {
    id: "00000002-0000-7000-8000-0000000000c1",
    name: "Cursor",
    authorized_by: "tiago.ferraz@example.com",
    created_at: "2026-12-02T10:05:00Z",
    last_used_at: "2026-12-04T19:31:00Z",
  },
  {
    id: "00000001-0000-7000-8000-0000000000c1",
    name: "Claude",
    authorized_by: "ana@example.com",
    created_at: "2026-11-28T09:12:00Z",
  },
];

let clients = INITIAL.map((c) => ({ ...c }));

export function listMcpClients(query: ListMcpClientsQuery, seeded = true): McpClientList {
  checkLimit(query.limit);
  return pageOf(seeded ? clients : [], query, (c) => ({ ...c }));
}

export function disconnectMcpClient(id: string): void {
  if (!clients.some((c) => c.id === id)) throw new ApiError(404, `no MCP client ${id}`);
  clients = clients.filter((c) => c.id !== id);
}

export function resetMcpClients() {
  clients = INITIAL.map((c) => ({ ...c }));
}
