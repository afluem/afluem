import { RouterProvider } from "@tanstack/react-router";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import {
  logOut,
  MOCK_CODE,
  resetAuth,
  setProviders,
  updateSignUpSettings,
} from "../api/mock/auth.ts";
import { router } from "../router.tsx";
import { fixClock, providers, wrap } from "../testing.tsx";
import { AuthPage } from "./auth-page.tsx";

fixClock(resetAuth);

const continueWithEmail = (email: string) => {
  fireEvent.change(screen.getByRole("textbox", { name: "Email" }), { target: { value: email } });
  fireEvent.click(screen.getByRole("button", { name: "Continue with Email" }));
};

test("Log in asks for the email, then the password, and says when they are wrong", async () => {
  const onSignedIn = vi.fn();
  wrap(<AuthPage mode="login" onSignedIn={onSignedIn} onNavigate={vi.fn()} />);
  expect(screen.getByRole("heading", { name: "Log in" })).toBeTruthy();
  expect(screen.queryByLabelText("Password")).toBeNull();
  continueWithEmail("ana@example.com");
  const password = await screen.findByLabelText("Password");
  expect(password.getAttribute("type")).toBe("password");
  expect(password.getAttribute("autocomplete")).toBe("current-password");

  fireEvent.change(password, { target: { value: "wrong password 1" } });
  fireEvent.click(screen.getByRole("button", { name: "Log in" }));
  expect(await screen.findByText("the email or the password is wrong")).toBeTruthy();
  expect(onSignedIn).not.toHaveBeenCalled();

  fireEvent.change(password, { target: { value: "correct horse battery" } });
  fireEvent.click(screen.getByRole("button", { name: "Log in" }));
  await waitFor(() =>
    expect(onSignedIn).toHaveBeenCalledWith(expect.objectContaining({ email: "ana@example.com" })),
  );
});

test("Use another email goes back to the email step", async () => {
  wrap(<AuthPage mode="login" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  continueWithEmail("ana@example.com");
  await screen.findByLabelText("Password");
  fireEvent.click(screen.getByRole("button", { name: "Use another email" }));
  expect(screen.queryByLabelText("Password")).toBeNull();
  expect(screen.getByRole("button", { name: "Continue with Email" })).toBeTruthy();
});

test("Sign up past the first admin emails a code and creates the account with it", async () => {
  const onSignedIn = vi.fn();
  wrap(<AuthPage mode="signup" onSignedIn={onSignedIn} onNavigate={vi.fn()} />);
  expect(await screen.findByText("Create your account with your work email")).toBeTruthy();
  continueWithEmail("bia@example.com");
  fireEvent.change(await screen.findByLabelText(/Password/), {
    target: { value: "correct horse battery" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  expect(await screen.findByRole("heading", { name: "Check your email" })).toBeTruthy();
  expect(screen.getByText(/We sent a 6-digit code to bia@example.com/)).toBeTruthy();
  const code = screen.getByLabelText("Code");
  expect(code.getAttribute("autocomplete")).toBe("one-time-code");

  fireEvent.change(code, { target: { value: "000000" } });
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  expect(
    await screen.findByText("the code is wrong or has expired; ask for a new one"),
  ).toBeTruthy();
  expect(onSignedIn).not.toHaveBeenCalled();

  fireEvent.change(code, { target: { value: `${MOCK_CODE.slice(0, 3)}-${MOCK_CODE.slice(3)}` } });
  expect((code as HTMLInputElement).value).toBe(MOCK_CODE);
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  await waitFor(() =>
    expect(onSignedIn).toHaveBeenCalledWith(
      expect.objectContaining({ email: "bia@example.com", role: "member" }),
    ),
  );
});

test("Sign up says when the domain is not allowed", async () => {
  wrap(<AuthPage mode="signup" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  continueWithEmail("eve@other.org");
  fireEvent.change(await screen.findByLabelText(/Password/), {
    target: { value: "correct horse battery" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  expect(await screen.findByText(/sign up is closed to other.org/)).toBeTruthy();
  expect(screen.queryByLabelText("Code")).toBeNull();
});

test("Sign up is closed while no domain is allowed, and Log in offers it once one is", async () => {
  updateSignUpSettings({ allowed_domains: [], sender: "accounts@example.com" });
  wrap(<AuthPage mode="signup" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  expect(await screen.findByText("Sign up is closed.")).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "Email" })).toBeNull();
  cleanup();
  updateSignUpSettings({ allowed_domains: ["example.com"], sender: "accounts@example.com" });
  const onNavigate = vi.fn();
  wrap(<AuthPage mode="login" onSignedIn={vi.fn()} onNavigate={onNavigate} />);
  fireEvent.click(await screen.findByRole("link", { name: "Sign up" }));
  expect(onNavigate).toHaveBeenCalledWith("/signup");
});

test("Sign up points to Log in once the instance has its admin, and asks for 12 characters", async () => {
  const onNavigate = vi.fn();
  wrap(<AuthPage mode="signup" onSignedIn={vi.fn()} onNavigate={onNavigate} />);
  fireEvent.click(await screen.findByRole("link", { name: "Log in" }));
  expect(onNavigate).toHaveBeenCalledWith("/login");
  continueWithEmail("ana@example.com");
  const password = await screen.findByLabelText(/Password/);
  expect(password.getAttribute("minlength")).toBe("12");
  expect(password.getAttribute("autocomplete")).toBe("new-password");
  expect(screen.getByText("At least 12 characters")).toBeTruthy();
});

test("without a session the console opens Log in", async () => {
  logOut();
  window.history.replaceState(null, "", "/infrastructure/overview");
  await router.navigate({ to: "/infrastructure/overview", search: { window: "24h" } });
  render(providers(<RouterProvider router={router} />));
  expect(await screen.findByRole("heading", { name: "Log in" })).toBeTruthy();
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
});

test("Log in offers the configured providers, each a link to its start", async () => {
  setProviders(["github", "google"]);
  wrap(<AuthPage mode="login" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  const github = await screen.findByRole("link", { name: "Continue with GitHub" });
  expect(github.getAttribute("href")).toBe("/v1/auth/github/start");
  expect(screen.getByRole("link", { name: "Continue with Google" }).getAttribute("href")).toBe(
    "/v1/auth/google/start",
  );
});

test("without providers, Log in shows only the email form", async () => {
  wrap(<AuthPage mode="login" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  expect(await screen.findByRole("button", { name: "Continue with Email" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: /Continue with/ })).toBeNull();
});

test("Log in says why a sign-in with a provider failed", async () => {
  wrap(<AuthPage mode="login" error="signup_closed" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  expect(
    await screen.findByText(
      "Your email's domain cannot sign up on this instance. Ask its admin to allow it.",
    ),
  ).toBeTruthy();
  cleanup();
  wrap(<AuthPage mode="login" error="something_else" onSignedIn={vi.fn()} onNavigate={vi.fn()} />);
  expect(
    await screen.findByText("The sign-in with the provider did not finish. Try again."),
  ).toBeTruthy();
});

test("the error of a provider sign-in reaches Log in through the URL", async () => {
  logOut();
  render(providers(<RouterProvider router={router} />));
  await act(() => router.navigate({ to: "/login", search: { error: "no_verified_email" } }));
  expect(await screen.findByText(/has no verified email for your account/)).toBeTruthy();
});
