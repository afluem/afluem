import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";
import {
  authState,
  logIn,
  logOut,
  MOCK_CODE,
  resetAuth,
  signUp,
  verifySignUp,
} from "../api/mock/auth.ts";
import { fixClock, wrap } from "../testing.tsx";
import { SignUpSettingsPage } from "./sign-up.tsx";

fixClock(resetAuth);

test("the admin sets the allowed domains and the sender", async () => {
  wrap(<SignUpSettingsPage />);
  const domains = await screen.findByRole("textbox", { name: "Allowed domains" });
  await waitFor(() => expect((domains as HTMLInputElement).value).toBe("example.com"));
  const sender = screen.getByRole("textbox", { name: "Send codes from" });
  expect((sender as HTMLInputElement).value).toBe("accounts@example.com");

  fireEvent.change(sender, { target: { value: "accounts@other.org" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText(/other.org is not a sending domain/)).toBeTruthy();

  fireEvent.change(sender, { target: { value: "" } });
  fireEvent.change(domains, { target: { value: "acme.io, Example.com" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(
    await screen.findByText("Sign up is closed: the instance cannot send the code."),
  ).toBeTruthy();
  expect(screen.getByText("choose the address the codes come from")).toBeTruthy();
  expect(authState().signup_open).toBe(false);
  await waitFor(() => expect((domains as HTMLInputElement).value).toBe("acme.io, example.com"));
});

test("a member sees the settings but cannot change them", async () => {
  logOut();
  signUp({ email: "bia@example.com", password: "correct horse battery" });
  verifySignUp({ email: "bia@example.com", code: MOCK_CODE });
  wrap(<SignUpSettingsPage />);
  expect(await screen.findByText("Only the admin changes who may sign up.")).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "Allowed domains" }).hasAttribute("disabled")).toBe(
    true,
  );
  expect(screen.getByRole("button", { name: "Save" }).hasAttribute("disabled")).toBe(true);
  logIn({ email: "ana@example.com", password: "correct horse battery" });
});
