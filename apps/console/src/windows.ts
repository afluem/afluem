import { STATS_WINDOWS, type StatsWindow } from "./api/index.ts";

/** A window of the contract from a URL value, 24h when absent or unknown. */
export function parseWindow(value: unknown): StatsWindow {
  return STATS_WINDOWS.find((w) => w === value) ?? "24h";
}
