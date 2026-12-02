import type { StatusKind } from "@afluem/react";
import { DMARC_WINDOWS, type DmarcSource, type DmarcWindow } from "../api/index.ts";
import { stringifySearch } from "../search.ts";

export const DMARC_PATH = "/infrastructure/dmarc";

/** The share of messages that must pass for a source to count as passing. */
export const PASSING = 0.98;

export interface DmarcSearch {
  window?: DmarcWindow;
  domain?: string;
}

export function parseDmarcSearch(raw: Record<string, unknown>): DmarcSearch {
  const search: DmarcSearch = {};
  if (DMARC_WINDOWS.includes(raw.window as DmarcWindow) && raw.window !== "7d") {
    search.window = raw.window as DmarcWindow;
  }
  if (typeof raw.domain === "string" && raw.domain.trim()) search.domain = raw.domain.trim();
  return search;
}

/** The default window and an empty domain leave the URL. */
export function changeDmarcSearch(current: DmarcSearch, changes: Partial<DmarcSearch>) {
  const next: DmarcSearch = { ...current, ...changes };
  if (!next.window || next.window === "7d") delete next.window;
  if (!next.domain) delete next.domain;
  return next;
}

export const dmarcHref = (search: DmarcSearch) => `${DMARC_PATH}${stringifySearch({ ...search })}`;

export const share = (part: number, whole: number) => (whole > 0 ? part / whole : null);

/**
 * A source of the instance that fails DMARC is a setup to fix; another
 * source that fails is an unauthenticated service or someone spoofing the
 * domain; another source that passes signs with the domain's key or is in
 * its SPF record.
 */
export function verdict(s: DmarcSource): { kind: StatusKind; word: string } {
  const passing = (share(s.passed, s.messages) ?? 1) >= PASSING;
  if (passing) return { kind: "ok", word: "Passes" };
  return s.ours ? { kind: "fail", word: "Fails" } : { kind: "warn", word: "Fails" };
}

export const senderWord = (s: DmarcSource) => (s.ours ? "This instance" : "Other");

export interface DmarcTotals {
  messages: number;
  passed: number;
  others: number;
  failingOthers: number;
}

export function totals(sources: DmarcSource[]): DmarcTotals {
  const t: DmarcTotals = { messages: 0, passed: 0, others: 0, failingOthers: 0 };
  for (const s of sources) {
    t.messages += s.messages;
    t.passed += s.passed;
    if (!s.ours) {
      t.others += 1;
      if (verdict(s).kind !== "ok") t.failingOthers += 1;
    }
  }
  return t;
}
