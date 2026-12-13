"use client";

// The pending-approval queue for one paused run. It fetches its own actions
// because the rows, not replayed events, know what is still decidable.

import { useCallback, useEffect, useState } from "react";

import { ApprovalCard } from "@/components/actions/ApprovalCard";
import { ApiRequestError, listActions } from "@/lib/api";
import type { AgentAction } from "@/lib/types";

export function ApprovalQueue({
  runId,
  paused,
  onDecided,
}: {
  runId: string;
  // paused: the stream closed on run_paused. Fetches only happen while paused.
  paused: boolean;
  // onDecided asks the owner to reopen the run's event stream.
  onDecided: () => void;
}) {
  const [actions, setActions] = useState<AgentAction[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    listActions().then(
      (all) => {
        setActions(all.filter((a) => a.agent_run_id === runId));
        setError(null);
      },
      (err: unknown) => {
        setActions([]);
        setError(
          err instanceof ApiRequestError
            ? `could not load the pending actions: ${err.message}`
            : "could not load the pending actions",
        );
      },
    );
  }, [runId]);

  useEffect(() => {
    if (paused) load();
  }, [paused, load]);

  const handleDecided = useCallback(() => {
    // Refetch first so the decided card drops its buttons immediately.
    load();
    onDecided();
  }, [load, onDecided]);

  if (!paused) return null;

  const decidable = (actions ?? []).filter((a) => a.editable);

  if (error) {
    return <p className="px-4 py-3 text-sm text-destructive">{error}</p>;
  }
  if (actions === null) {
    return (
      <p className="mx-auto w-full max-w-3xl px-4 py-3 text-sm text-muted-foreground sm:px-6">
        Loading what needs your decision…
      </p>
    );
  }
  if (decidable.length === 0) {
    // Nothing decidable: all decided (resuming) or expired.
    return (
      <p className="mx-auto w-full max-w-3xl px-4 py-3 text-sm text-muted-foreground sm:px-6">
        Nothing left to decide — picking the investigation back up.
      </p>
    );
  }

  return (
    <div className="mx-auto max-h-[60vh] w-full max-w-3xl space-y-3 overflow-y-auto px-4 py-3 sm:px-6">
      <p className="text-sm text-muted-foreground">
        {decidable.length === 1
          ? "The agent wants to do one thing before it answers. Nothing happens until you decide."
          : `The agent wants to do ${decidable.length} things before it answers. Nothing happens until you decide.`}
      </p>
      {decidable.map((action) => (
        <ApprovalCard
          key={action.id}
          action={action}
          onDecided={handleDecided}
        />
      ))}
    </div>
  );
}
