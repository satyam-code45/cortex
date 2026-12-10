"use client";

// Sources: every indexed Jira issue, Notion page and Gmail message in one
// list. It reads our documents table (15-minute-fresh local copy), never the
// live APIs — the honest "last refreshed" stamp is the trade's other half.

import { useCallback, useEffect, useRef, useState } from "react";

import { DocumentDrawer } from "@/components/sources/DocumentDrawer";
import { DocumentRow } from "@/components/sources/DocumentRow";
import { RefreshButton } from "@/components/sources/RefreshButton";
import { SourceTabs } from "@/components/sources/SourceTabs";
import { FileSearch, Search } from "lucide-react";

import { Page } from "@/components/nav/Page";
import { Input } from "@/components/ui/input";
import { ApiRequestError, listDocuments, refreshDocuments } from "@/lib/api";
import type { DocumentsResponse, SourceName } from "@/lib/types";

// searchDebounceMs delays the query until typing pauses; every keystroke as a
// request would mostly cancel itself.
const searchDebounceMs = 300;

export default function SourcesPage() {
  const [source, setSource] = useState<SourceName | null>(null);
  const [search, setSearch] = useState("");
  const [data, setData] = useState<DocumentsResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [openId, setOpenId] = useState<string | null>(null);

  const [refreshing, setRefreshing] = useState(false);
  const [cooldownSeconds, setCooldownSeconds] = useState<number | null>(null);
  const [refreshNote, setRefreshNote] = useState<string | null>(null);

  // The latest request wins: a slow response for a stale query must not
  // overwrite the current one's results.
  const requestSeq = useRef(0);
  const load = useCallback((src: SourceName | null, q: string) => {
    const seq = ++requestSeq.current;
    listDocuments({ source: src ?? undefined, q: q || undefined }).then(
      (res) => {
        if (requestSeq.current !== seq) return;
        setData(res);
        setError(null);
      },
      (err: unknown) => {
        if (requestSeq.current !== seq) return;
        setError(
          err instanceof ApiRequestError
            ? err.message
            : "failed to load documents",
        );
      },
    );
  }, []);

  // Debounced reload on filter/search changes; immediate on first render.
  useEffect(() => {
    const timer = setTimeout(
      () => load(source, search.trim()),
      search ? searchDebounceMs : 0,
    );
    return () => clearTimeout(timer);
  }, [source, search, load]);

  const refresh = useCallback(async () => {
    setRefreshing(true);
    setRefreshNote(null);
    try {
      await refreshDocuments();
      setRefreshNote("Refresh queued — new content appears as the crawl finishes.");
      // Re-read shortly after so last_refreshed moves once the jobs finish.
      setTimeout(() => load(source, search.trim()), 5000);
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 429) {
        setCooldownSeconds(err.retryAfterSeconds ?? 60);
      } else {
        setRefreshNote(
          err instanceof ApiRequestError ? err.message : "refresh failed",
        );
      }
    } finally {
      setRefreshing(false);
    }
  }, [load, search, source]);

  const total = data ? Object.values(data.counts).reduce((n, c) => n + c, 0) : null;

  return (
    <div className="flex h-full">
      <main className="min-w-0 flex-1">
        <Page
          title="Sources"
          description={
            total === null
              ? "Everything Cortex has indexed from your workspace."
              : `${total} ${total === 1 ? "document" : "documents"} indexed from Jira, Notion and Gmail. The agent searches these alongside its live tools.`
          }
          actions={
            <RefreshButton
              lastRefreshed={data?.last_refreshed ?? null}
              cooldownSeconds={cooldownSeconds}
              refreshing={refreshing}
              onRefresh={() => void refresh()}
              onCooldownEnd={() => setCooldownSeconds(null)}
            />
          }
        >
          <div className="sb-rise flex flex-wrap items-center gap-3" style={{ animationDelay: "300ms" }}>
            <SourceTabs active={source} counts={data?.counts ?? {}} onSelect={setSource} />
            <div className="relative ml-auto w-full sm:w-72">
              <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search titles and content"
                aria-label="Search documents"
                className="pl-9"
              />
            </div>
          </div>

          {(error ?? refreshNote) && (
            <p className={`mt-4 rounded-xl border px-4 py-2.5 text-sm ${error ? "border-destructive/30 bg-destructive/5 text-destructive" : "border-border bg-card text-muted-foreground"}`}>
              {error ?? refreshNote}
            </p>
          )}

          <div className="sb-rise mt-4 overflow-hidden rounded-2xl border border-border bg-card" style={{ animationDelay: "380ms" }}>
            {data === null ? (
              <p className="p-6 text-sm text-muted-foreground">Loading…</p>
            ) : data.documents.length === 0 ? (
              <div className="px-6 py-14 text-center">
                <FileSearch className="mx-auto size-5 text-muted-foreground" strokeWidth={1.5} />
                <p className="mt-3 text-sm font-medium">No documents match</p>
                <p className="mt-1 text-sm text-muted-foreground">
                  {search || source ? "Try another word or source." : "Refresh to crawl your sources. New content appears as the crawl finishes."}
                </p>
              </div>
            ) : (
              <ul className="divide-y divide-border">
                {data.documents.map((doc) => (
                  <li key={doc.id}>
                    <DocumentRow document={doc} onOpen={setOpenId} active={doc.id === openId} />
                  </li>
                ))}
              </ul>
            )}
          </div>
        </Page>
      </main>
      {openId && <DocumentDrawer documentId={openId} onClose={() => setOpenId(null)} />}
    </div>
  );
}
