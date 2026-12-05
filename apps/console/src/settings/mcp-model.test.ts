import { expect, test } from "vitest";
import { mcpClientHref, mcpGuides, mcpUrl, parseMcpSearch } from "./mcp-model.ts";

const url = mcpUrl("https://mail.example.com/");

test("every client connects with the URL alone, never a key or token", () => {
  expect(url).toBe("https://mail.example.com/mcp");
  const guides = mcpGuides(url);
  expect(guides.map((g) => g.id)).toEqual(["claude-code", "claude", "cursor", "vscode", "other"]);
  for (const g of guides) {
    const text = JSON.stringify(g);
    expect(text).toContain(url);
    expect(text).not.toMatch(/afl_|Bearer|Authorization|token/i);
    expect(g.steps.at(-1)?.detail).toContain("allow access");
  }
  expect(guides[0]?.steps[0]?.code?.code).toBe(
    "claude mcp add --transport http afluem https://mail.example.com/mcp",
  );
  expect(JSON.parse(guides[3]?.steps[0]?.code?.code ?? "")).toEqual({
    servers: { afluem: { type: "http", url } },
  });
});

test("the client tab and page live in the URL, the default left out", () => {
  expect(parseMcpSearch({ client: "cursor", page: "2" })).toEqual({ client: "cursor", page: 2 });
  expect(parseMcpSearch({ client: "claude-code", page: "1" })).toEqual({});
  expect(parseMcpSearch({ client: "nope" })).toEqual({});
  expect(mcpClientHref("claude-code")).toBe("/settings/mcp");
  expect(mcpClientHref("vscode", "empty")).toBe("/settings/mcp?client=vscode&scenario=empty");
});
