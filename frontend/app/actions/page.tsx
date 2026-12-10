"use client";

// The Actions page: every write Cortex has been asked to perform, and what
// happened to it.
//
// Read-only, and that is the design rather than a missing feature. An executed
// write cannot be undone from here or anywhere else — a sent email is sent — so
// the recourse for a mistake is knowing exactly what happened, who authorized
// it, and when. That is what this page is for, which is also why it shows the
// proposal beside the approved version: the question an auditor asks first is
// whether a person changed it before saying yes.

import { useCallback, useEffect, useState } from "react";

import { PayloadFields } from "@/components/actions/PayloadFields";
import {
  actionLabel,
  resultLink,
  sourceLabel,
  statusDot,
  statusLabel,
} from "@/components/actions/actionCopy";
import { ChevronDown, FileText, Mail, RefreshCw, ShieldCheck, SquareKanban } from "lucide-react";

import { Page } from "@/components/nav/Page";
import { Button } from "@/components/ui/button";
import { ApiRequestError, listActions } from "@/lib/api";
import { humanizeDate } from "@/lib/humanize";
import type { ActionStatus, AgentAction } from "@/lib/types";

// decisionLabel names what happened to an action, for the row's decided-at
// timestamp.
//
// Expiry stamps decided_at without anybody having decided anything, so it needs
// its own word. A failed action is different and stays "Approved": a person did
// approve it, and the failure is shown separately — the approval is still the
// true thing about that timestamp.
function decisionLabel(status: ActionStatus): string {
  switch (status) {
    case "rejected":
      return "Declined";
    case "expired":
      return "Expired";
    default:
      return "Approved";
  }
}

