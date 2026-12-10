"use client";

// One row of the Sources listing: source badge, title, snippet, humanized
// date. Clicking opens the detail drawer.

import { SOURCE_DOT } from "@/components/chat/MessageInput";
import type { DocumentRow as Row } from "@/lib/types";
import { humanizeDate } from "@/lib/humanize";

export function DocumentRow({
  document,
  onOpen,
  active = false,
}: {
  document: Row;
  onOpen: (id: string) => void;
  active?: boolean;
}) {
  return (
    <button
      onClick={() => onOpen(document.id)}
      aria-current={active ? "true" : undefined}
      className={`flex w-full flex-col gap-1.5 px-5 py-4 text-left transition-colors ${active ? "bg-accent/70" : "hover:bg-accent/40"}`}
    >
      <div className="flex items-center gap-3">
        <SourceLabel source={document.source} />
        <span className="min-w-0 flex-1 truncate text-sm font-medium">{document.title || "(untitled)"}</span>
        <span className="nums shrink-0 text-xs text-muted-foreground">{humanizeDate(document.source_timestamp)}</span>
      </div>
      {document.snippet && <p className="line-clamp-2 pl-[76px] text-sm leading-relaxed text-muted-foreground max-sm:pl-0">{plain(document.snippet)}</p>}
    </button>
  );
}

const LABEL: Record<string, string> = { jira: "Jira", notion: "Notion", gmail: "Gmail" };

// A coloured dot and the source's name, in a fixed-width column so titles align.
export function SourceLabel({ source }: { source: string }) {
  return (
    <span className="flex w-16 shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
      <span className={`size-1.5 rounded-full ${SOURCE_DOT[source] ?? "bg-muted-foreground"}`} />
      {LABEL[source] ?? source}
    </span>
  );
}

// Snippets are raw markdown; headings, checkboxes and emphasis read as noise in a preview.
function plain(md: string): string {
  return md
    .replace(/^\s*#+\s*/gm, "")
    .replace(/\s#{1,6}\s/g, " ")
    .replace(/- \[[ x]\] /gi, "")
    .replace(/^\s*>\s?/gm, "")
    .replace(/[*_`]+/g, "")
    .replace(/\s+/g, " ")
    .trim();
}
