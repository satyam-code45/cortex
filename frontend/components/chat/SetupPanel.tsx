"use client";

// The empty chat screen's "where you stand": the API key step while it is
// missing, then one row per tool saying whether it is connected, with the
// button that connects it right there. Right after signing in this is the
// whole onboarding; later it is a glance at what Cortex can see.

import Link from "next/link";
import { Check, KeyRound } from "lucide-react";

import { BrandIcon } from "@/components/BrandIcons";
import { buttonVariants } from "@/components/ui/button";
import { gmailConnectUrl, oauthConnectUrl } from "@/lib/api";
import type { ConnectionsInfo, SourceName } from "@/lib/types";
import { cn } from "@/lib/utils";

const LABEL: Record<SourceName, string> = { gmail: "Gmail", jira: "Jira", notion: "Notion" };
const ORDER: SourceName[] = ["gmail", "jira", "notion"];

// The one fact worth showing next to "Connected": which mailbox, site or workspace.
function who(identity?: Record<string, string>): string {
  if (!identity) return "";
  const v = identity.email ?? identity.site_url ?? identity.workspace_name ?? identity.account_name ?? "";
  return v.replace(/^https?:\/\//, "");
}

// A one-click button goes straight to the provider; without one (Jira or
// Notion on a deployment with no OAuth app) the token form lives on Connections.
function connectHref(source: SourceName, info: ConnectionsInfo): string {
  if (source === "gmail") return gmailConnectUrl();
  return info.one_click?.[source] ? oauthConnectUrl(source) : "/connections";
}

export function SetupPanel({ needsKey, connections }: { needsKey: boolean; connections: ConnectionsInfo | null | undefined }) {
  const demo = connections?.mode === "demo";
  const small = buttonVariants({ size: "sm", variant: "outline" });

  return (
    <div className="sb-rise mt-7 space-y-3" style={{ animationDelay: "450ms" }}>
      {needsKey && (
        <div className="flex items-center gap-3 rounded-xl border border-primary/40 bg-primary/5 px-4 py-3">
          <KeyRound className="size-4 shrink-0 text-primary" />
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium">Add your OpenAI key</p>
            <p className="text-xs text-muted-foreground">Answers run on your own key. Stored encrypted.</p>
          </div>
          <Link href="/settings" className={buttonVariants({ size: "sm" })}>Add key</Link>
        </div>
      )}

      {connections && (
        <div className="rounded-xl border border-border bg-card">
          <div className="flex items-center justify-between px-4 pt-3 pb-1">
            <p className="text-xs font-medium text-muted-foreground">
              {demo ? "Using the demo workspace" : "Your tools"}
            </p>
            <Link href="/connections" className="text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
              Manage
            </Link>
          </div>
          <ul>
            {ORDER.map((source) => {
              const s = connections.sources[source];
              const connected = s?.status === "connected";
              const broken = s?.status === "error";
              const detail = connected ? who(s.identity) : broken ? "Needs reconnecting" : "Not connected";
              return (
                <li key={source} className="flex items-center gap-3 border-t border-border px-4 py-2.5 first:border-t-0">
                  <BrandIcon name={source} className="size-4 shrink-0" />
                  <span className="text-sm">{LABEL[source]}</span>
                  <span
                    className={cn(
                      "min-w-0 flex-1 truncate text-xs",
                      connected ? "text-muted-foreground" : broken ? "text-destructive" : "text-muted-foreground/70",
                    )}
                    title={detail}
                  >
                    {detail}
                  </span>
                  {connected ? (
                    <span className="flex items-center gap-1 text-xs font-medium text-emerald-600 dark:text-emerald-400">
                      <Check className="size-3.5" strokeWidth={2.5} />
                      Connected
                    </span>
                  ) : (
                    <a href={connectHref(source, connections)} className={small}>
                      {broken ? "Reconnect" : "Connect"}
                    </a>
                  )}
                </li>
              );
            })}
          </ul>
          {connections.mode === "none" && connections.demo_available && (
            <p className="border-t border-border px-4 py-2.5 text-xs text-muted-foreground">
              Nothing to connect yet?{" "}
              <Link href="/connections" className="text-foreground underline underline-offset-4">
                Try the demo workspace
              </Link>
              .
            </p>
          )}
        </div>
      )}
    </div>
  );
}
