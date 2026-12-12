// The signed-out landing. Signed-out visitors are sent here (useAuth, api.ts)
// and the app header hides itself on this route.
//
// The investigation shown is the repo's own demo (docs/demo.md): the seeded
// Vantage Labs corpus and its "Atlas" launch. Nothing here is a real customer.

import type { Metadata } from "next";
import { Suspense } from "react";
import { ArrowRight, Plus } from "lucide-react";

import Approval from "@/components/landing/Approval";
import ArchStack from "@/components/landing/ArchStack";
import HeroField from "@/components/landing/HeroField";
import HeroRun from "@/components/landing/HeroRun";
import TraceField from "@/components/landing/TraceField";
import WatchRun from "@/components/landing/WatchRun";
import { CortexMark } from "@/components/nav/Header";
import { ThemeToggle } from "@/components/ThemeToggle";
import { buttonVariants } from "@/components/ui/button";
import Words from "@/components/Words";
import { googleLoginUrl } from "@/lib/api";

import { GoogleMark, LoginError, SessionLink, SignedOutOnly } from "./landing-client";
import "./landing.css";

export const metadata: Metadata = {
  title: "Cortex: answers from Jira, Notion and Gmail, with citations",
  description:
    "An agent that reads your tickets, docs and mail, cites every claim, and asks before it writes.",
};

const REPO = "https://github.com/satyam-code45/cortex";
const SETUP = `${REPO}/blob/main/docs/setup.md`;

// The README quickstart.
const QUICKSTART = [
  `git clone ${REPO}.git && cd cortex`,
  "cp .env.example .env",
  "docker compose up -d",
  "make migrate",
  "make gmail-auth",
  "make seed",
  "make dev",
  "make web",
  "make index",
];

// A command name after the prompt or "&&" in the foreground, its arguments
// muted, so the commands read down the left edge.
function Shell({ line }: { line: string }) {
  let cmd = true;
  return line.split(" ").map((word, i) => {
    const cls = word === "&&" ? "text-muted-foreground" : cmd ? "text-foreground" : /^-|[./:]/.test(word) ? "text-primary" : "text-muted-foreground";
    cmd = word === "&&";
    return (
      <span key={i} className={cls}>
        {i > 0 && " "}
        {word}
      </span>
    );
  });
}

const START = [
  { h: "Sign in", p: "With Google, or an email and a password." },
  { h: "Add your OpenAI key", p: "Stored encrypted; only the last four characters come back." },
  { h: "Choose what it reads", p: "The demo workspace, or your own Jira, Notion and Gmail." },
  { h: "Ask, and watch it work", p: "The trace shows every tool call as it happens." },
];

const TOOLS = [
  { src: "Jira", read: ["jira_search_issues", "jira_get_issue", "jira_get_comments", "jira_get_issue_history", "jira_list_projects"], write: ["jira_create_issue", "jira_add_comment", "jira_update_issue", "jira_transition_issue"] },
  { src: "Notion", read: ["notion_search", "notion_get_page"], write: ["notion_create_page", "notion_append_to_page"] },
  { src: "Gmail", read: ["gmail_search", "gmail_get_message"], write: ["gmail_send_email", "gmail_create_draft"] },
  { src: "Knowledge base", read: ["search_knowledge_base"], write: [] },
];

const FAQ = [
  { q: "Whose key does it use?", a: "Yours, and so is the spend." },
  { q: "Can it write without asking?", a: "No. Every write waits for a person." },
  { q: "What can I try it on?", a: "A read-only demo: a made-up company mid-launch." },
  { q: "Which model does it run?", a: "gpt-4o by default, on your key." },
];

const delay = (ms: number) => ({ "--delay": `${ms}ms` }) as React.CSSProperties;
const section = "scroll-mt-16 border-t border-border px-4 py-24 sm:px-6 lg:px-8";
const h2 = "text-3xl leading-tight sm:text-4xl";

