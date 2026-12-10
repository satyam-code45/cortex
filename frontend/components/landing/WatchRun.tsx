"use client";

import { useEffect, useState } from "react";

import { STAGES, STEPS } from "./run";

// How a run goes, one stage at a time: the stage on the left, its tool calls
// on the right. It moves along on its own until someone picks a stage.

const STAGE_MS = 4000;

export default function WatchRun() {
  const [active, setActive] = useState(0);
  const [auto, setAuto] = useState(true);

  useEffect(() => {
    if (!auto || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const t = setInterval(() => setActive((a) => (a + 1) % STAGES.length), STAGE_MS);
    return () => clearInterval(t);
  }, [auto]);

  const stage = STAGES[active];
  const pick = (i: number) => {
    setAuto(false);
    setActive(i);
  };

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
      <div role="tablist" aria-label="Stages of the run" data-reveal-children className="grid grid-cols-[minmax(0,1fr)] gap-2 sm:grid-cols-2 lg:grid-cols-1">
        {STAGES.map((s, i) => {
          const on = i === active;
          return (
            <button
              key={s.src}
              role="tab"
              id={`stage-${s.src}`}
              aria-selected={on}
              aria-controls="stage-panel"
              onClick={() => pick(i)}
              className={`rounded-2xl border p-4 text-left transition-colors ${on ? "border-foreground/25 bg-card" : "border-transparent hover:bg-accent/60"}`}
            >
              <span className="flex items-center gap-3">
                <span className={`nums font-mono text-sm ${on ? "text-primary" : "text-muted-foreground"}`}>{String(i + 1).padStart(2, "0")}</span>
                <span className="text-sm text-muted-foreground">{s.name}</span>
                <span className="relative h-px flex-1 bg-border">
                  {on && <span key={`bar-${i}-${auto}`} className={`absolute inset-y-0 left-0 bg-primary ${auto ? "lp-bar" : "w-full"}`} />}
                </span>
              </span>
              <span className="mt-2 block font-medium">{s.h}</span>
              <span className={`mt-1 block text-[15px] leading-relaxed text-muted-foreground ${on ? "" : "lg:hidden"}`}>{s.p}</span>
            </button>
          );
        })}
      </div>

      <div
        id="stage-panel"
        role="tabpanel"
        aria-labelledby={`stage-${stage.src}`}
        className="overflow-hidden rounded-2xl border border-border bg-card"
      >
        <div className="flex items-center justify-between border-b border-border px-5 py-3.5 text-[13px] text-muted-foreground">
          <span>Trace</span>
          <span className="nums font-mono">8 steps</span>
        </div>
        <ol className="divide-y divide-border">
          {STEPS.map((s, i) => {
            const on = s.src === stage.src;
            return (
              <li
                key={s.tool + s.arg}
                className={`grid grid-cols-[24px_minmax(0,1fr)] gap-x-3 gap-y-1 px-5 py-3 font-mono text-[12px] transition-opacity duration-300 sm:grid-cols-[24px_minmax(0,11rem)_minmax(0,1fr)_auto] sm:items-center ${
                  on ? "opacity-100" : "opacity-35"
                }`}
              >
                <span className={`nums ${on ? "text-primary" : "text-muted-foreground"}`}>{i + 1}</span>
                <span className="truncate text-foreground">{s.tool}</span>
                <span className="col-start-2 truncate text-muted-foreground sm:col-start-auto">{s.arg}</span>
                <span className={`col-start-2 sm:col-start-auto sm:text-right ${s.src === "answer" ? "text-emerald-600 dark:text-emerald-400" : "text-muted-foreground"}`}>
                  {s.res}
                </span>
              </li>
            );
          })}
        </ol>
      </div>
    </div>
  );
}
