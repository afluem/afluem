import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { listMcpClients, resetMcpClients } from "../api/mock/mcp-clients.ts";
import { fixClock, wrap } from "../testing.tsx";
import { McpSettingsPage } from "./mcp.tsx";

fixClock(resetMcpClients);

test("MCP shows the server URL and the steps of the chosen client", async () => {
  wrap(<McpSettingsPage search={{ client: "cursor" }} onSearchChange={vi.fn()} />);
  const url = `${window.location.origin}/mcp`;
  expect(screen.getAllByText(url).length).toBeGreaterThan(0);
  const tabs = screen.getByRole("navigation", { name: "Client" });
  expect(within(tabs).getByRole("link", { name: "VS Code" }).getAttribute("href")).toBe(
    "/settings/mcp?client=vscode",
  );
  const steps = screen.getByRole("list", { name: "Connect Cursor" });
  expect(steps.textContent).toContain("~/.cursor/mcp.json");
  expect(steps.textContent).toContain("allow access");
});

test("Disconnect asks first, then removes the client", async () => {
  wrap(<McpSettingsPage search={{}} onSearchChange={vi.fn()} />);
  const table = screen.getByRole("table", { name: "Connected clients" });
  const row = (await within(table).findByText("Cursor")).closest("tr") as HTMLElement;
  expect(row.textContent).toContain("tiago.ferraz@example.com");
  fireEvent.click(within(row).getByRole("button", { name: "Disconnect" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: "Disconnect client" }));
  await waitFor(() => expect(within(table).queryByText("Cursor")).toBeNull());
  expect(listMcpClients({}).total).toBe(2);
});

test("with no client connected the list says so", async () => {
  wrap(<McpSettingsPage search={{}} onSearchChange={vi.fn()} />, "empty");
  expect(await screen.findByText("No client connected yet.")).toBeTruthy();
});
