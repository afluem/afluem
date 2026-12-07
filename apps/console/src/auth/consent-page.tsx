import { Alert, Button, KeyValue } from "@afluem/react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { ApiError, api } from "../api/index.ts";
import { errorText } from "../infrastructure/copy.ts";
import { meQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { LOGIN_PATH } from "./auth-model.ts";
import { Frame } from "./auth-page.tsx";
import { type ConsentSearch, rememberReturn, returnsTo } from "./consent-model.ts";

const ACCESS =
  "Reads the instance and makes reversible changes: suppressions, pauses of a provider or an address, new domains.";

/** Allow or deny an MCP client the instance's tools, as the signed-in person. */
export function ConsentPage({
  search,
  href,
  onNavigate,
  onLeave,
}: {
  search: ConsentSearch;
  /** This page's path and query, to come back to after Log in. */
  href: string;
  onNavigate: (href: string) => void;
  /** Sends the browser to the client; leaves the console. */
  onLeave: (href: string) => void;
}) {
  const request = "request" in search ? search.request : undefined;
  const me = useQuery(meQuery());
  const signedOut = me.error instanceof ApiError && me.error.status === 401;
  const consent = useQuery({
    queryKey: ["oauth", "consent", request?.client_id, request?.redirect_uri],
    queryFn: () =>
      api.getOAuthConsent({
        client_id: request?.client_id ?? "",
        redirect_uri: request?.redirect_uri ?? "",
      }),
    enabled: Boolean(request && me.data),
    retry: false,
  });
  const answer = useMutation({
    mutationFn: (allow: boolean) =>
      api.answerOAuthConsent({ ...(request as NonNullable<typeof request>), allow }),
    onSuccess: (r) => onLeave(r.redirect_to),
  });
  const name = consent.data?.client_name;
  useTitle(name ? `Allow ${name}` : "Authorize a client");

  useEffect(() => {
    if (!signedOut || !request) return;
    rememberReturn(href);
    onNavigate(LOGIN_PATH);
  }, [signedOut, request, href, onNavigate]);

  if (!request) {
    return (
      <Frame title="Authorize a client" subtitle="An MCP client asked to use this instance">
        <Alert tone="fail" title="The request cannot be answered.">
          {"error" in search && search.error === "invalid_client"
            ? "The client, or the address it returns to, is not registered with this instance. Connect again from the client."
            : "The request lacks the client, its return address or its PKCE challenge. Connect again from the client."}
        </Alert>
      </Frame>
    );
  }
  if (consent.isError) {
    return (
      <Frame title="Authorize a client" subtitle="An MCP client asked to use this instance">
        <Alert tone="fail" title="The request cannot be answered.">
          {errorText(consent.error)}
        </Alert>
      </Frame>
    );
  }
  return (
    <Frame
      title={name ? `Allow ${name}?` : "Authorize a client"}
      subtitle={
        name
          ? `${name} asks to use the MCP server of this instance.`
          : "An MCP client asked to use this instance"
      }
    >
      <KeyValue
        wide
        items={[
          { label: "Signed in as", value: me.data?.email ?? "-", mono: true },
          {
            label: "Returns to",
            value: consent.data ? returnsTo(consent.data.redirect_uri) : "-",
            mono: true,
          },
          { label: "Access", value: ACCESS },
        ]}
      />
      {answer.isError ? (
        <Alert tone="fail" title="The answer was not saved.">
          {errorText(answer.error)}
        </Alert>
      ) : null}
      <div className="flex flex-col gap-3">
        <Button
          variant="primary"
          disabled={!consent.data}
          loading={answer.isPending && answer.variables === true}
          onClick={() => answer.mutate(true)}
        >
          Allow
        </Button>
        <Button
          disabled={!consent.data}
          loading={answer.isPending && answer.variables === false}
          onClick={() => answer.mutate(false)}
        >
          Deny
        </Button>
      </div>
    </Frame>
  );
}
