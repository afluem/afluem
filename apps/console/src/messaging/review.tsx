import { Avatar, Button, Checklist, EmptyState, PanelRow, Status } from "@afluem/react";
import type { UseQueryResult } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import type { ComponentProps } from "react";
import type { NewsletterReview } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { hhmm, when } from "./messaging-model.ts";

const REVIEW_STATE = {
  waiting: { kind: "info", word: "Waiting" },
  approved: { kind: "ok", word: "Approved" },
  changes_requested: { kind: "warn", word: "Changes requested" },
} as const;

export function ChecksColumn({
  checks,
  groups,
}: {
  checks: UseQueryResult<{ version: number; checked_at: string }>;
  groups: ComponentProps<typeof Checklist>["groups"];
}) {
  const c = checks.data;
  if (checks.isError && !c) {
    return (
      <EmptyState
        icon={<CloudOff size={16} aria-hidden />}
        title="The checks did not run."
        description={failure(checks.error)}
      />
    );
  }
  return (
    <Checklist
      label="Checks"
      aria-busy={!c || checks.isFetching}
      groups={groups}
      meta={c ? `Version ${c.version}, checked ${when(c.checked_at)} UTC` : "-"}
      action={
        <Button size="sm" loading={checks.isFetching} onClick={() => void checks.refetch()}>
          Run again
        </Button>
      }
    />
  );
}

export function ReviewRows({
  review,
  asked,
  agent,
}: {
  review?: NewsletterReview;
  asked: string;
  agent?: string;
}) {
  return (
    <>
      {review ? (
        <>
          <PanelRow
            label={
              <span className="af-author">
                <Avatar kind="person" name={review.reviewer} />
                <b>{review.reviewer}</b> reviewer
              </span>
            }
          >
            <Status status={REVIEW_STATE[review.state].kind}>
              {REVIEW_STATE[review.state].word}
            </Status>
          </PanelRow>
          <PanelRow
            label={
              <span className="af-author">
                <Avatar kind="person" name={review.requested_by} />
                <b>{review.requested_by}</b> {`${asked}, ${hhmm(review.requested_at)}`}
              </span>
            }
          />
        </>
      ) : (
        <PanelRow label="Review">Not requested</PanelRow>
      )}
      {agent ? (
        <PanelRow
          label={
            <span className="af-author">
              <Avatar kind="agent" />
              {agent}
            </span>
          }
        />
      ) : null}
    </>
  );
}
