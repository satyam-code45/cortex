"use client";

// One tool call in the trace panel: name, compact arguments, running/done
// state, latency, evidence count.

import { Check, CircleAlert, Loader2 } from "lucide-react";

import { SOURCE_DOT } from "@/components/chat/MessageInput";
import { cn } from "@/lib/utils";

export interface ToolCallView {
  toolCallId: string;
  tool: string;
  arguments: unknown;
  done: boolean;
  status: string; // "ok" | "error" once done
  error?: string;
  latencyMs?: number;
  evidenceCount?: number;
  cacheHit?: boolean;
}

// compactArgs renders tool arguments on one line, capped: the trace panel is a
// feed, not an inspector, and the full arguments stay available in the trace
// API for anyone digging.
function compactArgs(args: unknown): string {
  let text: string;
  try {
    // {"query":"Atlas","limit":5} reads better as: query Atlas, limit 5
    text =
      typeof args === "string"
        ? args
        : args && typeof args === "object" && !Array.isArray(args)
          ? Object.entries(args as Record<string, unknown>)
              .map(([k, v]) => `${k} ${typeof v === "string" ? v : JSON.stringify(v)}`)
              .join(", ")
          : JSON.stringify(args);
  } catch {
    return "…";
  }
  if (!text) return "";
  return text.length > 120 ? text.slice(0, 120) + "…" : text;
}

// jira_search_issues → jira; the knowledge-base tool has no prefix.
export function sourceOf(tool: string): string {
  const p = tool.split("_")[0];
  return p === "jira" || p === "notion" || p === "gmail" ? p : "knowledge_base";
}

export function ToolCallCard({ call, step, last = false }: { call: ToolCallView; step?: number; last?: boolean }) {
  const failed = call.done && call.status !== "ok";
  return (
    <div className="relative flex gap-3 pb-4">
      {!last && <span className="absolute bottom-0 left-[11px] top-7 w-px bg-border" aria-hidden="true" />}
      <span
        className={cn(
          "nums relative z-10 flex size-6 shrink-0 items-center justify-center rounded-full border bg-card text-[11px]",
          failed ? "border-destructive/40 text-destructive" : call.done ? "border-border text-muted-foreground" : "border-primary/50 text-primary",
        )}
      >
        {!call.done ? <Loader2 className="size-3 animate-spin" /> : failed ? <CircleAlert className="size-3" /> : (step ?? <Check className="size-3" />)}
      </span>
      <div className="min-w-0 flex-1 rounded-xl border border-border bg-card px-3 py-2.5">
        <div className="flex items-center gap-2">
          <span className={cn("size-1.5 shrink-0 rounded-full", SOURCE_DOT[sourceOf(call.tool)])} aria-hidden="true" />
          <span className="truncate font-mono text-[12px]">{call.tool}</span>
          {call.done && call.latencyMs !== undefined && (
            <span className="nums ml-auto shrink-0 text-[11px] text-muted-foreground">{formatLatency(call.latencyMs)}</span>
          )}
        </div>
        <p className="mt-1 line-clamp-2 break-all font-mono text-[11px] leading-relaxed text-muted-foreground">{compactArgs(call.arguments)}</p>
        {call.done && (call.evidenceCount !== undefined || call.cacheHit) && !failed && (
          <p className="mt-1.5 flex gap-3 text-[11px] text-muted-foreground">
            {call.evidenceCount !== undefined && (
              <span className="nums">
                {call.evidenceCount} {call.evidenceCount === 1 ? "source" : "sources"} found
              </span>
            )}
            {call.cacheHit && <span>from cache</span>}
          </p>
        )}
        {failed && call.error && <p className="mt-1.5 text-[11px] text-destructive">{call.error}</p>}
      </div>
    </div>
  );
}

export function formatLatency(ms: number): string {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}
