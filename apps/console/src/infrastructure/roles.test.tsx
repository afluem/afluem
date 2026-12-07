import { screen, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";
import { logOut, MOCK_CODE, resetAuth, signUp, verifySignUp } from "../api/mock/auth.ts";
import { fixClock, wrap } from "../testing.tsx";
import { Domains } from "./domains.tsx";
import { Ips } from "./ips.tsx";
import { Webhooks } from "./webhooks.tsx";

fixClock(resetAuth);

const asMember = () => {
  logOut();
  signUp({ email: "bia@example.com", password: "correct horse battery" });
  verifySignUp({ email: "bia@example.com", code: MOCK_CODE });
};

test("an admin sees the actions that change the instance", async () => {
  wrap(<Ips />);
  expect(await screen.findByRole("button", { name: "New pool" })).toBeTruthy();
});

test("a member reads IPs, domains and webhooks without the actions only an admin may take", async () => {
  asMember();
  const { unmount } = wrap(<Ips />);
  await screen.findByRole("list", { name: "IPs in transactional" });
  await waitFor(() => expect(screen.queryByRole("button", { name: "New pool" })).toBeNull());
  expect(screen.queryByRole("button", { name: "Add IP" })).toBeNull();
  unmount();
  const domains = wrap(<Domains />);
  await screen.findByRole("heading", { level: 1, name: "Domains" });
  await waitFor(() => expect(screen.queryByRole("button", { name: "Add domain" })).toBeNull());
  domains.unmount();
  wrap(<Webhooks />);
  await screen.findByRole("list", { name: "Webhooks" });
  await waitFor(() => expect(screen.queryByRole("button", { name: "Add endpoint" })).toBeNull());
});
