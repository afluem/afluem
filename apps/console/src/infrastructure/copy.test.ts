import { expect, test } from "vitest";
import { ApiError } from "../api/index.ts";
import { errorText, failure, waitText } from "./copy.ts";

test("a failure says nothing changed, what the API answered and why", () => {
  expect(failure(new ApiError(503, "The database did not answer within 5s."))).toBe(
    "Nothing was changed. The API answered 503: The database did not answer within 5s.",
  );
  expect(failure(new Error("Failed to fetch"))).toBe("Nothing was changed. Failed to fetch");
});

test("a known code reads as the console's sentence, not the API's detail", () => {
  expect(
    errorText(new ApiError(409, "a pool is already named bulk", { code: "pool_name_taken" })),
  ).toBe("Another IP pool already has this name; choose another.");
  expect(errorText(new ApiError(409, "gmail is paused", { code: "queue_paused" }))).toBe(
    "This mailbox's queue is paused; resume it, then retry.",
  );
  expect(errorText(new ApiError(409, "ips: no live node", { code: "no_live_node" }))).toBe(
    "No live delivery node owns an address of this pool; start a node with AFLUEM_MODES including delivery.",
  );
});

test("an unknown or general code keeps the API's detail", () => {
  expect(errorText(new ApiError(409, "the key is in use", { code: "conflict" }))).toBe(
    "the key is in use",
  );
  expect(errorText(new ApiError(409, "odd", { code: "constructor" }))).toBe("odd");
  expect(errorText(new ApiError(400, "name must be 1 to 64 characters"))).toBe(
    "name must be 1 to 64 characters",
  );
  expect(errorText(new Error("Failed to fetch"))).toBe("Failed to fetch");
  expect(errorText("not an error")).toBe("");
});

test("an answer with Retry-After says how long to wait, in the error and on the page", () => {
  const limited = new ApiError(429, "too many requests", { code: "rate_limited", retryAfter: 30 });
  expect(errorText(limited)).toBe("too many requests. Try again in 30 seconds.");
  expect(failure(new ApiError(503, "Starting up.", { retryAfter: 90 }))).toBe(
    "Nothing was changed. The API answered 503: Starting up. Try again in 2 minutes.",
  );
  expect(errorText(new ApiError(409, "paused", { code: "queue_paused", retryAfter: 1 }))).toBe(
    "This mailbox's queue is paused; resume it, then retry. Try again in 1 second.",
  );
});

test("the wait reads in seconds under a minute and in whole minutes, rounded up, above", () => {
  expect(waitText(0)).toBe("Try again in 0 seconds.");
  expect(waitText(59)).toBe("Try again in 59 seconds.");
  expect(waitText(60)).toBe("Try again in 1 minute.");
  expect(waitText(61)).toBe("Try again in 2 minutes.");
});
