import { useShortcut } from "@afluem/react";
import type { RefObject } from "react";

/** J and K move the focus down and up the links of a `LinkList`; Enter opens the focused one. */
export function useListKeys(container: RefObject<HTMLElement | null>) {
  const move = (step: 1 | -1) => {
    const links = [
      ...(container.current?.querySelectorAll<HTMLAnchorElement>("a.af-link-row") ?? []),
    ];
    if (links.length === 0) return;
    const current = links.indexOf(document.activeElement as HTMLAnchorElement);
    const next = current === -1 ? 0 : Math.min(Math.max(current + step, 0), links.length - 1);
    links[next]?.focus();
  };
  useShortcut({ keys: "j", description: "Next row", group: "Lists", run: () => move(1) });
  useShortcut({ keys: "k", description: "Previous row", group: "Lists", run: () => move(-1) });
}
