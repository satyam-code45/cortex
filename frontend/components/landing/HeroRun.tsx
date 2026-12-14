"use client";

import { RotateCcw } from "lucide-react";
import { useEffect, useState } from "react";

import { CITES, STEPS } from "./run";

// The hero: the Atlas question running. Tool calls land one by one, then the
// answer arrives with its citations; pointing at a citation lights its source.

const TOOLS = STEPS.filter((s) => s.src !== "answer");
const STEP_MS = 520;

function Cite({ n, on, set }: { n: number; on: boolean; set: (n: number | null) => void }) {
  return (
    <button
      type="button"
      onPointerEnter={() => set(n)}
      onPointerLeave={() => set(null)}
      onFocus={() => set(n)}
      onBlur={() => set(null)}
      aria-label={`Source ${n}: ${CITES[n - 1].title}`}
      className={`nums mx-0.5 inline-flex h-5 min-w-5 -translate-y-px items-center justify-center rounded-md px-1 align-middle font-mono text-[11px] transition-colors ${
        on ? "bg-primary text-primary-foreground" : "bg-primary/10 text-primary hover:bg-primary/20"
      }`}
    >
      {n}
    </button>
  );
}

export default function HeroRun() {
  const [run, setRun] = useState(0);
  const [shown, setShown] = useState(0);
  const [cite, setCite] = useState<number | null>(null);

  // Replay resets `shown` in its click handler; the effect only ticks it on.
  useEffect(() => {
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    let n = 0;
    const t = setInterval(() => {
      n = still ? TOOLS.length + 1 : n + 1;
      setShown(n);
      if (n > TOOLS.length) clearInterval(t);
    }, still ? 0 : STEP_MS);
    return () => clearInterval(t);
  }, [run]);

  const done = shown > TOOLS.length;

  return (
    <div className="sb-rise" style={{ animationDelay: "300ms" }}>
      <figure className="relative overflow-hidden rounded-2xl border border-border bg-card shadow-[0_24px_60px_-32px_rgba(60,40,10,0.35)] dark:shadow-[0_24px_60px_-32px_rgba(0,0,0,0.8)]">
        <span className="absolute inset-x-0 top-0 h-0.5 bg-primary" aria-hidden="true" />
        {!done && (
          <span className="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
            <span className="cx-scan absolute inset-x-0 h-24 bg-gradient-to-b from-transparent via-primary/[0.07] to-transparent" />
          </span>
        )}
        <figcaption className="sr-only">
          A Crossread run on the demo workspace: seven tool calls, then an answer whose three sentences each cite a source.
        </figcaption>

        <div className="flex items-center justify-between gap-3 border-b border-border px-5 py-3.5">
          <span className="flex items-center gap-2 text-[13px] text-muted-foreground" aria-live="polite">
            <span className={`size-1.5 rounded-full ${done ? "bg-emerald-500" : "bg-primary"}`} />
            {done ? "Finished, 7 tool calls" : `Investigating, step ${Math.min(shown + 1, TOOLS.length)} of ${TOOLS.length}`}
          </span>
          <button
            type="button"
            onClick={() => {
              setShown(0);
              setCite(null);
              setRun((r) => r + 1);
            }}
            className="flex h-7 items-center gap-1.5 rounded-lg px-2 text-[12px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
          >
            <RotateCcw className="size-3.5" /> Replay
          </button>
        </div>

        <div className="p-5">
          <p className="max-w-[34ch] text-lg leading-snug">Why did the Atlas billing launch move from June to August?</p>

          <ol className="mt-4 space-y-1" key={run}>
            {TOOLS.map((s, i) => (
              <li
                key={s.tool + s.arg}
                className={`grid grid-cols-[20px_minmax(0,1fr)_auto] items-center gap-3 rounded-lg px-2 py-1.5 font-mono text-[12px] transition-[opacity,background-color] duration-300 ${
                  i < shown ? "opacity-100" : "opacity-0"
                } ${cite !== null && CITES[cite - 1].src === s.src ? "bg-primary/10" : ""}`}
              >
                <span className="nums text-muted-foreground">{i + 1}</span>
                <span className="truncate">{s.tool}</span>
                <span className="truncate text-right text-muted-foreground">{s.res}</span>
              </li>
            ))}
          </ol>
        </div>

        <div
          className={` relative z-10 m-3 rounded-xl border border-border bg-card p-4 text-[15px] leading-relaxed transition-opacity duration-500 lg:shadow-[0_16px_32px_-12px_rgba(0,0,0,0.25)] ${
            done ? "opacity-100" : "opacity-0"
          }`}
        >
          <p>
            The launch moved from 30 June to 14 August
            <Cite n={1} on={cite === 1} set={setCite} />. It waited on Nordwind’s v3 refunds sandbox, due 29 May
            <Cite n={2} on={cite === 2} set={setCite} />, which Ines Brandt delayed on 8 June
            <Cite n={3} on={cite === 3} set={setCite} />.
          </p>
          <ol className="mt-3 space-y-1 border-t border-border pt-3 text-[13px]">
            {CITES.map((c, i) => (
              <li
                key={c.title}
                className={`flex items-center gap-2.5 rounded-md px-1.5 py-1 transition-colors ${cite === i + 1 ? "bg-primary/10" : ""}`}
              >
                <span className="nums w-3 font-mono text-[11px] text-primary">{i + 1}</span>
                <span className="w-12 font-mono text-[11px] text-muted-foreground">{c.src}</span>
                <span className="truncate">{c.title}</span>
              </li>
            ))}
          </ol>
        </div>
      </figure>
    </div>
  );
}
