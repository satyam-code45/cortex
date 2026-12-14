// The sign-in page: every way in on one card, beside a short reminder of what
// Crossread does. Under /login so the app header and the auth redirect leave it alone.
import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import { Check } from "lucide-react";

import HeroField from "@/components/landing/HeroField";
import { CrossreadMark } from "@/components/nav/Header";
import { ThemeToggle } from "@/components/ThemeToggle";
import Words from "@/components/Words";
import { googleLoginUrl } from "@/lib/api";

import { LoginError, SignInPanel } from "../landing-client";

export const metadata: Metadata = { title: "Sign in to Crossread" };

const POINTS = [
  "Answers from Jira, Notion and Gmail, every claim cited",
  "Every tool call visible in a live trace",
  "Nothing is written without your approval",
  "Runs on your own OpenAI key",
];

export default function SignInPage() {
  return (
    <div className="grid min-h-dvh grid-cols-[minmax(0,1fr)] bg-background lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
      <aside className="relative isolate hidden flex-col justify-between border-r border-border bg-card p-10 lg:flex">
        <HeroField focus="60% 100%" />
        <Link href="/login" className="flex items-center gap-2.5" aria-label="Crossread home">
          <CrossreadMark />
          <span className="text-[15px] font-medium">Crossread</span>
        </Link>
        <div>
          <p className="text-3xl leading-tight tracking-[-0.02em]">
            <Words onLoad variant="assemble" text="The reason a date moved is already written down somewhere." />
          </p>
          <ul className="mt-10 space-y-3">
            {POINTS.map((p, i) => (
              <li key={p} className="sb-rise flex items-start gap-3 text-[15px] text-muted-foreground" style={{ animationDelay: `${500 + i * 90}ms` }}>
                <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary">
                  <Check className="size-3" strokeWidth={2.5} />
                </span>
                {p}
              </li>
            ))}
          </ul>
        </div>
        <p className="text-sm text-muted-foreground">Built by Satyam.</p>
      </aside>

      <main className="flex flex-col px-4 py-6 sm:px-8">
        <div className="flex items-center justify-between">
          <Link href="/login" className="flex items-center gap-2.5 lg:invisible" aria-label="Crossread home">
            <CrossreadMark />
            <span className="text-[15px] font-medium">Crossread</span>
          </Link>
          <div className="flex items-center gap-2">
            <Link href="/login" className="text-sm text-muted-foreground transition-colors hover:text-foreground">
              Back to home
            </Link>
            <ThemeToggle />
          </div>
        </div>

        <div className="flex flex-1 items-center justify-center py-10">
          <div className="w-full max-w-sm">
            <h1 className="text-[28px] leading-tight">
              <Words onLoad text="Welcome to Crossread" />
            </h1>
            <p className="sb-rise mt-2 text-[15px] text-muted-foreground" style={{ animationDelay: "250ms" }}>
              Sign in, or create an account in a minute.
            </p>
            <Suspense>
              <LoginError />
            </Suspense>
            <div className="sb-rise mt-8" style={{ animationDelay: "350ms" }}>
              <SignInPanel googleUrl={googleLoginUrl()} />
            </div>
            <p className="sb-fade mt-8 border-t border-border pt-6 text-sm leading-relaxed text-muted-foreground" style={{ animationDelay: "600ms" }}>
              No Jira or Notion to connect yet? After signing in, switch on the read-only demo workspace from Connections.
            </p>
            <p className="sb-fade mt-4 text-xs leading-relaxed text-muted-foreground" style={{ animationDelay: "650ms" }}>
              By continuing you agree to the{" "}
              <Link href="/terms" className="text-foreground underline underline-offset-4 hover:text-primary">Terms</Link> and{" "}
              <Link href="/privacy" className="text-foreground underline underline-offset-4 hover:text-primary">Privacy Policy</Link>.
              New here? Read the <Link href="/guide" className="text-foreground underline underline-offset-4 hover:text-primary">setup guide</Link>.
            </p>
          </div>
        </div>
      </main>
    </div>
  );
}
