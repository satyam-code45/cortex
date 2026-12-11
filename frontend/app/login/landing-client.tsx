"use client";

// The client parts of the signed-out landing: the sign-in error and the email
// form. Everything else on the page is static and renders on the server.

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { type FormEvent, useEffect, useState } from "react";

import { useAuthContext } from "@/components/nav/AppShell";

import { Button, buttonVariants } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ApiRequestError, passwordLogin, requestPasswordLink } from "@/lib/api";

// The callback error param comes back here (?error=not_allowed,
// ?error=access_denied, ...) so a refused sign-in explains itself instead of
// silently bouncing. Known codes get a sentence; anything else is shown as-is.
const errorMessages: Record<string, string> = {
  not_allowed:
    "This Cortex instance restricts sign-in to an allowlist, and this address is not on it.",
  access_denied: "Sign-in was cancelled on Google’s consent screen.",
};

export function LoginError() {
  const code = useSearchParams().get("error");
  if (!code) return null;
  return (
    <p className="mt-4 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive" role="alert">
      {errorMessages[code] ?? `Sign-in failed: ${code}`}
    </p>
  );
}

// Email sign-in, beside Google. Two modes: a password, or "email me a link",
// which is both sign-up and forgotten password: the link sets the password.
type Mode = "signin" | "create" | "forgot";

// Every way into Cortex on one card: Google, an email and password, a new
// account (a mailed link sets its password) and a forgotten password (the same
// link). The server answers the link request the same way for any address.
// SessionLink is a landing-page call to action that knows whether you are
// signed in: signed out it goes to sign-in with the given label; signed in it
// says "Open Cortex" and goes to the app. The landing stays readable either
// way, which is the point: a signed-in user can come back to it on purpose.
export function SessionLink({ className, children, openLabel = "Open Cortex" }: { className?: string; children: React.ReactNode; openLabel?: React.ReactNode }) {
  const { me } = useAuthContext();
  return me ? (
    <Link href="/" className={className}>{openLabel}</Link>
  ) : (
    <Link href="/login/sign-in" className={className}>{children}</Link>
  );
}

// SignedOutOnly hides what only makes sense before signing in, such as a
// second "Continue with Google" button.
export function SignedOutOnly({ children }: { children: React.ReactNode }) {
  const { me } = useAuthContext();
  return me ? null : <>{children}</>;
}

export function SignInPanel({ googleUrl }: { googleUrl: string }) {
  const { me } = useAuthContext();
  // Already signed in: the sign-in form has nothing to do, so go to the app.
  useEffect(() => {
    if (me) window.location.replace("/");
  }, [me]);
  const [mode, setMode] = useState<Mode>("signin");
  const [email, setEmail] = useState("");
  const [password, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [sentTo, setSentTo] = useState<string | null>(null);

  const go = (m: Mode) => {
    setMode(m);
    setError(null);
    setSentTo(null);
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      if (mode === "signin") {
        await passwordLogin(email, password);
        window.location.assign("/");
        return;
      }
      await requestPasswordLink(email);
      setSentTo(email.trim());
    } catch (err) {
      const msg = err instanceof ApiRequestError ? err.message : "could not reach Cortex";
      setError(errorMessages[msg] ?? msg);
    }
    setBusy(false);
  };

  return (
    <div>
      {mode !== "forgot" && (
        <div role="tablist" aria-label="Account" className="grid grid-cols-2 gap-1 rounded-xl bg-muted p-1">
          {(["signin", "create"] as const).map((m) => (
            <button
              key={m}
              type="button"
              role="tab"
              aria-selected={mode === m}
              onClick={() => go(m)}
              className={`h-9 rounded-lg text-sm transition-[background-color,color,box-shadow] ${mode === m ? "bg-card text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`}
            >
              {m === "signin" ? "Sign in" : "Create account"}
            </button>
          ))}
        </div>
      )}

      {mode === "forgot" && (
        <div>
          <button type="button" onClick={() => go("signin")} className="text-sm text-muted-foreground transition-colors hover:text-foreground">
            ← Back to sign in
          </button>
          <h2 className="mt-4 text-lg font-medium tracking-normal">Reset your password</h2>
          <p className="mt-1 text-sm text-muted-foreground">We will email a link that sets a new one and signs you in.</p>
        </div>
      )}

      {mode !== "forgot" && (
        <>
          <a href={googleUrl} className={`${buttonVariants({ variant: "outline", size: "lg" })} mt-6 w-full`}>
            <GoogleMark />
            Continue with Google
          </a>
          <p className="my-5 flex items-center gap-3 text-xs text-muted-foreground">
            <span className="h-px flex-1 bg-border" /> or with email <span className="h-px flex-1 bg-border" />
          </p>
        </>
      )}

      {sentTo ? (
        <div className="sb-rise mt-6 rounded-xl border border-border bg-background px-4 py-4 text-sm leading-relaxed" role="status">
          <p className="font-medium">Check {sentTo}</p>
          <p className="mt-1 text-muted-foreground">
            {mode === "create" ? "The link sets your password and creates your account." : "The link sets a new password and signs you in."} It works once, for an hour.
          </p>
          <button type="button" onClick={() => setSentTo(null)} className="mt-3 text-sm text-foreground underline underline-offset-4">
            Use a different address
          </button>
        </div>
      ) : (
        <form className={`space-y-4 ${mode === "forgot" ? "mt-6" : ""}`} onSubmit={submit} aria-label={mode === "signin" ? "Sign in with email" : mode === "create" ? "Create an account" : "Reset password"}>
          <label className="block space-y-1.5 text-sm">
            <span>Email</span>
            <Input type="email" required autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="you@company.com" />
          </label>
          {mode === "signin" && (
            <label className="block space-y-1.5 text-sm">
              <span className="flex items-center justify-between">
                Password
                <button type="button" onClick={() => go("forgot")} className="text-xs text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline">
                  Forgot password?
                </button>
              </span>
              <Input type="password" required autoComplete="current-password" value={password} onChange={(e) => setPw(e.target.value)} />
            </label>
          )}
          {error && (
            <p className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive" role="alert">
              {error}
            </p>
          )}
          <Button type="submit" size="lg" className="w-full" disabled={busy} aria-disabled={busy}>
            {busy ? "One moment" : mode === "signin" ? "Sign in" : mode === "create" ? "Email me a link to set a password" : "Email me a reset link"}
          </Button>
          {mode === "create" && (
            <p className="text-xs leading-relaxed text-muted-foreground">
              No password to choose yet: the link lets you set one, which also proves the address is yours.
            </p>
          )}
        </form>
      )}
    </div>
  );
}

export function GoogleMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className="size-4">
      <path fill="#4285F4" d="M23.5 12.3c0-.8-.1-1.6-.2-2.3H12v4.4h6.5a5.6 5.6 0 0 1-2.4 3.6v3h3.9c2.3-2.1 3.5-5.2 3.5-8.7z" />
      <path fill="#34A853" d="M12 24c3.2 0 6-1.1 8-2.9l-3.9-3c-1.1.7-2.5 1.2-4.1 1.2-3.1 0-5.8-2.1-6.7-5H1.3v3.1A12 12 0 0 0 12 24z" />
      <path fill="#FBBC05" d="M5.3 14.3a7.2 7.2 0 0 1 0-4.6V6.6h-4a12 12 0 0 0 0 10.8l4-3.1z" />
      <path fill="#EA4335" d="M12 4.8c1.8 0 3.3.6 4.6 1.8l3.4-3.4A12 12 0 0 0 1.3 6.6l4 3.1c.9-2.9 3.6-4.9 6.7-4.9z" />
    </svg>
  );
}
