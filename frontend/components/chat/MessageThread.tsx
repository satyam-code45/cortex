"use client";

// The message thread: stored history plus the in-flight run's states.
//
// Assistant messages carry agent_run_id (added by migration 004); the thread
// fetches that run's trace lazily so citation markers resolve to chips even in
// a re-opened conversation. Messages without a run link — user messages, rows
// from before the migration — render their markers as plain text.

import { useEffect, useRef } from "react";

import { ArrowUpRight, ListTree } from "lucide-react";

import { AnswerMarkdown } from "@/components/chat/AnswerMarkdown";
import { CortexMark } from "@/components/nav/Header";
import RotatingWord from "@/components/RotatingWord";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import type { Message, Trace } from "@/lib/types";
import { cn } from "@/lib/utils";

interface Props {
  // null while loading a selected conversation.
  messages: Message[] | null;
  investigating: boolean;
  // The live run's answer, shown until the reloaded history covers it.
  liveAnswer: string | null;
  runError: string | null;
  traces: Record<string, Trace>;
  activeRunId: string | null;
  onSelectRun: (runId: string) => void;
  onNeedTrace: (runId: string) => void;
  hasConversation: boolean;
  // Example questions on the empty screen; absent when asking is not possible yet.
  onAsk?: (question: string) => void;
  examples?: string[];
  // Shown under the empty screen's heading: setup steps and tool status.
  setup?: React.ReactNode;
}

export function MessageThread({
  messages,
  investigating,
  liveAnswer,
  runError,
  traces,
  activeRunId,
  onSelectRun,
  onNeedTrace,
  hasConversation,
  onAsk,
  examples = [],
  setup,
}: Props) {
  // Fetch traces for answers whose chips cannot resolve yet.
  useEffect(() => {
    for (const m of messages ?? []) {
      if (m.role === "assistant" && m.agent_run_id && !traces[m.agent_run_id]) {
        onNeedTrace(m.agent_run_id);
      }
    }
  }, [messages, traces, onNeedTrace]);

  // Keep the newest message in view as the conversation grows.
  const endRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [messages, investigating, liveAnswer, runError]);

  if (!hasConversation) {
    return (
      <div className="paper flex min-h-0 flex-1 items-center justify-center overflow-y-auto p-6">
        <div className="w-full max-w-xl">
          <CortexMark className="sb-rise size-9 rounded-xl" />
          <h1 className="mt-5 text-[28px] leading-tight sm:text-[32px]">
            <span className="sb-fade block">Ask across</span>
            <RotatingWord />
          </h1>
          <p className="sb-rise mt-3 max-w-[52ch] text-[15px] leading-relaxed text-muted-foreground" style={{ animationDelay: "350ms" }}>
            It investigates live data, shows every step in the trace, and cites what it read.
          </p>
          {setup}
          {examples.length > 0 && (
            <ul className="mt-7 space-y-2">
              {examples.map((q, i) => (
                <li key={q} className="sb-rise" style={{ animationDelay: `${450 + i * 80}ms` }}>
                  <button
                    type="button"
                    onClick={() => onAsk?.(q)}
                    disabled={!onAsk}
                    className="group flex w-full items-center gap-3 rounded-xl border border-border bg-card px-4 py-3 text-left text-sm transition-[border-color,background-color] hover:border-foreground/20 disabled:cursor-not-allowed disabled:opacity-60"
                  >
                    <span className="flex-1">{q}</span>
                    <ArrowUpRight className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-foreground" />
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    );
  }
  const showLiveAnswer =
    liveAnswer !== null &&
    !(messages ?? []).some(
      (m) => m.role === "assistant" && m.agent_run_id === activeRunId,
    );

  return (
    <ScrollArea className="min-h-0 flex-1">
      <div className="mx-auto flex max-w-3xl flex-col gap-8 px-4 py-8 sm:px-6">
        {messages === null ? (
          <>
            <Skeleton className="h-11 w-2/3 self-end rounded-2xl" />
            <Skeleton className="h-28 w-full rounded-2xl" />
          </>
        ) : (
          messages.map((m) =>
            m.role === "user" ? (
              <div
                key={m.id}
                className="sb-rise max-w-[85%] self-end whitespace-pre-wrap rounded-2xl rounded-br-md bg-accent px-4 py-2.5 text-[15px] leading-relaxed"
              >
                {m.content}
              </div>
            ) : (
              <article key={m.id} className="sb-rise">
                <AnswerHeader
                  steps={m.agent_run_id ? traces[m.agent_run_id]?.tool_calls.length : undefined}
                  active={m.agent_run_id !== null && m.agent_run_id === activeRunId}
                  onTrace={m.agent_run_id ? () => onSelectRun(m.agent_run_id!) : undefined}
                />
                <div className="text-[15px]">
                  <AnswerMarkdown
                    markdown={m.content}
                    trace={m.agent_run_id ? (traces[m.agent_run_id] ?? null) : null}
                  />
                </div>
              </article>
            ),
          )
        )}

        {showLiveAnswer && (
          <article className="sb-rise">
            <AnswerHeader active />
            <div className="text-[15px]">
              <AnswerMarkdown
                markdown={liveAnswer}
                trace={activeRunId ? (traces[activeRunId] ?? null) : null}
              />
            </div>
          </article>
        )}

        {investigating && (
          <div className="sb-rise flex items-center gap-2.5 text-sm text-muted-foreground" role="status">
            <CortexMark className="size-6 rounded-md" />
            Investigating
            <span className="flex gap-0.5" aria-hidden="true">
              {[0, 1, 2].map((i) => (
                <span
                  key={i}
                  className="size-1 animate-[sb-fade_900ms_ease-in-out_infinite_alternate] rounded-full bg-current"
                  style={{ animationDelay: `${i * 150}ms` }}
                />
              ))}
            </span>
            <span className="hidden text-xs sm:inline">each step shows in the trace</span>
          </div>
        )}

        {runError && (
          <div className="sb-rise rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-3 text-sm">
            <p className="font-medium text-destructive">Run failed</p>
            <p className="mt-1 text-muted-foreground">{runError}</p>
          </div>
        )}

        <div ref={endRef} />
      </div>
    </ScrollArea>
  );
}

function AnswerHeader({ steps, active, onTrace }: { steps?: number; active: boolean; onTrace?: () => void }) {
  return (
    <div className="mb-2 flex items-center gap-2.5">
      <CortexMark className="size-6 rounded-md" />
      <span className="text-sm font-medium">Cortex</span>
      {onTrace && (
        <button
          type="button"
          onClick={onTrace}
          aria-pressed={active}
          className={cn(
            "ml-auto flex h-7 items-center gap-1.5 rounded-lg px-2.5 text-xs transition-colors",
            active ? "bg-accent text-foreground" : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
          )}
        >
          <ListTree className="size-3.5" />
          {active ? "Showing trace" : "Show trace"}
          {steps !== undefined && <span className="nums text-muted-foreground">{steps} steps</span>}
        </button>
      )}
    </div>
  );
}
