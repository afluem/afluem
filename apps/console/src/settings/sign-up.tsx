import { Alert, Button, EmptyState, Field, Input, PageHeader, useToast } from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect, useState } from "react";
import { api } from "../api/index.ts";
import { errorText, failure } from "../infrastructure/copy.ts";
import { meQuery, signUpSettingsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";

const splitDomains = (text: string) =>
  text
    .split(/[\s,]+/)
    .map((d) => d.trim())
    .filter(Boolean);

/** Who may sign up after the first admin, and where their codes come from. */
export function SignUpSettingsPage() {
  useTitle("Sign up");
  const settings = useQuery(signUpSettingsQuery());
  const me = useQuery(meQuery());
  const queryClient = useQueryClient();
  const toast = useToast();
  const [domains, setDomains] = useState("");
  const [sender, setSender] = useState("");
  const s = settings.data;
  useEffect(() => {
    if (!s) return;
    setDomains(s.allowed_domains.join(", "));
    setSender(s.sender ?? "");
  }, [s]);
  const admin = me.data?.role === "admin";
  const save = useMutation({
    mutationFn: () => api.updateSignUpSettings({ allowed_domains: splitDomains(domains), sender }),
    onSuccess: (next) => {
      queryClient.setQueryData(signUpSettingsQuery().queryKey, next);
      toast.add({ kind: "ok", title: "Saved who may sign up" });
      return queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });

  if (settings.isError && !s) {
    return (
      <>
        <PageHeader crumbs="Settings" title="Sign up" />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The sign-up settings did not load."
          description={failure(settings.error)}
        />
      </>
    );
  }

  return (
    <>
      <PageHeader crumbs="Settings" title="Sign up" />
      <form
        className="af-form max-w-[560px]"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        {s && !s.can_send ? (
          <Alert tone="warn" title="Sign up is closed: the instance cannot send the code.">
            {s.blocker}
          </Alert>
        ) : null}
        {s?.can_send && s.allowed_domains.length === 0 ? (
          <Alert tone="info" title="Sign up is closed: no domain is allowed.">
            Add a domain so its people can sign up.
          </Alert>
        ) : null}
        {!admin && me.data ? (
          <Alert tone="info" title="Only the admin changes who may sign up." />
        ) : null}
        {save.isError ? (
          <Alert tone="fail" title="The settings were not saved.">
            {errorText(save.error)}
          </Alert>
        ) : null}
        <Field
          label="Allowed domains"
          help="People whose email is in one of these domains, not their subdomains, may sign up. Separate them with commas."
        >
          <Input
            placeholder="example.com, acme.io"
            disabled={!admin}
            value={domains}
            onChange={(event) => setDomains(event.currentTarget.value)}
          />
        </Field>
        <Field
          label="Send codes from"
          help="Each new account confirms its email with a 6-digit code from this address. Its domain must be a sending domain."
        >
          <Input
            type="email"
            placeholder="accounts@example.com"
            disabled={!admin}
            value={sender}
            onChange={(event) => setSender(event.currentTarget.value)}
          />
        </Field>
        <div>
          <Button variant="primary" type="submit" loading={save.isPending} disabled={!admin || !s}>
            Save
          </Button>
        </div>
      </form>
    </>
  );
}
