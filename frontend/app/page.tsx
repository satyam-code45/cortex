"use client";

// The one page: chat on the left, live agent trace on the right.
//
// This component owns the cross-cutting state — which conversation is open,
// which run the trace panel is bound to, and the per-run trace cache — and
// hands the pieces down. There is no state library on purpose: one page, one
// owner.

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
  getRun,
  getTrace,
  listActions,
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

// The demo script's questions (docs/demo.md). Offered only on the demo
// workspace, where they are known to have answers.
const DEMO_QUESTIONS = [
  "Which issues in Project Atlas are blocked, and why?",
  "Who at the payment vendor told us about the delay, and when?",
  "Why was the payment integration delayed and how did it affect the launch date?",
];

export default function Home() {
  const { me } = useAuthContext();

  // undefined while loading, null when the lookup failed. A failed lookup must
  // not disable the input: the server is the authority and answers 409 if there
  // is genuinely nothing to search.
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
  // The run the trace panel is bound to: the in-flight run after a send, or a
  // finished run selected by clicking its answer in the thread.
  const [activeRunId, setActiveRunId] = useState<string | null>(null);
  const [traces, setTraces] = useState<Record<string, Trace>>({});
  const [sendError, setSendError] = useState<string | null>(null);
  // Backend-unreachable style failures on the read paths; without it a dead
  // API renders as "No conversations yet", which is affirmatively wrong.
  const [loadError, setLoadError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  // The sources the next question may search; null means all of them. Kept
  // across questions until changed, so a person who turned Gmail off does not
  // have to turn it off again for every follow-up.
  const [chosen, setChosen] = useState<SourceName[] | null>(null);
  // The run we are waiting on, so a historical run's replayed run_finished is
  // not mistaken for our send completing.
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

  // Which run ids are cached or already being fetched — a ref, not state,
  // because it exists to dedupe fetches, and checking `traces` itself would
  // refetch on every render while a request is still in flight.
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

  // Called from the SSE event handler when the active run reaches a terminal
  // event: the stored messages and the full trace are the durable truth now.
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

  // Navigating away abandons the live view of an in-flight run (the run
  // itself continues on the server and its answer lands in the conversation).
  // sending/awaitingRunRef MUST be reset here: they are otherwise only
  // cleared by the stream's terminal event, and navigation just tore that
  // stream down — leaving them set would disable the input forever.
  const abandonLiveRun = useCallback(() => {
    awaitingRunRef.current = null;
    setSending(false);
    setActiveRunId(null);
    setSendError(null);
  }, []);

  // A run waiting on an approval has no answer message yet, so reopening its
  // conversation (or coming back after a reload) showed only the question and
  // left the proposal with no card to decide it on. Reattach to that run: its
  // event stream replays up to run_paused, which brings back the trace and the
  // approval card. selectedRef drops the lookup if another conversation was
  // opened while it ran.
  const selectedRef = useRef<string | null>(null);
  const reattachPausedRun = useCallback(async (conversationId: string) => {
    const pending = (await listActions()).filter((a) => a.status === "pending");
    for (const runId of new Set(pending.map((a) => a.agent_run_id))) {
      const run = await getRun(runId);
      if (run.conversation_id !== conversationId || run.status !== "awaiting_approval") continue;
      if (selectedRef.current === conversationId) setActiveRunId(runId);
      return;
    }
  }, []);

  const selectConversation = useCallback(
    (id: string) => {
      abandonLiveRun();
      selectedRef.current = id;
      setActiveConversationId(id);
      setMessages(null);
      // Reopening a conversation shows the trace of its latest answer instead
      // of an empty panel until "Show trace" is clicked. A paused run found by
      // reattachPausedRun wins if it got there first.
      void loadMessages(id).then((list) => {
        const latest = list?.findLast((m) => m.role === "assistant" && m.agent_run_id)?.agent_run_id;
        if (!latest || selectedRef.current !== id) return;
        setActiveRunId((current) => current ?? latest);
        loadTrace(latest);
      });
      reattachPausedRun(id).catch(() => {});
    },
    [abandonLiveRun, loadMessages, loadTrace, reattachPausedRun],
  );

  const startNewConversation = useCallback(() => {
    abandonLiveRun();
    selectedRef.current = null;
    setActiveConversationId(null);
    setMessages([]);
  }, [abandonLiveRun]);

  // The sources this user's runs can reach: the demo's, or the ones they
  // connected and that are working.
  const available: SourceName[] = !connections
    ? []
    : connections.mode === "demo"
      ? (connections.demo_sources ?? ALL_SOURCES)
      : ALL_SOURCES.filter((s) => connections.sources[s]?.status === "connected");
  // Sent only when it actually narrows the search; otherwise the server's
  // default (every source) applies.
  const picked = chosen?.filter((s) => available.includes(s)) ?? available;
  // As a string, so send's dependency list compares contents, not arrays.
  const narrowed = picked.length > 0 && picked.length < available.length ? picked.join(",") : "";

  const send = useCallback(
    async (text: string) => {
      setSendError(null);
      setSending(true);
      // Optimistic user message: the POST stores it, but the thread should
      // show it immediately. Removed again if the POST fails — otherwise the
      // thread shows a message the backend never stored, and a retry would
      // duplicate it.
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

  // A paused run is not investigating and not finished: it is waiting for a
  // person. The thinking indicator must stop — an agent that appears to be
  // working while it is actually blocked on you is the worst of both — and the
  // input stays disabled, because the run is still going to continue.
  const investigating =
    sending &&
    stream.status !== "terminal" &&
    stream.status !== "paused" &&
    stream.answer === null;

  // Reopening the stream after a decision: the backend closed it on the pause,
  // and the resumed run's events arrive on a fresh connection.
  //
  // Depends on stream.reopen, not stream: useRunStream returns a fresh object
  // every render, so depending on the whole thing meant this memo never held
  // and every consumer re-rendered with a new callback identity. reopen itself
  // is stable.
  const reopen = stream.reopen;
  const handleDecided = useCallback(() => {
    reopen();
  }, [reopen]);

  // BYOK: chat runs on the user's own key, so no key = no input. A disabled
  // box with no explanation reads as a bug; the call-to-action is the state.
  const needsKey = me !== null && !me.has_llm_key;

  // The same for sources. A run needs something to search, and a new account
  // has nothing connected — the server answers 409 no_sources_connected, so the
  // input says why up front instead of letting the user compose a question that
  // cannot run. Rendered only once the connections state is known, so the input
  // is not briefly disabled on every load.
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
