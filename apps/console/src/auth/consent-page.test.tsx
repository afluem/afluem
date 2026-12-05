import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { logOut, resetAuth } from "../api/mock/auth.ts";
import { fixClock, wrap } from "../testing.tsx";
import { ConsentPage } from "./consent-page.tsx";

fixClock(() => {
  resetAuth();
  sessionStorage.clear();
});

const request = {
  client_id: "cli_claude_code",
  redirect_uri: "http://127.0.0.1:53682/callback",
  code_challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
  code_challenge_method: "S256" as const,
  state: "st-1",
};
const href = "/authorize?client_id=cli_claude_code";

test("Allow names the client, the person and where it returns, then sends the browser back with a code", async () => {
  const onLeave = vi.fn();
  wrap(<ConsentPage search={{ request }} href={href} onNavigate={vi.fn()} onLeave={onLeave} />);
  expect(await screen.findByRole("heading", { name: "Allow Claude Code?" })).toBeTruthy();
  expect(screen.getByText("ana@example.com")).toBeTruthy();
  expect(screen.getByText("127.0.0.1:53682")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Allow" }));
  await waitFor(() => expect(onLeave).toHaveBeenCalledOnce());
  const back = new URL(onLeave.mock.calls[0]?.[0]);
  expect(back.origin + back.pathname).toBe("http://127.0.0.1:53682/callback");
  expect(back.searchParams.get("code")).toBeTruthy();
  expect(back.searchParams.get("state")).toBe("st-1");
});

test("Deny sends the browser back with access_denied", async () => {
  const onLeave = vi.fn();
  wrap(<ConsentPage search={{ request }} href={href} onNavigate={vi.fn()} onLeave={onLeave} />);
  await screen.findByRole("heading", { name: "Allow Claude Code?" });
  fireEvent.click(screen.getByRole("button", { name: "Deny" }));
  await waitFor(() => expect(onLeave).toHaveBeenCalledOnce());
  const back = new URL(onLeave.mock.calls[0]?.[0]);
  expect(back.searchParams.get("error")).toBe("access_denied");
  expect(back.searchParams.has("code")).toBe(false);
});

test("an unknown client or return address is refused and never redirected to", async () => {
  const onLeave = vi.fn();
  wrap(
    <ConsentPage
      search={{ request: { ...request, redirect_uri: "https://evil.example/cb" } }}
      href={href}
      onNavigate={vi.fn()}
      onLeave={onLeave}
    />,
  );
  expect(
    await screen.findByText("this redirect URI is not registered for the client"),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Allow" })).toBeNull();
  cleanup();
  wrap(
    <ConsentPage
      search={{ error: "invalid_client" }}
      href={href}
      onNavigate={vi.fn()}
      onLeave={onLeave}
    />,
  );
  expect(screen.getByText(/is not registered with this instance/)).toBeTruthy();
  expect(onLeave).not.toHaveBeenCalled();
});

test("signed out, it keeps the request and sends the person to Log in", async () => {
  logOut();
  const onNavigate = vi.fn();
  wrap(<ConsentPage search={{ request }} href={href} onNavigate={onNavigate} onLeave={vi.fn()} />);
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/login"));
  expect(sessionStorage.getItem("afluem.return")).toBe(href);
});
