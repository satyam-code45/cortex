import { ArrowRight, Cpu, Database, PanelsTopLeft } from "lucide-react";

// Crossread's whole architecture: three pieces, left to right in the order a
// question travels through them.
const LAYERS = [
  { name: "Next.js", icon: PanelsTopLeft, detail: "The chat, the live trace and the approval queue.", parts: ["chat", "trace", "approvals"] },
  { name: "Go binary", icon: Cpu, detail: "The API, the queue workers and the agent loop. No agent framework.", parts: ["api", "workers", "agent loop"] },
  { name: "Postgres", icon: Database, detail: "Rows, vectors and the job queue, in one database.", parts: ["rows", "pgvector", "river queue"] },
];

export default function ArchStack() {
  return (
    <ol data-reveal-children className="grid grid-cols-[minmax(0,1fr)] gap-3 lg:grid-cols-3 lg:gap-0">
      {LAYERS.map((l, i) => (
        <li key={l.name} className="flex items-stretch">
          <div className="group flex-1 rounded-2xl border border-border bg-card p-6 transition-[border-color,transform] duration-300 hover:-translate-y-0.5 hover:border-primary/40">
            <div className="flex items-center justify-between">
              <span className="flex size-10 items-center justify-center rounded-xl bg-accent transition-colors group-hover:bg-primary/10">
                <l.icon className="size-[18px] text-muted-foreground transition-colors group-hover:text-primary" strokeWidth={1.75} />
              </span>
              <span className="nums font-mono text-xs text-muted-foreground">0{i + 1}</span>
            </div>
            <h3 className="mt-5 text-lg font-medium tracking-normal">{l.name}</h3>
            <p className="mt-1.5 text-[15px] leading-relaxed text-muted-foreground">{l.detail}</p>
            <ul className="mt-5 flex flex-wrap gap-1.5">
              {l.parts.map((p) => (
                <li key={p} className="rounded-md bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground">{p}</li>
              ))}
            </ul>
          </div>
          {i < LAYERS.length - 1 && (
            <span className="hidden w-10 shrink-0 items-center justify-center lg:flex" aria-hidden="true">
              <ArrowRight className="size-4 text-muted-foreground/60" />
            </span>
          )}
        </li>
      ))}
    </ol>
  );
}
