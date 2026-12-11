// One run of Cortex as a loop: each source lights up as its signal leaves,
// the agent loop pulses when they arrive, and the answer writes itself line
// by line, each line cited in the colour of the source it came from. Every
// part runs on one 7s cycle (globals.css, "Trace field"), so they stay in step.
// Horizontal from sm up, vertical on phones. Decorative: the section says it.
import { BRAND, BrandPaths, type Brand } from "@/components/BrandIcons";

const SOURCES: { name: string; key: Brand; tool: string }[] = [
  { name: "Jira", key: "jira", tool: "jira_search_issues" },
  { name: "Notion", key: "notion", tool: "notion_get_page" },
  { name: "Gmail", key: "gmail", tool: "gmail_get_message" },
];
// The demo workspace's facts (docs/demo.md): launch 30 June → 14 August.
const LINES: { text: string; src: Brand }[] = [
  { text: "Launch moved to 14 August", src: "jira" },
  { text: "Nordwind’s sandbox, due 29 May", src: "notion" },
  { text: "Ines flagged it by email, 8 June", src: "gmail" },
];
const CROSS = [90, 210, 330];
const HUB = 560;
const ANSWER = 690;

const Mark = ({ k, cx, cy, size }: { k: Brand; cx: number; cy: number; size: number }) => (
  <svg x={cx - size / 2} y={cy - size / 2} width={size} height={size} viewBox={BRAND[k].viewBox}>
    <BrandPaths name={k} />
  </svg>
);

// A dot with a short comet tail behind it, travelling along `d`.
const Signal = ({ d, color, delay, late = false }: { d: string; color: string; delay: number; late?: boolean }) => (
  <g className={late ? "cx-late" : undefined}>
    <path d={d} pathLength={1} className="cx-tail" stroke={color} strokeWidth="4" strokeLinecap="round" style={{ animationDelay: `${delay}s` }} />
    <path d={d} pathLength={1} className="cx-dot" stroke={color} strokeWidth="9" strokeLinecap="round" style={{ animationDelay: `${delay}s` }} />
  </g>
);

function Field({ vertical }: { vertical: boolean }) {
  const P = (main: number, cross: number) => (vertical ? `${cross} ${main}` : `${main} ${cross}`);
  const L = vertical ? 76 : 210;
  const C = vertical ? 116 : 68;
  const m0 = 20;
  const box = (main: number, cross: number, len: number, wid: number) =>
    vertical ? { x: cross - wid / 2, y: main, width: wid, height: len } : { x: main, y: cross - wid / 2, width: len, height: wid };
  const a = vertical ? box(ANSWER + 60, 210, 210, 380) : box(ANSWER, 210, 300, 214);
  const hub = vertical ? { x: 210, y: HUB } : { x: HUB, y: 210 };
  const hubPath = `M ${P(HUB + 30, 210)} L ${P(vertical ? ANSWER + 60 : ANSWER, 210)}`;

  return (
    <svg viewBox={vertical ? "0 0 420 980" : "0 0 1000 420"} fill="none" className="cx-field h-auto w-full" aria-hidden="true">
      {SOURCES.map((s, i) => {
        const c = CROSS[i];
        const d = `M ${P(m0 + L, c)} C ${P(m0 + L + 140, c)}, ${P(HUB - 140, 210)}, ${P(HUB - 30, 210)}`;
        const r = box(m0, c, L, C);
        return (
          <g key={s.name}>
            <path d={d} stroke="currentColor" strokeOpacity="0.12" strokeWidth="1.5" />
            <Signal d={d} color={BRAND[s.key].color} delay={i * 0.35} />
            <rect {...r} rx="14" fill="var(--card)" stroke="currentColor" strokeOpacity="0.14" />
            <rect {...r} rx="14" className="cx-flash" stroke={BRAND[s.key].color} strokeWidth="1.5" style={{ animationDelay: `${i * 0.35}s` }} />
            {vertical ? (
              <>
                <Mark k={s.key} cx={c - 30} cy={m0 + 28} size={14} />
                <text x={c - 18} y={m0 + 33} fontSize="16" fill="currentColor">{s.name}</text>
                <text x={c} y={m0 + 56} textAnchor="middle" fontSize="10" fill="currentColor" fillOpacity="0.55" fontFamily="var(--font-geist-mono)">{s.tool.split("_").slice(1).join("_")}</text>
              </>
            ) : (
              <>
                <Mark k={s.key} cx={m0 + 30} cy={c - 10} size={18} />
                <text x={m0 + 48} y={c - 4} fontSize="17" fill="currentColor">{s.name}</text>
                <text x={m0 + 21} y={c + 20} fontSize="12" fill="currentColor" fillOpacity="0.55" fontFamily="var(--font-geist-mono)">{s.tool}</text>
              </>
            )}
          </g>
        );
      })}

      {/* the agent loop */}
      <path d={hubPath} stroke="currentColor" strokeOpacity="0.12" strokeWidth="1.5" />
      {SOURCES.map((s, i) => (
        <Signal key={s.key} d={hubPath} color={BRAND[s.key].color} delay={i * 0.25} late />
      ))}
      <circle cx={hub.x} cy={hub.y} r="30" fill="var(--primary)" className="cx-pulse" />
      <circle cx={hub.x} cy={hub.y} r="30" fill="var(--card)" stroke="var(--primary)" strokeWidth="1.5" />
      <circle cx={hub.x} cy={hub.y} r="40" stroke="var(--primary)" strokeOpacity="0.45" strokeDasharray="3 7" className="cx-spin" />
      <circle cx={hub.x} cy={hub.y} r="9" fill="var(--primary)" className="cx-core" />
      <text x={vertical ? hub.x + 56 : hub.x} y={vertical ? hub.y + 5 : hub.y + 66} textAnchor={vertical ? "start" : "middle"} fontSize="13" fill="currentColor" fillOpacity="0.6" fontFamily="var(--font-geist-mono)">
        agent loop
      </text>

      {/* the answer, written line by line */}
      <rect {...a} rx="18" fill="var(--card)" stroke="var(--primary)" strokeOpacity="0.45" />
      <rect {...a} rx="18" className="cx-flash cx-flash-late" stroke="var(--primary)" strokeWidth="1.5" />
      <text x={a.x + 22} y={a.y + 36} fontSize="17" fill="currentColor">Answer</text>
      <text x={a.x + 22} y={a.y + 58} fontSize="12" fill="currentColor" fillOpacity="0.5">Why did the Atlas launch move?</text>
      {LINES.map((l, k) => {
        const y = a.y + 92 + k * 36;
        return (
          <g key={l.src} className={`cx-line cx-line-${k + 1}`}>
            <rect x={a.x + 22} y={y - 15} width="22" height="22" rx="6" fill={BRAND[l.src].color} fillOpacity="0.16" stroke={BRAND[l.src].color} strokeOpacity="0.55" />
            <text x={a.x + 33} y={y + 1} textAnchor="middle" fontSize="11" fill={BRAND[l.src].color} fontFamily="var(--font-geist-mono)">{k + 1}</text>
            <text x={a.x + 54} y={y + 1} fontSize="13.5" fill="currentColor">{l.text}</text>
          </g>
        );
      })}
    </svg>
  );
}

export default function TraceField() {
  return (
    <>
      <div className="mx-auto max-w-sm text-foreground sm:hidden">
        <Field vertical />
      </div>
      <div className="hidden text-foreground sm:block">
        <Field vertical={false} />
      </div>
    </>
  );
}
