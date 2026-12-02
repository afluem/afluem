import { RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { logOut, resetAuth } from "../api/mock/auth.ts";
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
