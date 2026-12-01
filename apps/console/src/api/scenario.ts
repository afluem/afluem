export const SCENARIOS = ["empty", "error", "slow", "all-clear", "update", "first-run"] as const;

export type Scenario = (typeof SCENARIOS)[number];

/** The ?scenario= of the current URL when it names a known scenario. */
export function currentScenario(search = window.location.search): Scenario | undefined {
  const value = new URLSearchParams(search).get("scenario");
  return SCENARIOS.find((scenario) => scenario === value);
}
