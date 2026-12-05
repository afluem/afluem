import { expect, test } from "vitest";
import { parseConsentSearch, rememberReturn, returnsTo, takeReturn } from "./consent-model.ts";

const request = {
  client_id: "cli_claude_code",
  redirect_uri: "http://127.0.0.1:53682/callback",
  code_challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
  code_challenge_method: "S256",
};

test("a consent request needs its client, return address and S256 challenge", () => {
  expect(parseConsentSearch({ ...request, state: "st-1", scope: "", page: 2 })).toEqual({
    request: { ...request, state: "st-1" },
  });
  expect(parseConsentSearch({ ...request, code_challenge_method: "plain" })).toEqual({
    missing: true,
  });
  expect(parseConsentSearch({ client_id: "cli_claude_code" })).toEqual({ missing: true });
  expect(parseConsentSearch({ error: "invalid_client" })).toEqual({ error: "invalid_client" });
});

test("the return address shows its host, or the scheme of an app", () => {
  expect(returnsTo("http://127.0.0.1:53682/callback")).toBe("127.0.0.1:53682");
  expect(returnsTo("cursor://anysphere.cursor-mcp/oauth/callback")).toBe("anysphere.cursor-mcp");
  expect(returnsTo("myapp:/callback")).toBe("myapp://");
});

test("only the consent page is kept to return to after Log in, and only once", () => {
  rememberReturn("/settings/mcp");
  expect(takeReturn()).toBeUndefined();
  rememberReturn("/authorize?client_id=cli_claude_code");
  expect(takeReturn()).toBe("/authorize?client_id=cli_claude_code");
  expect(takeReturn()).toBeUndefined();
  sessionStorage.setItem("afluem.return", "https://evil.example/");
  expect(takeReturn()).toBeUndefined();
});
