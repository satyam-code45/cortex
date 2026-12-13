"use client";

// Chat on the left, live agent trace on the right. This page owns the shared
// state (open conversation, bound run, trace cache).

import { useCallback, useEffect, useRef, useState } from "react";

import Link from "next/link";
import { ListTree, MessagesSquare, X } from "lucide-react";

import { ApprovalQueue } from "@/components/actions/ApprovalQueue";
import { ConversationList } from "@/components/chat/ConversationList";
import { MessageInput } from "@/components/chat/MessageInput";
import { MessageThread } from "@/components/chat/MessageThread";
import { SetupPanel } from "@/components/chat/SetupPanel";
import { useAuthContext } from "@/components/nav/AppShell";
import { TracePanel } from "@/components/trace/TracePanel";
import { Button } from "@/components/ui/button";
import {
  ApiRequestError,
  getConnections,
  getTrace,
  listConversations,
  listMessages,
  sendChat,
} from "@/lib/api";
import type {
  ConnectionsInfo,
  Conversation,
  Message,
  SourceName,
  Trace,
} from "@/lib/types";
import { useRunStream } from "@/lib/useRunStream";

const ALL_SOURCES: SourceName[] = ["jira", "notion", "gmail"];

// Demo questions (docs/demo.md), offered only on the demo workspace.
const DEMO_QUESTIONS = [
  "Which issues in Project Atlas are blocked, and why?",
  "Who at the payment vendor told us about the delay, and when?",
  "Why was the payment integration delayed and how did it affect the launch date?",
];

