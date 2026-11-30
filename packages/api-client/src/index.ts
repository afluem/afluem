import createClient from "openapi-fetch";
import type { components, paths } from "./schema.d.ts";

type Schemas = components["schemas"];

export type { components, paths };
export type Health = Schemas["Health"];
export type Problem = Schemas["Problem"];
export type Instance = Schemas["Instance"];
export type Listener = Schemas["Listener"];
export type ListenerState = Schemas["ListenerState"];
export type CheckStatus = Schemas["CheckStatus"];
export type StatsWindow = Schemas["StatsWindow"];
export type OutcomeCounts = Schemas["OutcomeCounts"];
export type DeliveryBucket = Schemas["DeliveryBucket"];
export type DeliveryStats = Schemas["DeliveryStats"];
export type SourceType = Schemas["SourceType"];
export type SourceStats = Schemas["SourceStats"];
export type SourceStatsList = Schemas["SourceStatsList"];
export type ReplyCategory = Schemas["ReplyCategory"];
export type ReplyStats = Schemas["ReplyStats"];
export type ReplyStatsList = Schemas["ReplyStatsList"];
export type Finding = Schemas["Finding"];
export type MessageStatus = Schemas["MessageStatus"];
export type Reply = Schemas["Reply"];
export type Message = Schemas["Message"];
export type MessageList = Schemas["MessageList"];
export type ListMessagesQuery = NonNullable<paths["/v1/messages"]["get"]["parameters"]["query"]>;
export type FindingList = Schemas["FindingList"];

/**
 * A typed client for the Afluem API, generated from api/openapi.yaml. It
 * calls the global fetch at request time, so tests can replace it.
 */
export function createAfluemClient(baseUrl = "") {
  return createClient<paths>({ baseUrl, fetch: (request) => globalThis.fetch(request) });
}

export type AfluemClient = ReturnType<typeof createAfluemClient>;