export default function ActionsPage() {
  const [actions, setActions] = useState<AgentAction[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<string | null>(null);

  const load = useCallback(() => {
    listActions().then(
      (list) => {
        setActions(list);
        setError(null);
      },
      (err: unknown) => {
        // An empty list and a failed request must not look the same: "no
        // actions yet" is a claim about the audit trail, and making it while
        // the request failed would be affirmatively wrong.
        setActions([]);
        setError(
          err instanceof ApiRequestError
            ? `could not load the audit trail: ${err.message}`
            : "could not load the audit trail",
        );
      },
    );
  }, []);

  useEffect(load, [load]);

  const [filter, setFilter] = useState<Filter>("all");
  const shown = (actions ?? []).filter((a) => FILTERS[filter].match(a.status));

  return (
    <Page
      width="max-w-4xl"
      title="Actions"
      description="Every write the agent has proposed, and what you decided. Nothing here happened without an approval, and nothing here can be undone. This is the record."
      actions={
        <Button variant="outline" onClick={load}>
          <RefreshCw className="size-3.5" aria-hidden="true" />
          Refresh
        </Button>
      }
    >
      {actions !== null && actions.length > 0 && (
        <div role="tablist" aria-label="Filter actions" className="sb-rise mb-4 flex max-w-full gap-0.5 overflow-x-auto rounded-xl border border-border bg-card p-1 [scrollbar-width:none] sm:inline-flex" style={{ animationDelay: "300ms" }}>
          {(Object.keys(FILTERS) as Filter[]).map((f) => {
            const n = actions.filter((a) => FILTERS[f].match(a.status)).length;
            return (
              <button
                key={f}
                role="tab"
                aria-selected={filter === f}
                onClick={() => setFilter(f)}
                className={`flex h-8 shrink-0 items-center whitespace-nowrap rounded-lg px-3 text-sm transition-colors ${filter === f ? "bg-accent text-foreground" : "text-muted-foreground hover:text-foreground"}`}
              >
                {FILTERS[f].label}
                <span className="nums ml-2 text-xs text-muted-foreground">{n}</span>
              </button>
            );
          })}
        </div>
      )}

      {error && <p className="rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-2.5 text-sm text-destructive">{error}</p>}

      {actions === null && (
        <div className="space-y-3">
          {[0, 1].map((i) => <div key={i} className="h-36 animate-pulse rounded-2xl border border-border bg-card" />)}
        </div>
      )}

      {actions !== null && actions.length === 0 && !error && (
        <div className="sb-rise rounded-2xl border border-dashed border-border bg-card/60 px-6 py-14 text-center" style={{ animationDelay: "300ms" }}>
          <ShieldCheck className="mx-auto size-5 text-muted-foreground" strokeWidth={1.5} />
          <p className="mt-3 text-sm font-medium">No actions yet</p>
          <p className="mx-auto mt-1 max-w-[52ch] text-sm leading-relaxed text-muted-foreground">
            When you ask the agent to send an email or file an issue, the request appears in the chat for you to approve, and lands here afterwards.
          </p>
        </div>
      )}

      <ul className="space-y-3" data-reveal-children>
        {shown.map((action) => {
          const open = expanded === action.id;
          const link = resultLink(action);
          const Icon = SOURCE_ICON[action.source] ?? FileText;
          return (
            <li key={action.id} className="rounded-2xl border border-border bg-card">
              <div className="flex flex-wrap items-start gap-x-4 gap-y-2 p-5">
                <span className="hidden size-10 shrink-0 sm:flex items-center justify-center rounded-xl bg-accent">
                  <Icon className="size-[18px] text-muted-foreground" strokeWidth={1.75} />
                </span>
                <div className="min-w-0 flex-1 basis-64">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <h2 className="text-[15px] font-medium tracking-normal">{actionLabel(action.action)}</h2>
                    <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
                      <span className={`size-1.5 rounded-full ${statusDot(action.status)}`} />
                      {statusLabel(action.status)}
                    </span>
                    {action.edited && <span className="rounded-md bg-accent px-1.5 py-0.5 text-xs text-muted-foreground">edited before approval</span>}
                  </div>
                  <p className="mt-0.5 text-sm text-muted-foreground">{sourceLabel(action.source)}</p>

                  <ol className="mt-4 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                    <Step label="Proposed" at={action.proposed_at} />
                    {action.decided_at && (
                      // Not every decided_at is a decision somebody made: expiry
                      // stamps it too, with no decider. When a person did decide
                      // it, that person is always the run's owner, so "you".
                      <Step label={`${decisionLabel(action.status)}${action.decided_by ? " by you" : ""}`} at={action.decided_at} />
                    )}
                    {action.executed_at && <Step label="Carried out" at={action.executed_at} />}
                  </ol>

                  {action.result?.summary && (
                    <p className="mt-3 break-words text-sm">
                      {action.result.summary}
                      {link && (
                        <>
                          {" "}
                          <a href={link} target="_blank" rel="noreferrer" className="text-primary underline-offset-4 hover:underline">
                            open it
                          </a>
                        </>
                      )}
                    </p>
                  )}
                  {action.reject_reason && (
                    <p className="mt-3 text-sm">
                      <span className="text-muted-foreground">Your reason: </span>
                      {action.reject_reason}
                    </p>
                  )}
                  {action.error && <p className="mt-3 text-sm text-destructive">{action.error}</p>}
                </div>
                <Button
                  variant="ghost"
                  size="sm"
                  aria-expanded={open}
                  aria-controls={`payload-${action.id}`}
                  onClick={() => setExpanded(open ? null : action.id)}
                  className="-ml-2.5 shrink-0 text-muted-foreground max-sm:order-last sm:ml-0"
                >
                  {open ? "Hide payload" : "Show payload"}
                  <ChevronDown className={`size-3.5 transition-transform ${open ? "rotate-180" : ""}`} />
                </Button>
              </div>

              {open && (
                <div id={`payload-${action.id}`} className="sb-fade grid gap-6 border-t border-border bg-muted/30 p-5 md:grid-cols-2">
                  <div className={action.edited && action.final_payload !== undefined ? "" : "md:col-span-2"}>
                    <p className="mb-3 text-xs text-muted-foreground">What the agent proposed</p>
                    <PayloadFields action={action.action} payload={action.proposed_payload} />
                  </div>
                  {/* The approved version appears only when it differs. Two
                      identical payloads side by side would bury the one case
                      that matters. */}
                  {action.edited && action.final_payload !== undefined && (
                    <div>
                      <p className="mb-3 text-xs text-muted-foreground">What you approved</p>
                      <PayloadFields action={action.action} payload={action.final_payload} />
                    </div>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Page>
  );
}

type Filter = "all" | "done" | "declined" | "other";
const FILTERS: Record<Filter, { label: string; match: (s: ActionStatus) => boolean }> = {
  all: { label: "All", match: () => true },
  done: { label: "Carried out", match: (s) => s === "executed" },
  declined: { label: "Declined", match: (s) => s === "rejected" },
  other: { label: "Expired or failed", match: (s) => s === "expired" || s === "failed" },
};

const SOURCE_ICON: Record<string, typeof FileText> = { gmail: Mail, jira: SquareKanban, notion: FileText };

function Step({ label, at }: { label: string; at: string }) {
  return (
    <li className="flex items-center gap-2 [&:not(:first-child)]:before:h-px [&:not(:first-child)]:before:w-4 [&:not(:first-child)]:before:bg-border [&:not(:first-child)]:before:content-['']">
      <span>
        {label} <span className="nums text-foreground/80">{humanizeDate(at)}</span>
      </span>
    </li>
  );
}
