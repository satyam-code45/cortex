"use client";

// A citation marker rendered as a clickable chip. The popover shows where the
// claim came from — source icon, title, snippet — and links out to the real
// Jira issue / Notion page / Gmail message.

import { ArrowUpRight, BookOpen, FileText, Mail, SquareKanban } from "lucide-react";

import { SOURCE_DOT } from "@/components/chat/MessageInput";
import type { ComponentType } from "react";

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import type { TraceEvidence } from "@/lib/types";

const SOURCE_LABEL: Record<string, string> = { jira: "Jira", notion: "Notion", gmail: "Gmail", knowledge_base: "Knowledge base" };

const sourceIcons: Record<string, ComponentType<{ className?: string }>> = {
  jira: SquareKanban,
  notion: FileText,
  gmail: Mail,
  knowledge_base: BookOpen,
};

export function CitationChip({
  marker,
  evidence,
}: {
  marker: number;
  evidence: TraceEvidence;
}) {
  const Icon = sourceIcons[evidence.source] ?? BookOpen;
  // This anchor is the one link that bypasses react-markdown's URL sanitizer,
  // and the URL ultimately comes from tool evidence — attacker-adjacent data.
  // Today every source builds it server-side, but nothing on the path checks
  // the scheme, so a stored javascript: URL would become one-click XSS here.
  const safeURL =
    evidence.url && /^https?:\/\//i.test(evidence.url) ? evidence.url : null;

  return (
    <Popover>
      <PopoverTrigger
        className="nums mx-0.5 inline-flex h-[18px] min-w-[18px] -translate-y-px items-center justify-center rounded-md border border-primary/25 bg-primary/10 px-1 align-middle text-[11px] font-medium text-primary transition-colors hover:bg-primary/20"
        aria-label={`Citation ${marker}: ${evidence.title ?? evidence.source}`}
      >
        {marker}
      </PopoverTrigger>
      <PopoverContent className="w-80 rounded-xl text-sm" align="start">
        <div className="flex items-start gap-2">
          <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          <div className="min-w-0">
            <p className="font-medium">{evidence.title ?? evidence.external_id}</p>
            <p className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">
              <span className={`size-1.5 rounded-full ${SOURCE_DOT[evidence.source] ?? "bg-muted-foreground"}`} />
              {SOURCE_LABEL[evidence.source] ?? evidence.source}
            </p>
          </div>
        </div>
        {evidence.snippet && (
          <p className="mt-2 line-clamp-4 text-muted-foreground">
            {evidence.snippet}
          </p>
        )}
        {safeURL && (
          <a
            href={safeURL}
            target="_blank"
            rel="noreferrer"
            className="mt-3 inline-flex items-center gap-1 text-xs font-medium text-primary underline-offset-4 hover:underline"
          >
            Open in {SOURCE_LABEL[evidence.source] ?? "source"}
            <ArrowUpRight className="size-3" />
          </a>
        )}
      </PopoverContent>
    </Popover>
  );
}
