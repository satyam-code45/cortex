"use client";

import { useSearchParams } from "next/navigation";
import { type FormEvent, useState } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ApiRequestError, setPassword } from "@/lib/api";

// mirrors auth.PasswordProblem on the server, which has the final say
export function passwordProblem(pw: string): string | null {
  if ([...pw].length < 8) return "use at least 8 characters";
  if (!pw.trim()) return "a password can't be only spaces";
  if (!/\p{Lu}/u.test(pw)) return "add an uppercase letter";
  if (!/\p{Ll}/u.test(pw)) return "add a lowercase letter";
  if (!/\p{Nd}/u.test(pw)) return "add a number";
  if (!/[^\p{L}\p{Nd}\s]/u.test(pw)) return "add a symbol, like ! or #";
  return null;
}

export function SetPasswordForm() {
  const token = useSearchParams().get("token") ?? "";
  const [password, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!token) {
    return (
      <p className="text-sm leading-relaxed text-muted-foreground" role="alert">
        This page needs the link from your email.{" "}
        <a href="/login#signin" className="text-foreground underline underline-offset-4 hover:text-primary">Ask for a new one.</a>
      </p>
    );
  }

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const problem = passwordProblem(password);
    if (problem) return setError(problem);
    setBusy(true);
    setError(null);
    try {
      await setPassword(token, password);
      window.location.assign("/");
      return;
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "could not reach Crossread");
    }
    setBusy(false);
  };

  return (
    <form className="space-y-4" onSubmit={submit}>
      <label className="block space-y-1.5 text-sm">
        <span>New password</span>
        <Input type="password" required minLength={8} autoComplete="new-password" autoFocus value={password} onChange={(e) => setPw(e.target.value)} />
      </label>
      <p className="text-sm text-muted-foreground">At least 8 characters, with an uppercase and a lowercase letter, a number and a symbol.</p>
      {error && (
        <p className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive" role="alert">
          {error}
        </p>
      )}
      <Button type="submit" size="lg" className="w-full" disabled={busy} aria-disabled={busy}>
        {busy ? "One moment" : "Set password and sign in"}
      </Button>
      <p className="text-sm text-muted-foreground">Setting it signs out every other device.</p>
    </form>
  );
}
