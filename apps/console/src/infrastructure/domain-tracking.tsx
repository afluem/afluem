import { Alert, Button, Field, Input, Section, Status, Switch } from "@afluem/react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Clock } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { api, type DomainDetail, type DomainUpdate } from "../api/index.ts";
import { DOCS } from "../docs.ts";
import { domainQuery, domainsQuery, useAdmin } from "../queries.ts";
import { errorText } from "./copy.ts";
import { TRACKING_STATE, trackingNote } from "./domains-model.ts";

/** Opens and clicks of a domain: the switches apply at once, the subdomain waits for Save. */
export function DomainTracking({ domain: d }: { domain: DomainDetail }) {
  const queryClient = useQueryClient();
  const admin = useAdmin();
  const [subdomain, setSubdomain] = useState(d.tracking.subdomain);
  useEffect(() => setSubdomain(d.tracking.subdomain), [d.tracking.subdomain]);
  const update = useMutation({
    mutationFn: (request: DomainUpdate) => api.updateDomain(d.id, request),
    onSuccess: (next) => {
      queryClient.setQueryData(domainQuery(d.id).queryKey, next);
      void queryClient.invalidateQueries({ queryKey: domainsQuery().queryKey });
    },
  });
  const t = d.tracking;
  const state = TRACKING_STATE[t.state];
  const save = (event: FormEvent) => {
    event.preventDefault();
    update.mutate({ tracking: { subdomain } });
  };
  const changed = subdomain.trim().toLowerCase() !== t.subdomain;
  return (
    <Section
      title="Open and click tracking"
      description={
        <>
          Counts opens and clicks of the HTML mail API keys send from this domain.{" "}
          <a className="af-link" href={DOCS.tracking} target="_blank" rel="noreferrer">
            How tracking works
          </a>
        </>
      }
      aside={
        <Status
          status={state.kind}
          icon={t.state === "pending" ? <Clock size={14} aria-hidden /> : undefined}
        >
          {state.word}
        </Status>
      }
      aria-busy={update.isPending}
    >
      <div className="flex flex-col gap-4">
        <Switch
          label="Track opens"
          hint="Adds a 1 by 1 image to the HTML part. Apple Mail Privacy Protection opens count apart."
          checked={t.opens}
          disabled={!admin || update.isPending}
          onCheckedChange={(opens) => update.mutate({ tracking: { opens } })}
        />
        <Switch
          label="Track clicks"
          hint="Sends each http and https link through the tracking host, which redirects to it. Unsubscribe links stay as they are."
          checked={t.clicks}
          disabled={!admin || update.isPending}
          onCheckedChange={(clicks) => update.mutate({ tracking: { clicks } })}
        />
        <form className="flex flex-wrap items-end gap-2" onSubmit={save}>
          <Field label="Tracking subdomain" className="w-full max-w-md">
            <Input
              mono
              value={subdomain}
              maxLength={63}
              suffix={`.${d.name}`}
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => setSubdomain(event.currentTarget.value)}
            />
          </Field>
          <Button type="submit" disabled={!admin || !changed} loading={update.isPending && changed}>
            Save
          </Button>
        </form>
        {update.isError ? (
          <Alert tone="fail" title="Tracking did not change.">
            {errorText(update.error)}
          </Alert>
        ) : null}
        <p className="text-body text-ink-muted">{trackingNote(d)}</p>
      </div>
    </Section>
  );
}
