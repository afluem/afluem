import { readFileSync } from "node:fs";

/** A webhook request the instance sent, captured for a provider's verification code. */
export interface WebhookSample {
  /** What the API showed of the endpoint's signing secret. */
  secret: string;
  /** The request's headers, lowercased. */
  headers: Record<string, string>;
  body: string;
  /** The id of the message the event is about. */
  messageId: string;
}

/** The instance the Go driver started for one provider. */
export interface Instance {
  /** The provider's base URL: the instance's origin and /compat/<provider>. */
  baseURL: string;
  domain: string;
  /** A full_access key of an admin. */
  adminKey: string;
  /** A full_access key of a member. */
  memberKey: string;
  sendingKey: string;
  /** A sending_access key limited to one message an hour. */
  limitedKey: string;
  webhook: WebhookSample;
}

function required(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(
      `${name} is not set: the conformance tests run from go test ./internal/compat (just check), which starts the instance`,
    );
  }
  return value;
}

/** Reads the instance from the environment the Go driver sets. */
export function instance(): Instance {
  return {
    baseURL: required("AFLUEM_COMPAT_URL"),
    domain: required("AFLUEM_DOMAIN"),
    adminKey: required("AFLUEM_ADMIN_KEY"),
    memberKey: required("AFLUEM_MEMBER_KEY"),
    sendingKey: required("AFLUEM_SENDING_KEY"),
    limitedKey: required("AFLUEM_LIMITED_KEY"),
    webhook: JSON.parse(readFileSync(required("AFLUEM_WEBHOOK_SAMPLE"), "utf8")) as WebhookSample,
  };
}

export const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
