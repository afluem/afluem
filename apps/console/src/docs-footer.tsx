import { ArrowUpRight, BookOpen } from "lucide-react";
import { docsLabel, docsOf } from "./docs.ts";

/** The foot of every page: its docs page by path, opened in a new tab. */
export function DocsFooter({ page }: { page: string }) {
  const href = docsOf(page);
  return (
    <footer className="mt-16 flex items-center gap-2 border-t border-line pt-4 pb-6 text-sm text-ink-muted">
      <BookOpen size={14} aria-hidden />
      <span>Docs</span>
      <a
        className="inline-flex items-center gap-1 font-mono text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-focus"
        href={href}
        target="_blank"
        rel="noreferrer"
      >
        {docsLabel(href)}
        <ArrowUpRight size={12} aria-hidden />
      </a>
    </footer>
  );
}
