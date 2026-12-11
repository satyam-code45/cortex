"use client";

import { Check, Pencil, Undo2, X } from "lucide-react";
import { useState } from "react";

// A run paused on a proposed write. The buttons work here the way they do in
// the app: approve sends it, edit opens the fields, decline can be undone.

type State = "waiting" | "editing" | "sent" | "declined";

const FIRST = {
  subject: "Atlas: a firm date for the v3 refunds sandbox",
  body: "Hi Ines, could you confirm when the v3 refunds sandbox will reach parity? Our launch now depends on it.",
};

export default function Approval() {
  const [state, setState] = useState<State>("waiting");
  const [mail, setMail] = useState(FIRST);

  const status = {
    waiting: { dot: "bg-amber-500", text: "Paused, waiting for you" },
    editing: { dot: "bg-amber-500", text: "Editing the draft" },
    sent: { dot: "bg-emerald-500", text: "Approved, the email was sent" },
    declined: { dot: "bg-muted-foreground", text: "Declined, nothing was sent" },
  }[state];

  const field = "w-full rounded-lg border border-input bg-background px-3 py-2 text-[14px] outline-none transition-[border-color,box-shadow] focus:border-ring focus:ring-[3px] focus:ring-ring/30";

  return (
    <figure className="overflow-hidden rounded-2xl border border-border bg-card">
      <div className="grid grid-cols-[minmax(0,1fr)] md:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
        <div className="flex flex-col gap-5 border-b border-border p-6 md:border-b-0 md:border-r">
          <p className="flex items-center gap-2 text-[13px] text-muted-foreground" aria-live="polite">
            <span className={`size-1.5 rounded-full ${status.dot}`} />
            {status.text}
          </p>
          <p className="text-xl leading-snug">Draft a note to Nordwind asking for a firm sandbox date.</p>
          <div className="mt-auto flex flex-wrap gap-2">
            {state === "waiting" && (
              <>
                <button type="button" onClick={() => setState("sent")} className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-primary px-3.5 text-sm font-medium text-primary-foreground transition-[background-color,transform] hover:bg-primary/90 active:scale-[0.98]">
                  <Check className="size-4" /> Approve
                </button>
                <button type="button" onClick={() => setState("editing")} className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-input px-3.5 text-sm transition-colors hover:bg-accent">
                  <Pencil className="size-3.5" /> Edit
                </button>
                <button type="button" onClick={() => setState("declined")} className="inline-flex h-9 items-center gap-1.5 rounded-lg px-3.5 text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground">
                  <X className="size-4" /> Decline
                </button>
              </>
            )}
            {state === "editing" && (
              <>
                <button type="button" onClick={() => setState("sent")} className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-primary px-3.5 text-sm font-medium text-primary-foreground transition-[background-color,transform] hover:bg-primary/90 active:scale-[0.98]">
                  <Check className="size-4" /> Approve edited
                </button>
                <button type="button" onClick={() => { setMail(FIRST); setState("waiting"); }} className="inline-flex h-9 items-center rounded-lg px-3.5 text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground">
                  Cancel
                </button>
              </>
            )}
            {(state === "sent" || state === "declined") && (
              <button type="button" onClick={() => { setMail(FIRST); setState("waiting"); }} className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-input px-3.5 text-sm transition-colors hover:bg-accent">
                <Undo2 className="size-3.5" /> {state === "sent" ? "Try it again" : "Undo"}
              </button>
            )}
          </div>
        </div>

        <dl className={`divide-y divide-border px-6 text-[14px] transition-opacity duration-300 ${state === "declined" ? "opacity-40" : ""}`}>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-3 py-3.5">
            <dt className="text-muted-foreground">Tool</dt>
            <dd className="font-mono text-[13px]">gmail_send_email</dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-3 py-3.5">
            <dt className="text-muted-foreground">To</dt>
            <dd className="truncate font-mono text-[13px]">ines.brandt@nordwindpayments.example</dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] items-start gap-3 py-3.5">
            <dt className="pt-0.5 text-muted-foreground">Subject</dt>
            <dd>
              {state === "editing" ? (
                <input aria-label="Subject" className={field} value={mail.subject} onChange={(e) => setMail({ ...mail, subject: e.target.value })} />
              ) : (
                mail.subject
              )}
            </dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] items-start gap-3 py-3.5">
            <dt className="pt-0.5 text-muted-foreground">Body</dt>
            <dd className="leading-relaxed">
              {state === "editing" ? (
                <textarea aria-label="Body" rows={4} className={`${field} resize-none`} value={mail.body} onChange={(e) => setMail({ ...mail, body: e.target.value })} />
              ) : (
                mail.body
              )}
            </dd>
          </div>
        </dl>
      </div>
      <figcaption className="border-t border-border px-6 py-3.5 text-[13px] text-muted-foreground">
        There is no auto-approve setting. Anything the agent reads could have been written by a stranger.
      </figcaption>
    </figure>
  );
}