export default function LoginPage() {
  const login = googleLoginUrl();
  return (
    <div className="paper min-h-full bg-background text-foreground">
      <a className="skip-link" href="#main">Skip to content</a>

      <header className="px-4 sm:px-6 lg:px-8 sticky top-0 z-40 border-b border-border bg-background/80 backdrop-blur">
        <nav className="mx-auto flex h-14 max-w-7xl items-center gap-6" aria-label="Main">
          <a href="#main" className="flex items-center gap-2.5" aria-label="Cortex, back to top">
            <CortexMark />
            <span className="text-[15px] font-medium">Cortex</span>
          </a>
          <ul className="hidden items-center gap-1 text-sm text-muted-foreground md:flex">
            {[["#start", "Get started"], ["#trace", "How it works"], ["#approvals", "Approvals"], ["#questions", "Questions"]].map(([href, label]) => (
              <li key={href}>
                <a href={href} className="rounded-lg px-3 py-1.5 transition-colors hover:bg-accent/60 hover:text-foreground">{label}</a>
              </li>
            ))}
          </ul>
          <div className="ml-auto flex items-center gap-1.5">
            <ThemeToggle />
            <SessionLink className={buttonVariants({ size: "sm" })}>Sign in</SessionLink>
          </div>
        </nav>
      </header>

      <main id="main">
        <section className="relative isolate px-4 pb-24 pt-16 sm:px-6 lg:px-8 lg:pt-20">
          <HeroField />
          <div className="mx-auto grid grid-cols-[minmax(0,1fr)] max-w-7xl items-center gap-12 lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
            <div>
              <h1 className="text-[40px] leading-[1.05] tracking-[-0.03em] sm:text-6xl">
                <Words text="One question, traced across Jira, Notion and Gmail" onLoad variant="assemble" marks={{ Jira: "#2684FF", Notion: "var(--foreground)", Gmail: "#EA4335" }} />
              </h1>
              <p className="sb-rise mt-6 max-w-[34rem] text-lg leading-[1.6] text-muted-foreground" style={{ animationDelay: "450ms" }}>
                An agent that reads your tickets, docs and mail, cites every claim, and asks before it writes.
              </p>
              <div className="sb-rise mt-8 flex flex-wrap gap-3" style={{ animationDelay: "600ms" }}>
                <SessionLink className={buttonVariants({ size: "lg" })} openLabel={<>Open Cortex<ArrowRight className="size-4" /></>}>
                  Get started
                  <ArrowRight className="size-4" />
                </SessionLink>
                <a href="#trace" className={buttonVariants({ size: "lg", variant: "outline" })}>
                  Watch a run
                </a>
              </div>
              <p className="sb-rise mt-4 text-sm text-muted-foreground" style={{ animationDelay: "700ms" }}>
                Bring your own OpenAI key.
              </p>
              <Suspense>
                <LoginError />
              </Suspense>
            </div>
            <HeroRun />
          </div>
        </section>

        <section className={section} aria-labelledby="flow-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="flow-h" className={h2}><Words text="Three sources, one answer" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>
              A question fans out to the tools that can answer it, through one agent loop, and comes back as a single reply with a citation for every claim.
            </p>
            <div className="mt-12 rounded-3xl border border-border bg-card/60 px-4 py-6 sm:px-8 sm:py-8" data-reveal style={delay(200)}>
              <TraceField />
            </div>
          </div>
        </section>

        <section className={section} id="start" aria-labelledby="start-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="start-h" className={h2}><Words text="Four steps to your first answer" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>An account and an OpenAI key. Nothing to install.</p>
            <ol data-reveal-children className="mt-12 grid grid-cols-[minmax(0,1fr)] gap-4 sm:grid-cols-2 lg:grid-cols-4">
              {START.map((s, i) => (
                <li key={s.h} className="rounded-2xl border border-border bg-card p-5">
                  <span className="nums font-mono text-sm text-primary">{String(i + 1).padStart(2, "0")}</span>
                  <h3 className="mt-6 text-lg tracking-normal">{s.h}</h3>
                  <p className="mt-1.5 leading-relaxed text-muted-foreground">{s.p}</p>
                </li>
              ))}
            </ol>
          </div>
        </section>

        <section className={section} id="trace" aria-labelledby="trace-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="trace-h" className={h2}><Words text="Jira, then Notion, then the email" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>A run on the demo workspace, every tool call in order. Pick a stage to see its calls.</p>
            <div className="mt-12" data-reveal style={delay(250)}>
              <WatchRun />
            </div>
          </div>
        </section>

        <section className={section} id="approvals" aria-labelledby="approvals-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="approvals-h" className={h2}><Words text="It asks before it writes" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>
              A proposed email, issue or page pauses the run until you approve, edit or decline it. Try it.
            </p>
            <div className="mt-12" data-reveal style={delay(250)}>
              <Approval />
            </div>
          </div>
        </section>

        <section className={section} aria-labelledby="tools-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="tools-h" className={h2}><Words text="Ten tools to read, seven to act" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>Reads run on their own. Writes wait for you.</p>
            <div className="mt-12 overflow-x-auto rounded-2xl border border-border bg-card" data-reveal style={delay(250)}>
              <table className="w-full min-w-[640px] text-left text-sm">
                <thead className="text-muted-foreground">
                  <tr className="border-b border-border">
                    <th scope="col" className="px-5 py-3.5 font-normal">Source</th>
                    <th scope="col" className="px-5 py-3.5 font-normal">Reads on its own</th>
                    <th scope="col" className="px-5 py-3.5 font-normal">Writes, once you approve</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {TOOLS.map((t) => (
                    <tr key={t.src} className="align-top transition-colors hover:bg-accent/50">
                      <th scope="row" className="px-5 py-4 font-medium">{t.src}</th>
                      <td className="px-5 py-4">
                        <span className="flex flex-wrap gap-1.5">
                          {t.read.map((n) => <code key={n} className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[12px]">{n}</code>)}
                        </span>
                      </td>
                      <td className="px-5 py-4">
                        {t.write.length ? (
                          <span className="flex flex-wrap gap-1.5">
                            {t.write.map((n) => <code key={n} className="rounded-md bg-primary/10 px-1.5 py-0.5 font-mono text-[12px] text-primary">{n}</code>)}
                          </span>
                        ) : (
                          <span className="text-muted-foreground">Nothing</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </section>

        <section className={section} aria-labelledby="arch-h">
          <div className="mx-auto max-w-7xl">
            <h2 id="arch-h" className={h2}><Words text="One Go binary, one Postgres, no agent framework" /></h2>
            <p className="mt-4 max-w-xl text-muted-foreground" data-reveal>Three pieces between your question and its answer, in the order it travels through them.</p>
            <div className="mt-10" data-reveal style={delay(250)}>
              <ArchStack />
            </div>
            <a href={REPO} className={`${buttonVariants({ variant: "outline" })} mt-2`} data-reveal>
              Read the source <ArrowRight className="size-4" />
            </a>
          </div>
        </section>

        <section className={section} id="questions" aria-labelledby="q-h">
          <div className="mx-auto grid grid-cols-[minmax(0,1fr)] max-w-7xl gap-12 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
            <h2 id="q-h" className={h2}><Words text="Whose key, whose data, who approves" /></h2>
            <div data-reveal-children className="divide-y divide-border border-y border-border">
              {FAQ.map((f) => (
                <details key={f.q} className="lp-faq group">
                  <summary className="flex cursor-pointer list-none items-center justify-between gap-4 py-5 text-lg transition-colors hover:text-primary">
                    {f.q}
                    <Plus className="size-4 shrink-0 text-muted-foreground" />
                  </summary>
                  <p className="pb-5 text-muted-foreground">{f.a}</p>
                </details>
              ))}
            </div>
          </div>
        </section>

        <section className={section} id="signin" aria-labelledby="run-h">
          <div className="mx-auto grid grid-cols-[minmax(0,1fr)] max-w-7xl items-start gap-8 lg:grid-cols-2">
            <div className="rounded-3xl border border-border bg-card p-6 sm:p-10">
              <h2 id="run-h" className={h2}><Words text="Ask it about your own project" /></h2>
              <p className="mt-4 text-muted-foreground" data-reveal>Sign in, add your OpenAI key, connect your tools.</p>
              <div className="mt-8 flex max-w-sm flex-col gap-3" data-reveal style={delay(250)}>
                <SessionLink className={`${buttonVariants({ size: "lg" })} w-full`} openLabel={<>Open Cortex<ArrowRight className="size-4" /></>}>
                  Create an account or sign in
                  <ArrowRight className="size-4" />
                </SessionLink>
                <SignedOutOnly>
                  <a href={login} className={`${buttonVariants({ size: "lg", variant: "outline" })} w-full`}>
                    <GoogleMark />
                    Continue with Google
                  </a>
                </SignedOutOnly>
                <p className="mt-2 text-sm text-muted-foreground">Email and password, or Google. Your key, your data.</p>
              </div>
            </div>

            <figure className="overflow-hidden rounded-3xl border border-border bg-card" data-reveal style={delay(200)}>
              <div className="flex items-center gap-3 border-b border-border px-5 py-3.5">
                <span className="font-mono text-[13px] text-muted-foreground" aria-hidden="true">$_</span>
                <span className="text-[13px] text-muted-foreground">Or run it yourself, in fifteen minutes</span>
              </div>
              <pre className="overflow-x-auto p-5 font-mono text-[13px] leading-7">
                <code>
                  {QUICKSTART.map((line) => (
                    <span className="block" key={line}>
                      <span className="text-muted-foreground" aria-hidden="true">$ </span>
                      <Shell line={line} />
                    </span>
                  ))}
                  <span className="block" aria-hidden="true">
                    <span className="text-muted-foreground">$ </span>
                    <span className="lp-caret inline-block h-4 w-2 translate-y-0.5 bg-primary" />
                  </span>
                </code>
              </pre>
              <figcaption className="border-t border-border px-5 py-3.5 text-[13px] text-muted-foreground">
                Every key, step by step:{" "}
                <a href={SETUP} className="text-foreground underline underline-offset-4 hover:text-primary">docs/setup.md</a>
              </figcaption>
            </figure>
          </div>
        </section>
      </main>

      <footer className="border-t border-border px-4 pb-10 pt-24 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-7xl">
          <p className="max-w-3xl text-3xl leading-tight tracking-[-0.02em] sm:text-5xl">
            <Words text="The reason a date moved is already written down somewhere." />
          </p>
          <div className="mt-16 flex flex-col justify-between gap-6 border-t border-border pt-8 text-sm text-muted-foreground sm:flex-row sm:items-center">
            <div className="flex items-center gap-2.5 text-[15px] font-medium text-foreground">
              <CortexMark />
              Cortex
            </div>
            <nav className="flex flex-wrap gap-6" aria-label="Footer">
              <a href={REPO} className="transition-colors hover:text-foreground">Source on GitHub</a>
              <a href="/guide" className="transition-colors hover:text-foreground">Setup guide</a>
              <a href="/privacy" className="transition-colors hover:text-foreground">Privacy</a>
              <a href="/terms" className="transition-colors hover:text-foreground">Terms</a>
              <SessionLink className="transition-colors hover:text-foreground">Sign in</SessionLink>
            </nav>
            <p>
              Built by{" "}
              <a href="https://satyam-phi.vercel.app/" className="text-foreground underline underline-offset-4 hover:text-primary">Satyam</a>.
            </p>
          </div>
        </div>
      </footer>
    </div>
  );
}

// Google's "G" in its own colours: a brand mark, so they are not tokens.
