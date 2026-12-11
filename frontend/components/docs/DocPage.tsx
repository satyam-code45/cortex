// The shell for the public reading pages (guide, privacy, terms): the landing
// header, a narrow column of prose, an optional table of contents, and a
// footer that links the three together. Server-rendered; nothing here needs a
// session.

import Link from "next/link";

import { SessionLink } from "@/app/login/landing-client";
import { CortexMark } from "@/components/nav/Header";
import { ThemeToggle } from "@/components/ThemeToggle";
import { buttonVariants } from "@/components/ui/button";

export const REPO = "https://github.com/satyam-code45/cortex";
export const CONTACT_URL = `${REPO}/issues`;

export function DocPage({
  title,
  intro,
  updated,
  toc,
  children,
}: {
  title: string;
  intro: React.ReactNode;
  updated?: string;
  toc?: [id: string, label: string][];
  children: React.ReactNode;
}) {
  return (
    <div className="paper min-h-full bg-background text-foreground">
      <header className="sticky top-0 z-40 border-b border-border bg-background/80 px-4 backdrop-blur sm:px-6 lg:px-8">
        <nav className="mx-auto flex h-14 max-w-5xl items-center gap-6" aria-label="Main">
          <Link href="/login" className="flex items-center gap-2.5" aria-label="Cortex home">
            <CortexMark />
            <span className="text-[15px] font-medium">Cortex</span>
          </Link>
          <ul className="hidden items-center gap-1 text-sm text-muted-foreground sm:flex">
            {[
              ["/guide", "Guide"],
              ["/privacy", "Privacy"],
              ["/terms", "Terms"],
            ].map(([href, label]) => (
              <li key={href}>
                <Link href={href} className="rounded-lg px-3 py-1.5 transition-colors hover:bg-accent/60 hover:text-foreground">
                  {label}
                </Link>
              </li>
            ))}
          </ul>
          <div className="ml-auto flex items-center gap-1.5">
            <ThemeToggle />
            <SessionLink className={buttonVariants({ size: "sm" })}>Sign in</SessionLink>
          </div>
        </nav>
      </header>

      <main id="main" className="px-4 pb-24 pt-14 sm:px-6 lg:px-8">
        <div className="mx-auto grid max-w-5xl gap-12 lg:grid-cols-[minmax(0,1fr)_14rem]">
          <article className="min-w-0 max-w-[44rem]">
            <h1 className="text-4xl leading-tight tracking-[-0.02em] sm:text-5xl">{title}</h1>
            <div className="mt-5 text-lg leading-relaxed text-muted-foreground">{intro}</div>
            {updated && <p className="mt-4 text-sm text-muted-foreground">Last updated {updated}</p>}
            <div className="mt-12 flex flex-col gap-12">{children}</div>
          </article>
          {toc && (
            <aside className="hidden lg:block">
              <nav className="sticky top-24 text-sm" aria-label="On this page">
                <p className="mb-3 font-medium">On this page</p>
                <ul className="flex flex-col gap-2 border-l border-border">
                  {toc.map(([id, label]) => (
                    <li key={id}>
                      <a href={`#${id}`} className="-ml-px block border-l border-transparent pl-4 text-muted-foreground transition-colors hover:border-foreground hover:text-foreground">
                        {label}
                      </a>
                    </li>
                  ))}
                </ul>
              </nav>
            </aside>
          )}
        </div>
      </main>

      <footer className="border-t border-border px-4 py-8 sm:px-6 lg:px-8">
        <div className="mx-auto flex max-w-5xl flex-col justify-between gap-4 text-sm text-muted-foreground sm:flex-row sm:items-center">
          <div className="flex items-center gap-2.5 text-foreground">
            <CortexMark />
            Cortex
          </div>
          <nav className="flex flex-wrap gap-6" aria-label="Footer">
            <Link href="/guide" className="transition-colors hover:text-foreground">Guide</Link>
            <Link href="/privacy" className="transition-colors hover:text-foreground">Privacy</Link>
            <Link href="/terms" className="transition-colors hover:text-foreground">Terms</Link>
            <a href={REPO} className="transition-colors hover:text-foreground">Source on GitHub</a>
          </nav>
        </div>
      </footer>
    </div>
  );
}

// Section is one titled block of a reading page, linkable by id.
export function Section({ id, title, children }: { id: string; title: string; children: React.ReactNode }) {
  return (
    <section id={id} className="scroll-mt-20">
      <h2 className="text-2xl leading-tight tracking-[-0.01em]">{title}</h2>
      <div className="mt-4 flex flex-col gap-4 leading-relaxed text-muted-foreground [&_a]:text-foreground [&_a]:underline [&_a]:underline-offset-4 [&_a:hover]:text-primary [&_strong]:font-medium [&_strong]:text-foreground">
        {children}
      </div>
    </section>
  );
}

export function List({ children }: { children: React.ReactNode }) {
  return <ul className="ml-5 flex list-disc flex-col gap-2 marker:text-muted-foreground/60">{children}</ul>;
}

export function Steps({ children }: { children: React.ReactNode }) {
  return <ol className="ml-5 flex list-decimal flex-col gap-2 marker:text-muted-foreground">{children}</ol>;
}

// Note is a callout for the one thing in a section people tend to miss.
export function Note({ children }: { children: React.ReactNode }) {
  return <p className="rounded-xl border border-border bg-card px-4 py-3 text-sm text-foreground">{children}</p>;
}

export function H3({ children }: { children: React.ReactNode }) {
  return <h3 className="mt-2 text-base font-medium text-foreground">{children}</h3>;
}
