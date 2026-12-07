import { QueryObserver } from "@tanstack/react-query";
import { afterEach, expect, test, vi } from "vitest";
import { ApiError, api, type User } from "./api/index.ts";
import { createQueryClient, MAX_RETRY_AFTER, meQuery } from "./queries.ts";

afterEach(() => {
  vi.restoreAllMocks();
});

const user = { id: "00000001-0000-7000-8000-0000000000e1", email: "ana@example.com" } as User;

test("401 answers during a session drop the user once, however many queries fail", async () => {
  const getMe = vi.spyOn(api, "getMe").mockRejectedValue(new ApiError(401, "signed out"));
  const client = createQueryClient();
  client.setQueryData(meQuery().queryKey, user);
  const me = new QueryObserver(client, { ...meQuery(), staleTime: Number.POSITIVE_INFINITY });
  const unsubscribe = me.subscribe(() => {});
  const failing = ["a", "b", "c"].map((id) =>
    client
      .fetchQuery({
        queryKey: ["page", id],
        queryFn: () => Promise.reject(new ApiError(401, "signed out")),
      })
      .catch(() => undefined),
  );
  await Promise.all(failing);
  await vi.waitFor(() => expect(me.getCurrentResult().isError).toBe(true));
  expect(me.getCurrentResult().data).toBeUndefined();
  expect(getMe).toHaveBeenCalledOnce();
  unsubscribe();
});

test("a 401 without a session, such as a wrong password, leaves the user query alone", async () => {
  const getMe = vi.spyOn(api, "getMe");
  const client = createQueryClient();
  await client
    .fetchQuery({
      queryKey: ["login"],
      queryFn: () => Promise.reject(new ApiError(401, "the email or the password is wrong")),
    })
    .catch(() => undefined);
  expect(getMe).not.toHaveBeenCalled();
  expect(client.getQueryState(meQuery().queryKey)).toBeUndefined();
});

const busy = (status: number, retryAfter?: number) =>
  new ApiError(status, "busy", {
    code: status === 429 ? "rate_limited" : "unavailable",
    retryAfter,
  });

async function settle(failures: ApiError[], wait: number) {
  vi.useFakeTimers();
  const answers = [...failures];
  const fetch = vi.fn(async () => {
    const next = answers.shift();
    if (next) throw next;
    return "ok";
  });
  const client = createQueryClient();
  const result = client.fetchQuery({ queryKey: ["busy"], queryFn: fetch }).then(
    (value) => ({ value }),
    (error: unknown) => ({ error }),
  );
  await vi.advanceTimersByTimeAsync(wait - 1);
  const before = fetch.mock.calls.length;
  await vi.advanceTimersByTimeAsync(1);
  const settled = await result;
  vi.useRealTimers();
  return { settled, before, calls: fetch.mock.calls.length };
}

test("a 429 or a 503 is asked once more when its Retry-After has passed", async () => {
  for (const status of [429, 503]) {
    const { settled, before, calls } = await settle([busy(status, 2)], 2000);
    expect(before).toBe(1);
    expect(calls).toBe(2);
    expect(settled).toEqual({ value: "ok" });
  }
});

test("a second 429 after the wait is shown, so the retry is bounded to one", async () => {
  const { settled, calls } = await settle([busy(429, 1), busy(429, 1), busy(429, 1)], 1000);
  expect(calls).toBe(2);
  expect(settled).toMatchObject({ error: { status: 429, retryAfter: 1 } });
});

test("a wait longer than MAX_RETRY_AFTER, or none, is shown at once instead of waited out", async () => {
  for (const failure of [busy(429, MAX_RETRY_AFTER + 1), busy(503), busy(429), busy(404, 1)]) {
    const { settled, calls } = await settle([failure], 1);
    expect(calls).toBe(1);
    expect(settled).toEqual({ error: failure });
  }
});
