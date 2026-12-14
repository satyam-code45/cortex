import type { Metadata } from "next";
import { Suspense } from "react";

import { CrossreadMark } from "@/components/nav/Header";
import { ThemeToggle } from "@/components/ThemeToggle";
import Words from "@/components/Words";

import { SetPasswordForm } from "./set-password";

// Where the mailed link lands, for a new account and a forgotten password
// alike: choose a password, and you are signed in.

export const metadata: Metadata = { title: "Set your password · Crossread" };

export default function ResetPage() {
  return (
    <div className="paper relative isolate min-h-full bg-background">
      <div className="hero-paper absolute inset-0 -z-10" aria-hidden="true" />
      <header className="mx-auto flex h-16 max-w-7xl items-center justify-between px-4 sm:px-6 lg:px-8">
        <a href="/login" className="flex items-center gap-2.5 text-[15px] font-medium">
          <CrossreadMark />
          Crossread
        </a>
        <ThemeToggle />
      </header>

      <main id="main" className="flex justify-center px-4 pb-16 pt-[12vh]">
        <div className="w-full max-w-[400px]">
          <h1 className="text-[28px] leading-tight">
            <Words text="Set your password" onLoad />
          </h1>
          <p className="sb-rise mt-2 text-[15px] text-muted-foreground" style={{ animationDelay: "250ms" }}>
            Choose one, and you are signed in.
          </p>
          <div
            className="sb-rise mt-8 rounded-2xl border border-border bg-card p-6 shadow-[0_24px_48px_-24px_rgba(0,0,0,0.18)] sm:p-8 dark:shadow-none"
            style={{ animationDelay: "350ms" }}
          >
            <Suspense>
              <SetPasswordForm />
            </Suspense>
          </div>
        </div>
      </main>
    </div>
  );
}
