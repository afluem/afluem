import { expect, test } from "vitest";
import type { Domain } from "../api/index.ts";
import { fromAddress, keySnippets } from "./key-snippets.ts";

const domain = (name: string, status: Domain["status"]): Domain => ({
  id: name,
  name,
  status,
  records: [],
  created_at: "2026-12-01T00:00:00Z",
});

test("the From is on a sending domain first, then any domain, then example.com", () => {
  expect(
    fromAddress([
      domain("a.example", "pending"),
      domain("b.example", "attention"),
      domain("c.example", "verified"),
    ]),
  ).toBe("hello@c.example");
  expect(fromAddress([domain("a.example", "pending"), domain("b.example", "attention")])).toBe(
    "hello@b.example",
  );
  expect(fromAddress([domain("a.example", "failing")])).toBe("hello@a.example");
  expect(fromAddress([])).toBe("hello@example.com");
});

test("a sending key gets the API and SMTP, the key only as $AFLUEM_API_KEY", () => {
  const snippets = keySnippets({
    origin: "https://mail.example.com",
    hostname: "mail.example.com",
    domains: [domain("example.net", "verified")],
    to: "ana@example.org",
    permission: "sending_access",
  });
  expect(snippets.map((s) => s.id)).toEqual(["api", "smtp"]);
  const [send, smtp] = snippets;
  expect(send?.code).toContain("curl https://mail.example.com/v1/emails");
  expect(send?.code).toContain('"from": "hello@example.net"');
  expect(send?.code).toContain('"to": ["ana@example.org"],');
  expect(smtp?.code).toContain("Host      mail.example.com");
  expect(smtp?.code).toContain("Password  $AFLUEM_API_KEY");
});

test("a full access key also gets MCP at the console's origin", () => {
  const snippets = keySnippets({
    origin: "http://localhost:8080",
    domains: [],
    permission: "full_access",
  });
  expect(snippets.at(-1)?.code).toBe(
    'claude mcp add --transport http afluem \\\n  http://localhost:8080/mcp \\\n  --header "Authorization: Bearer $AFLUEM_API_KEY"',
  );
  expect(snippets[1]?.code).toContain("Host      localhost");
});
