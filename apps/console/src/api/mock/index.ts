import { ApiError } from "../errors.ts";
import { currentScenario } from "../scenario.ts";
import type { Api, DeliveryStats, StatsWindow } from "../types.ts";
import { deliveryStats, replyStats } from "./delivery.ts";
import { findings } from "./findings.ts";
import { instance } from "./instance.ts";
import { listMessages, sourceStats } from "./messages.ts";

/** The one clock of the mock; tests fix it with vi.setSystemTime. */
export function mockNow(): Date {
  return new Date();
}

async function answer<T>(build: () => T): Promise<T> {
  const scenario = currentScenario();
  await new Promise((resolve) => setTimeout(resolve, scenario === "slow" ? 2000 : 120));
  if (scenario === "error") {
    throw new ApiError(503, "The database did not answer within 5s.");
  }
  return build();
}

function emptyStats(window: StatsWindow): DeliveryStats {
  const stats = deliveryStats(window, mockNow());
  const zero = { sent: 0, delivered: 0, deferred: 0, returned: 0 };
  return {
    ...stats,
    totals: zero,
    previous: zero,
    buckets: stats.buckets.map((b) => ({ start: b.start, delivered: 0, deferred: 0, returned: 0 })),
  };
}

const empty = () => currentScenario() === "empty";

/** Answers every operation from generated data, shaped by ?scenario=. */
export const mockApi: Api = {
  getInstance: () =>
    answer(() =>
      instance({
        queued: empty() ? 0 : deliveryStats("24h", mockNow()).totals.deferred,
        update: currentScenario() === "update",
      }),
    ),
  getDeliveryStats: (window) =>
    answer(() => (empty() ? emptyStats(window) : deliveryStats(window, mockNow()))),
  listSourceStats: (window, limit) =>
    answer(() => {
      const list = sourceStats(window, mockNow(), limit);
      return empty() ? { ...list, data: [] } : list;
    }),
  listReplyStats: (window, limit) =>
    answer(() => {
      const list = replyStats(window, mockNow(), limit);
      return empty() ? { ...list, data: [] } : list;
    }),
  listMessages: (query) =>
    answer(() => {
      const list = listMessages(query, mockNow());
      return empty() ? { ...list, data: [], total: 0, has_more: false } : list;
    }),
  listFindings: () =>
    answer(() => ({
      data: empty() || currentScenario() === "all-clear" ? [] : findings(mockNow()),
    })),
};
