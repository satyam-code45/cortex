"use client";

// Markdown for assistant answers. lib/citations.ts rewrites resolvable markers
// to `#cite-n` links, which the link renderer swaps for CitationChip.

import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

import { CitationChip } from "@/components/chat/CitationChip";
import { resolveMarker, rewriteMarkersToLinks } from "@/lib/citations";
import type { Trace } from "@/lib/types";

const citeHref = "#cite-";

export function AnswerMarkdown({
  markdown,
  trace,
}: {
  markdown: string;
  trace: Trace | null;
}) {
  const source = rewriteMarkersToLinks(markdown, trace);

  return (
    <div className="prose-chat">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) => {
            if (trace && href?.startsWith(citeHref)) {
              const marker = Number(href.slice(citeHref.length));
              const evidence = resolveMarker(marker, trace);
              if (evidence) {
                return <CitationChip marker={marker} evidence={evidence} />;
              }
            }
            return (
              <a href={href} target="_blank" rel="noreferrer">
                {children}
              </a>
            );
          },
        }}
      >
        {source}
      </ReactMarkdown>
    </div>
  );
}
