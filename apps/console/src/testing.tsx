import { ShortcutsProvider, ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, vi } from "vitest";
import { createQueryClient } from "./queries.ts";

export const NOW = new Date("2026-11-30T14:37:12Z");

export function fixClock(reset?: () => void) {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
    reset?.();
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    window.history.replaceState(null, "", "/");
  });
}

export const providers = (node: ReactNode, client = createQueryClient()) => (
  <QueryClientProvider client={client}>
    <ShortcutsProvider defaultEnabled>
      <ToastProvider>{node}</ToastProvider>
    </ShortcutsProvider>
  </QueryClientProvider>
);

export function wrap(node: ReactNode, scenario?: string) {
  if (scenario) window.history.replaceState(null, "", `/?scenario=${scenario}`);
  return render(providers(node));
}
