import { Alert, Button, Field, Input } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useRef, useState } from "react";
import { api, type User } from "../api/index.ts";
import { authStateQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { LOGIN_PATH, PROVIDER_LABEL, SIGNUP_PATH } from "./auth-model.ts";

type Mode = "login" | "signup";

const COPY: Record<Mode, { title: string; subtitle: string; submit: string }> = {
  login: { title: "Log in", subtitle: "Log in to your afluem instance", submit: "Log in" },
  signup: {
    title: "Sign up",
    subtitle: "Create the admin account of this instance",
    submit: "Create account",
  },
};

function Frame({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle: string;
  children: ReactNode;
}) {
  return (
    <main className="grid min-h-dvh place-items-center bg-surface px-4 py-12">
      <div className="flex w-full max-w-[400px] flex-col gap-6">
        <div className="flex flex-col gap-1">
          <span className="mb-4 text-title font-extrabold text-ink">afluem</span>
          <h1 className="text-page-title text-ink">{title}</h1>
          <p className="text-body text-ink-muted">{subtitle}</p>
        </div>
        {children}
      </div>
    </main>
  );
}

/** Sign up for the first admin, or log in; email first, then the password. */
export function AuthPage({
  mode,
  onSignedIn,
  onNavigate,
}: {
  mode: Mode;
  onSignedIn: (user: User) => void;
  onNavigate: (href: string) => void;
}) {
  const copy = COPY[mode];
  useTitle(copy.title);
  const state = useQuery(authStateQuery());
  const queryClient = useQueryClient();
  const [step, setStep] = useState<"email" | "password">("email");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const passwordRef = useRef<HTMLInputElement>(null);
  const submit = useMutation({
    mutationFn: () =>
      mode === "signup" ? api.signUp({ email, password }) : api.logIn({ email, password }),
    onSuccess: async (user) => {
      queryClient.clear();
      onSignedIn(user);
    },
  });
  const providers = state.data?.providers ?? [];
  const signupOpen = state.data?.setup_required === true;

  return (
    <Frame title={copy.title} subtitle={copy.subtitle}>
      {providers.length > 0 ? (
        <div className="flex flex-col gap-3">
          {providers.map((p) => (
            <Button key={p} render={<a href={`/v1/auth/${p}/start`} />}>
              {`Continue with ${PROVIDER_LABEL[p]}`}
            </Button>
          ))}
          <div className="flex items-center gap-3 text-caption text-ink-muted" aria-hidden>
            <span className="h-px flex-1 bg-line" />
            or
            <span className="h-px flex-1 bg-line" />
          </div>
        </div>
      ) : null}
      <form
        className="af-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (step === "email") {
            setStep("password");
            requestAnimationFrame(() => passwordRef.current?.focus());
          } else submit.mutate();
        }}
      >
        {submit.isError ? (
          <Alert
            tone="fail"
            title={mode === "signup" ? "The account was not created." : "You were not logged in."}
          >
            {submit.error.message}
          </Alert>
        ) : null}
        <Field label="Email">
          <Input
            type="email"
            autoComplete="email"
            required
            placeholder="you@company.com"
            readOnly={step === "password"}
            value={email}
            onChange={(event) => setEmail(event.currentTarget.value)}
          />
        </Field>
        {step === "password" ? (
          <Field label="Password" help={mode === "signup" ? "At least 12 characters" : undefined}>
            <Input
              ref={passwordRef}
              type="password"
              required
              minLength={mode === "signup" ? 12 : undefined}
              autoComplete={mode === "signup" ? "new-password" : "current-password"}
              value={password}
              onChange={(event) => setPassword(event.currentTarget.value)}
            />
          </Field>
        ) : null}
        <Button variant="primary" type="submit" loading={submit.isPending}>
          {step === "email" ? "Continue with Email" : copy.submit}
        </Button>
        {step === "password" ? (
          <Button
            variant="ghost"
            onClick={() => {
              setStep("email");
              setPassword("");
              submit.reset();
            }}
          >
            Use another email
          </Button>
        ) : null}
      </form>
      {mode === "signup" && !signupOpen && state.data ? (
        <p className="text-center text-body text-ink-muted">
          Already have an account?{" "}
          <a
            className="af-link"
            href={LOGIN_PATH}
            onClick={(event) => {
              event.preventDefault();
              onNavigate(LOGIN_PATH);
            }}
          >
            Log in
          </a>
        </p>
      ) : null}
      {mode === "login" && signupOpen ? (
        <p className="text-center text-body text-ink-muted">
          No admin yet?{" "}
          <a
            className="af-link"
            href={SIGNUP_PATH}
            onClick={(event) => {
              event.preventDefault();
              onNavigate(SIGNUP_PATH);
            }}
          >
            Sign up
          </a>
        </p>
      ) : null}
    </Frame>
  );
}