export default function Home() {
  const { me } = useAuthContext();

  // undefined while loading, null on failure. Failure doesn't disable input; the server decides.
  const [connections, setConnections] = useState<ConnectionsInfo | null | undefined>(
    undefined,
  );
  useEffect(() => {
    let cancelled = false;
    void getConnections()
      .then((info) => {
        if (!cancelled) setConnections(info);
      })
      .catch(() => {
        if (!cancelled) setConnections(null);
      });
    return () => {
      cancelled = true;
    };
  }, []);
  const [conversations, setConversations] = useState<Conversation[] | null>(
    null,
  );
  const [activeConversationId, setActiveConversationId] = useState<
    string | null
  >(null);
  const [messages, setMessages] = useState<Message[] | null>(null);
  // The run the trace panel shows: in-flight, or a clicked answer's run.
  const [activeRunId, setActiveRunId] = useState<string | null>(null);
  const [traces, setTraces] = useState<Record<string, Trace>>({});
  const [sendError, setSendError] = useState<string | null>(null);
  // Read-path failures, so a dead API doesn't render as "No conversations yet".
  const [loadError, setLoadError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  // Sources for the next question; null means all. Sticky across questions.
  const [chosen, setChosen] = useState<SourceName[] | null>(null);
  // So a replayed run_finished from an older run isn't taken as ours.
  const awaitingRunRef = useRef<string | null>(null);
  // Below md the conversation list, and below lg the trace, open full screen.
  const [panel, setPanel] = useState<"list" | "trace" | null>(null);

  const refreshConversations = useCallback(() => {
    listConversations().then(
      (list) => {
        setConversations(list);
        setLoadError(null);
      },
      (err: unknown) => {
        setConversations((prev) => prev ?? []);
        setLoadError(
          err instanceof ApiRequestError
            ? `failed to load conversations: ${err.message}`
            : "failed to load conversations",
        );
      },
    );
  }, []);

  useEffect(refreshConversations, [refreshConversations]);

  const loadMessages = useCallback((conversationId: string) => {
    return listMessages(conversationId).then(
      (list) => {
        setMessages(list);
        setLoadError(null);
        return list;
      },
      (err: unknown) => {
        setMessages([]);
        setLoadError(
          err instanceof ApiRequestError
            ? `failed to load messages: ${err.message}`
            : "failed to load messages",
        );
      },
    );
  }, []);

  // Run ids cached or in flight; a ref so in-flight fetches dedupe.
  const traceFetchedRef = useRef<Set<string>>(new Set());
  const loadTrace = useCallback((runId: string, force = false) => {
    if (!force && traceFetchedRef.current.has(runId)) return;
    traceFetchedRef.current.add(runId);
    getTrace(runId).then(
      (trace) => setTraces((cache) => ({ ...cache, [runId]: trace })),
      () => {
        // Missing trace only downgrades chips to plain text; allow a retry.
        traceFetchedRef.current.delete(runId);
      },
    );
  }, []);

  // On a terminal event, reload the stored messages and full trace.
  const handleTerminal = useCallback(
    (runId: string) => {
      loadTrace(runId, true);
      if (awaitingRunRef.current === runId) {
        awaitingRunRef.current = null;
        setSending(false);
        if (activeConversationId) loadMessages(activeConversationId);
        refreshConversations();
      }
    },
    [activeConversationId, loadMessages, loadTrace, refreshConversations],
  );

  const stream = useRunStream(activeRunId, handleTerminal);

  // Navigating away drops the live stream, so reset sending/awaitingRunRef here
  // or the input stays disabled forever.
  const abandonLiveRun = useCallback(() => {
    awaitingRunRef.current = null;
    setSending(false);
    setActiveRunId(null);
    setSendError(null);
  }, []);

  // Reattach to a run still in progress; its stream replays from the start.
  // selectedRef drops the result if another conversation was opened meanwhile.
  const selectedRef = useRef<string | null>(null);
  const reattachLiveRun = useCallback(async (conversationId: string) => {
    const runId = (await listConversations()).find((c) => c.id === conversationId)?.active_run_id;
    if (!runId || selectedRef.current !== conversationId) return;
    awaitingRunRef.current = runId;
    setSending(true);
    setActiveRunId(runId);
  }, []);

  const selectConversation = useCallback(
    (id: string) => {
      abandonLiveRun();
      selectedRef.current = id;
      setActiveConversationId(id);
      setMessages(null);
      // Show the latest answer's trace, unless reattachLiveRun already bound a run.
      void loadMessages(id).then((list) => {
        const latest = list?.findLast((m) => m.role === "assistant" && m.agent_run_id)?.agent_run_id;
        if (!latest || selectedRef.current !== id) return;
        setActiveRunId((current) => current ?? latest);
        loadTrace(latest);
      });
      reattachLiveRun(id).catch(() => {});
    },
    [abandonLiveRun, loadMessages, loadTrace, reattachLiveRun],
  );

  const startNewConversation = useCallback(() => {
    abandonLiveRun();
    selectedRef.current = null;
    setActiveConversationId(null);
    setMessages([]);
  }, [abandonLiveRun]);

  // Sources this user's runs can reach.
  const available: SourceName[] = !connections
    ? []
    : connections.mode === "demo"
      ? (connections.demo_sources ?? ALL_SOURCES)
      : ALL_SOURCES.filter((s) => connections.sources[s]?.status === "connected");
  // Sent only when it narrows the search.
  const picked = chosen?.filter((s) => available.includes(s)) ?? available;
  // As a string, so send's dependency list compares contents, not arrays.
  const narrowed = picked.length > 0 && picked.length < available.length ? picked.join(",") : "";

  const send = useCallback(
    async (text: string) => {
      setSendError(null);
      setSending(true);
      // Optimistic user message, removed if the POST fails.
      const localID = `local-${Date.now()}`;
      setMessages((prev) => [
        ...(prev ?? []),
        {
          id: localID,
          role: "user",
          content: text,
          agent_run_id: null,
          created_at: new Date().toISOString(),
        },
      ]);
      try {
        const res = await sendChat(
          text,
          activeConversationId ?? undefined,
          narrowed ? (narrowed.split(",") as SourceName[]) : undefined,
        );
        awaitingRunRef.current = res.run_id;
        setActiveConversationId(res.conversation_id);
        setActiveRunId(res.run_id);
        refreshConversations();
      } catch (err) {
        setSending(false);
        setMessages((prev) => (prev ?? []).filter((m) => m.id !== localID));
        setSendError(
          err instanceof ApiRequestError
            ? err.message
            : "failed to send message",
        );
      }
    },
    [activeConversationId, refreshConversations, narrowed],
  );

  // A finished assistant message binds the trace panel to its run.
  const selectRun = useCallback(
    (runId: string) => {
      setActiveRunId(runId);
      loadTrace(runId);
    },
    [loadTrace],
  );

  // A paused run waits on the user: stop the thinking indicator but keep input disabled.
  const investigating =
    sending &&
    stream.status !== "terminal" &&
    stream.status !== "paused" &&
    stream.answer === null;

  // The pause closed the stream; reopen after a decision. Depends on the stable
  // stream.reopen, since stream itself is a new object every render.
  const reopen = stream.reopen;
  const handleDecided = useCallback(() => {
    reopen();
  }, [reopen]);

  // BYOK: no key, no input, with a call to action.
  const needsKey = me !== null && !me.has_llm_key;

  // Same for sources, once connections are known (avoids a disabled flash on load).
  const needsSources = connections !== undefined && connections?.mode === "none";
  const hasConversation = activeConversationId !== null || sending;

  return (
    <div className="flex h-full">
      <aside
        className={
          panel === "list"
            ? "fixed inset-0 z-50 flex flex-col bg-background"
            : "hidden w-64 shrink-0 flex-col border-r border-border md:flex"
        }
      >
        {panel === "list" && <PanelBar title="Conversations" onClose={() => setPanel(null)} />}
        <ConversationList
          conversations={conversations}
          activeId={activeConversationId}
          onSelect={(id) => {
            setPanel(null);
            selectConversation(id);
          }}
          onNew={() => {
            setPanel(null);
            startNewConversation();
          }}
        />
      </aside>

      <main className="flex min-w-0 flex-1 flex-col border-r border-border">
        <div className="flex items-center gap-2 border-b border-border px-3 py-2 lg:hidden">
          <Button variant="ghost" size="sm" className="md:hidden" onClick={() => setPanel("list")}>
            <MessagesSquare className="size-4" />
            Conversations
          </Button>
          <Button variant="ghost" size="sm" className="ml-auto" onClick={() => setPanel("trace")} disabled={!activeRunId}>
            <ListTree className="size-4" />
            Trace
          </Button>
        </div>
        <MessageThread
          messages={messages}
          investigating={investigating}
          liveAnswer={stream.answer}
          runError={stream.error}
          traces={traces}
          activeRunId={activeRunId}
          onSelectRun={selectRun}
          onNeedTrace={loadTrace}
          hasConversation={hasConversation}
          examples={connections?.mode === "demo" ? DEMO_QUESTIONS : []}
          setup={<SetupPanel needsKey={needsKey} connections={connections} />}
          onAsk={needsKey || needsSources || sending ? undefined : (q) => void send(q)}
        />
        {activeRunId && (
          <ApprovalQueue
            runId={activeRunId}
            paused={stream.status === "paused"}
            onDecided={handleDecided}
          />
        )}
        {(sendError ?? loadError) && (
          <Notice tone="error">{sendError ?? loadError}</Notice>
        )}
        {/* The empty screen's setup panel says the same thing with buttons. */}
        {hasConversation && !needsKey && needsSources && (
          <Notice>
            Connect a source to start asking questions.{" "}
            <Link href="/connections" className="text-foreground underline underline-offset-4">
              Connect Jira, Notion or Gmail
            </Link>
            , or try the demo workspace. Nothing is searched until you do.
          </Notice>
        )}
        {hasConversation && needsKey && (
          <Notice>
            Add your API key to start asking questions.{" "}
            <Link href="/settings" className="text-foreground underline underline-offset-4">
              Add it in Settings
            </Link>
            . Your key funds your own conversations and is stored encrypted.
          </Notice>
        )}
        <MessageInput
          onSend={send}
          disabled={sending || needsKey || needsSources}
          busy={sending}
          sources={available}
          chosen={picked}
          onChoose={setChosen}
        />
      </main>

      <aside
        className={
          panel === "trace"
            ? "fixed inset-0 z-50 flex flex-col bg-background"
            : "hidden w-80 shrink-0 flex-col bg-card/40 lg:flex xl:w-[26rem]"
        }
      >
        {panel === "trace" && <PanelBar title="Trace" onClose={() => setPanel(null)} />}
        <TracePanel
          runId={activeRunId}
          stream={stream}
          trace={activeRunId ? (traces[activeRunId] ?? null) : null}
        />
      </aside>
    </div>
  );
}

function Notice({ tone, children }: { tone?: "error"; children: React.ReactNode }) {
  return (
    <div className="px-4 sm:px-6">
      <p
        role={tone === "error" ? "alert" : undefined}
        className={`mx-auto max-w-3xl rounded-xl border px-4 py-2.5 text-sm leading-relaxed ${
          tone === "error"
            ? "border-destructive/30 bg-destructive/5 text-destructive"
            : "border-border bg-card text-muted-foreground"
        }`}
      >
        {children}
      </p>
    </div>
  );
}

function PanelBar({ title, onClose }: { title: string; onClose: () => void }) {
  return (
    <div className="flex h-14 shrink-0 items-center justify-between border-b border-border pl-4 pr-2">
      <span className="text-sm font-medium">{title}</span>
      <Button variant="ghost" size="icon" onClick={onClose} aria-label={`Close ${title.toLowerCase()}`}>
        <X className="size-4" />
      </Button>
    </div>
  );
}
