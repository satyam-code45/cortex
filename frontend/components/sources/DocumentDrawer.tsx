"use client";

// The detail drawer: full content of one document plus the "Open in …" link
// back to the live source. A fixed right-side panel rather than a modal — the
// listing stays visible and clickable behind it.

import { useEffect, useState } from "react";

import { ArrowUpRight, X } from "lucide-react";

import { SourceLabel } from "@/components/sources/DocumentRow";
import { Button } from "@/components/ui/button";
import { ApiRequestError, getDocument } from "@/lib/api";
import { humanizeDate } from "@/lib/humanize";
import type { DocumentDetail } from "@/lib/types";

const sourceLabels: Record<string, string> = {
  jira: "Open in Jira",
  notion: "Open in Notion",
  gmail: "Open in Gmail",
};

export function DocumentDrawer({
  documentId,
  onClose,
}: {
  documentId: string;
  onClose: () => void;
}) {
  // State keyed by the document it belongs to and reset during render when
  // the key changes (the React "adjust state when props change" pattern), so
  // the effect never writes state synchronously.
  const [state, setState] = useState<{
    id: string;
    doc: DocumentDetail | null;
    error: string | null;
  }>({ id: documentId, doc: null, error: null });
  if (state.id !== documentId) {
    setState({ id: documentId, doc: null, error: null });
  }
  const { doc, error } = state.id === documentId ? state : { doc: null, error: null };

  useEffect(() => {
    getDocument(documentId).then(
      (loaded) =>
        setState((prev) =>
          prev.id === documentId ? { ...prev, doc: loaded } : prev,
        ),
      (err: unknown) =>
        setState((prev) =>
          prev.id === documentId
            ? {
                ...prev,
                error:
                  err instanceof ApiRequestError
                    ? err.message
                    : "failed to load",
              }
            : prev,
        ),
    );
  }, [documentId]);

  return (
    <aside className="sb-rise fixed inset-y-0 right-0 z-30 flex w-full flex-col border-l border-border bg-background shadow-[-16px_0_40px_-24px_rgba(0,0,0,0.25)] sm:w-[28rem] lg:static lg:z-auto lg:shadow-none xl:w-[32rem]" aria-label="Document">
      <div className="flex h-14 shrink-0 items-center gap-3 border-b border-border pl-5 pr-2">
        {doc && <SourceLabel source={doc.source} />}
        <span className="min-w-0 flex-1 truncate text-sm font-medium">{doc?.title ?? "Loading…"}</span>
        <Button variant="ghost" size="icon" onClick={onClose} aria-label="Close">
          <X className="size-4" />
        </Button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-5 py-5">
        {error && <p className="text-sm text-destructive">{error}</p>}
        {!doc && !error && (
          <div className="space-y-2">
            {[90, 75, 82, 60].map((w) => (
              <div key={w} className="h-3 animate-pulse rounded bg-muted" style={{ width: `${w}%` }} />
            ))}
          </div>
        )}
        {doc && (
          <div className="flex flex-col gap-4">
            <div className="flex items-center gap-4 text-xs text-muted-foreground">
              {doc.source_timestamp && <span className="nums">{humanizeDate(doc.source_timestamp)}</span>}
              {doc.url && (
                <a href={doc.url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline">
                  {sourceLabels[doc.source] ?? "Open source"}
                  <ArrowUpRight className="size-3" />
                </a>
              )}
            </div>
            <pre className="whitespace-pre-wrap font-sans text-sm leading-relaxed">{doc.content}</pre>
          </div>
        )}
      </div>
    </aside>
  );
}
