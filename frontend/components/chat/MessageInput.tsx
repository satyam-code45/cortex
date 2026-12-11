"use client";

// The input box. Disabled while a run is in flight: one investigation at a
// time keeps the trace panel unambiguous, and the backend queues runs per
// conversation anyway.
//
// Above it, one toggle per source the user's runs can reach, so a question can
// leave a source out. The last one left on cannot be turned off: a question
// that may search nothing cannot be answered.

import { ArrowUp } from "lucide-react";
import { type FormEvent, useState } from "react";

import { Button } from "@/components/ui/button";
import type { SourceName } from "@/lib/types";

const LABELS: Record<SourceName, string> = { jira: "Jira", notion: "Notion", gmail: "Gmail" };
// One colour per source, used only for the small dot beside its name.
export const SOURCE_DOT: Record<string, string> = {
  jira: "bg-sky-500",
  notion: "bg-foreground/70",
  gmail: "bg-rose-500",
  knowledge_base: "bg-amber-500",
};

export function MessageInput({
  onSend,
  disabled,
  busy = false,
  sources = [],
  chosen = sources,
  onChoose,
}: {
  onSend: (text: string) => void;
  disabled: boolean;
  /** A run is in flight: say so in the empty composer. */
  busy?: boolean;
  sources?: SourceName[];
  chosen?: SourceName[];
  onChoose?: (next: SourceName[]) => void;
}) {
  const [text, setText] = useState("");

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = text.trim();
    if (trimmed === "" || disabled) return;
    onSend(trimmed);
    setText("");
  };

  const toggle = (s: SourceName) => {
    const next = chosen.includes(s) ? chosen.filter((c) => c !== s) : [...chosen, s];
    if (next.length > 0) onChoose?.(sources.filter((x) => next.includes(x)));
  };

  return (
    <form onSubmit={submit} className="px-4 pb-4 pt-2 sm:px-6">
      <div className="mx-auto max-w-3xl rounded-2xl border border-border bg-card transition-[border-color,box-shadow] focus-within:border-foreground/25 focus-within:shadow-[0_0_0_4px_color-mix(in_srgb,var(--ring)_12%,transparent)]">
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              e.currentTarget.form?.requestSubmit();
            }
          }}
          placeholder={busy ? "Investigating" : "Ask about your projects"}
          aria-label="Ask Cortex"
          disabled={disabled}
          rows={1}
          autoFocus
          className="block max-h-48 min-h-[56px] w-full resize-none bg-transparent px-4 pt-4 text-[15px] leading-relaxed outline-none [field-sizing:content] placeholder:text-muted-foreground disabled:cursor-not-allowed"
        />
        <div className="flex items-center gap-2 px-3 pb-3 pt-1">
          {sources.length > 1 && onChoose ? (
            <div role="group" aria-label="Sources to search" className="flex flex-wrap items-center gap-1.5 text-xs">
              <span className="mr-0.5 text-muted-foreground">Search</span>
              {sources.map((s) => {
                const on = chosen.includes(s);
                const last = on && chosen.length === 1;
                return (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={on}
                    disabled={disabled || last}
                    title={last ? "At least one source stays on" : undefined}
                    onClick={() => toggle(s)}
                    className={
                      "flex h-7 items-center gap-1.5 rounded-lg border px-2.5 transition-colors disabled:cursor-not-allowed " +
                      (on
                        ? "border-border bg-accent text-foreground disabled:opacity-80"
                        : "border-dashed border-border text-muted-foreground hover:bg-accent/60 disabled:opacity-50")
                    }
                  >
                    <span className={`size-1.5 rounded-full ${on ? SOURCE_DOT[s] : "bg-muted-foreground/40"}`} aria-hidden="true" />
                    {LABELS[s]}
                  </button>
                );
              })}
            </div>
          ) : (
            <span className="text-xs text-muted-foreground">
              <kbd className="rounded border border-border px-1 font-sans">Enter</kbd> to send
            </span>
          )}
          <Button type="submit" size="icon" disabled={disabled || !text.trim()} aria-label="Send" className="ml-auto size-8 rounded-lg">
            <ArrowUp className="size-4" />
          </Button>
        </div>
      </div>
    </form>
  );
}
