"use client";

// Sidebar list of conversations: create, select, newest-updated first (the
// API already orders them).

import { Plus } from "lucide-react";

import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import type { Conversation } from "@/lib/types";
import { cn } from "@/lib/utils";

interface Props {
  // null while the first load is in flight.
  conversations: Conversation[] | null;
  activeId: string | null;
  onSelect: (id: string) => void;
  onNew: () => void;
}

export function ConversationList({
  conversations,
  activeId,
  onSelect,
  onNew,
}: Props) {
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="p-3">
        <Button variant="outline" className="w-full justify-start gap-2" onClick={onNew}>
          <Plus className="size-4" />
          New conversation
        </Button>
      </div>
      <p className="px-5 pb-1 pt-2 text-xs text-muted-foreground">Recent</p>
      <ScrollArea className="min-h-0 flex-1">
        <nav className="flex flex-col gap-0.5 p-2 pt-1" aria-label="Conversations">
          {conversations === null ? (
            <>
              <Skeleton className="h-9 w-full rounded-lg" />
              <Skeleton className="h-9 w-full rounded-lg" />
              <Skeleton className="h-9 w-full rounded-lg" />
            </>
          ) : conversations.length === 0 ? (
            <p className="px-3 py-3 text-sm leading-relaxed text-muted-foreground">
              No conversations yet. Ask something to start one.
            </p>
          ) : (
            conversations.map((c) => (
              <button
                key={c.id}
                onClick={() => onSelect(c.id)}
                aria-current={c.id === activeId ? "true" : undefined}
                className={cn(
                  "group flex flex-col gap-0.5 rounded-lg px-3 py-2 text-left transition-colors",
                  c.id === activeId ? "bg-accent" : "hover:bg-accent/60",
                )}
                title={c.title ?? "Untitled"}
              >
                <span className={cn("truncate text-sm", c.id === activeId ? "text-foreground" : "text-foreground/85")}>
                  {c.title ?? "Untitled"}
                </span>
                <span className="nums text-xs text-muted-foreground">{ago(c.updated_at)}</span>
              </button>
            ))
          )}
        </nav>
      </ScrollArea>
    </div>
  );
}

// "4 min ago", "yesterday", "3 Dec": enough to tell conversations apart.
function ago(iso: string): string {
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  const m = Math.round((Date.now() - t) / 60000);
  if (m < 1) return "just now";
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h} h ago`;
  if (h < 48) return "yesterday";
  return new Date(t).toLocaleDateString(undefined, { day: "numeric", month: "short" });
}
