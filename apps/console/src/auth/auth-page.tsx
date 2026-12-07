import { Alert, Button, Field, Input } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useRef, useState } from "react";
import { api, type SignUpPending, type User } from "../api/index.ts";
import { errorText } from "../infrastructure/copy.ts";
import { authStateQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { LOGIN_PATH, OAUTH_ERROR, PROVIDER_LABEL, SIGNUP_PATH } from "./auth-model.ts";

type Mode = "login" | "signup";

type Step = "email" | "password" | "code";

export function Frame({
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

function Switch({
  question,
  label,
  href,
  onNavigate,
}: {
  question: string;
  label: string;
  href: string;
  onNavigate: (href: string) => void;
}) {
  return (
    <p className="text-center text-body text-ink-muted">
      {`${question} `}
      <a
        className="af-link"
        href={href}
        onClick={(event) => {
          event.preventDefault();
          onNavigate(href);
        }}
      >
        {label}
      </a>
    </p>
  );
}

const isUser = (result: User | SignUpPending): result is User => "id" in result;

/**
 * Sign up or log in: email first, then the password. Past the first admin,
 * sign up asks for the 6-digit code the instance emailed.
 */
export function AuthPage({
  mode,
  error,
  onSignedIn,
  onNavigate,
}: {
  mode: Mode;
  /** The error code a sign-in with a provider came back with. */
  error?: string;
  onSignedIn: (user: User) => void;
  onNavigate: (href: string) => void;
}) {
  const state = useQuery(authStateQuery());
  const queryClient = useQueryClient();
  const [step, setStep] = useState<Step>("email");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [sentTo, setSentTo] = useState("");
  const passwordRef = useRef<HTMLInputElement>(null);
  const codeRef = useRef<HTMLInputElement>(null);
  const setup = state.data?.setup_required === true;
  const open = state.data?.signup_open === true;
  const title = mode === "login" ? "Log in" : step === "code" ? "Check your email" : "Sign up";
  useTitle(title);
  const signedIn = (user: User) => {
    queryClient.clear();
    onSignedIn(user);
  };
  const submit = useMutation({
    mutationFn: () =>
      mode === "signup" ? api.signUp({ email, password }) : api.logIn({ email, password }),
    onSuccess: (result) => {
      if (isUser(result)) return signedIn(result);
      setSentTo(result.email);
      setStep("code");
      requestAnimationFrame(() => codeRef.current?.focus());
    },
  });
  const verify = useMutation({
    mutationFn: () => api.verifySignUp({ email: sentTo, code }),
    onSuccess: signedIn,
  });
  const providers = state.data?.providers ?? [];

  const subtitle =
    mode === "login"
      ? "Log in to your afluem instance"
      : step === "code"
        ? `We sent a 6-digit code to ${sentTo}. It expires in 15 minutes.`
        : setup
          ? "Create the admin account of this instance"
          : "Create your account with your work email";

  if (mode === "signup" && state.data && !setup && !open) {
    return (
      <Frame title="Sign up" subtitle="Create your account with your work email">
        <Alert tone="info" title="Sign up is closed.">
          Ask the admin of this instance to allow your email's domain under Settings, Sign up.
        </Alert>
        <Switch
          question="Already have an account?"
          label="Log in"
          href={LOGIN_PATH}
          onNavigate={onNavigate}
        />
      </Frame>
    );
  }

  if (step === "code") {
    return (
      <Frame title={title} subtitle={subtitle}>
        <form
          className="af-form"
          onSubmit={(event) => {
            event.preventDefault();
            verify.mutate();
          }}
        >
          {verify.isError ? (
            <Alert tone="fail" title="The account was not created.">
              {errorText(verify.error)}
            </Alert>
          ) : null}
          {submit.isError ? (
            <Alert tone="fail" title="No new code was sent.">
              {errorText(submit.error)}
            </Alert>
          ) : null}
          <Field label="Code">
            <Input
              ref={codeRef}
              required
              inputMode="numeric"
              autoComplete="one-time-code"
              pattern="[0-9]{6}"
              maxLength={6}
              value={code}
              onChange={(event) => setCode(event.currentTarget.value.replace(/\D/g, ""))}
            />
          </Field>
          <Button variant="primary" type="submit" loading={verify.isPending}>
            Create account
          </Button>
          <Button variant="ghost" loading={submit.isPending} onClick={() => submit.mutate()}>
            Send a new code
          </Button>
        </form>
      </Frame>
    );
  }

  return (
    <Frame title={title} subtitle={subtitle}>
      {error && !submit.isError ? (
        <Alert tone="fail" title="You were not signed in.">
          {OAUTH_ERROR[error] ?? OAUTH_ERROR.oauth_failed}
        </Alert>
      ) : null}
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
            {errorText(submit.error)}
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
          {step === "email"
            ? "Continue with Email"
            : mode === "signup"
              ? "Create account"
              : "Log in"}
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
      {mode === "signup" && state.data && !setup ? (
        <Switch
          question="Already have an account?"
          label="Log in"
          href={LOGIN_PATH}
          onNavigate={onNavigate}
        />
      ) : null}
      {mode === "login" && (setup || open) ? (
        <Switch
          question={setup ? "No admin yet?" : "Don't have an account?"}
          label="Sign up"
          href={SIGNUP_PATH}
          onNavigate={onNavigate}
        />
      ) : null}
    </Frame>
  );
}
