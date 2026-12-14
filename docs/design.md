# Design notes

The decisions behind Crossread, what it deliberately leaves out, and how write actions stay safe.

## What was left out, and why

| Excluded | Reason |
|---|---|
| LangChain / LangGraph | The agent loop **is** the product, so it is owned rather than hidden behind a framework. Both are also Python/TS-first; `langchaingo` is second-class. |
| Pinecone | pgvector is correct at this scale and enables SQL joins between vectors and relational metadata. Retrieval sits behind an interface, so a dedicated store is a config change later. |
| Redis / Kafka | River gives real production queue semantics (retries, backoff, worker pools, transactional enqueue) on Postgres — fewer moving parts. |
| Supabase | The backend is built by hand; its bundled auth/storage is dead weight. Neon is pure Postgres if a hosted mirror is needed. |

## Write actions

Crossread ships eight write tools — `gmail_send_email`, `gmail_create_draft`, `jira_create_issue`, `jira_update_issue`,
`jira_add_comment`, `jira_transition_issue`, `notion_append_to_page`, `notion_create_page` — and
none of them writes anything. Each one validates its request against the live system, records the
exact payload it *would* send, and stops the run. A person then reads the request in full and
approves, edits, or declines it with a reason; only then does a separate job perform it.

Four properties make that more than a confirmation dialog:

- **Approval is mandatory and unconfigurable.** No auto-approve flag, no trusted-user bypass, no
  confidence threshold. The threat is concrete: anyone who can file a ticket or email the mailbox
  can put instructions in the agent's transcript, and the moment a write can execute unattended
  that becomes a way to send mail from the account owner's address.
- **The payload a human sees is the payload that executes.** Recipients, thread, issue type and
  transition are all resolved *before* the pause, so nothing is left to be decided after approval.
  Edit the wording and the edited version is what goes out — both versions are kept.
- **Writes execute exactly once.** The approval enqueues a distinct job; the agent loop never
  performs the side effect. Each action row carries a derived idempotency key and a one-way status
  lifecycle, and execution is a compare-and-set on that row *before* the upstream call — so a
  retried job finds the row already claimed and sends nothing.
- **Writes are opt-in per source, per user, and never available on the demo workspace.** A user
  who has not enabled writes has no write tool in their registry at all, so the model cannot name
  one. The demo workspace is somebody's real Jira and real mailbox; a signed-in stranger cannot
  propose against it, let alone execute.

Waiting costs nothing: a paused run holds no worker and no connection — its whole state is
Postgres rows, and a decision enqueues a resume that rebuilds the agent's transcript from the run
event log and continues from the iteration it stopped at. Undecided proposals expire after
`ACTION_TTL` and the run is resumed and told so, rather than waiting forever.

The **Actions** page is the audit trail: every proposal, the decision, who made it and when,
whether the payload was edited, and what the upstream system returned. Read-only by design — an
executed write cannot be undone, so the record is the recourse.

## FAQ

**Why River and not Redis/Celery-style queues?** Agent runs are long, fallible jobs — they need retries with backoff, bounded concurrency, and at-least-once execution. River provides all of that on Postgres with *transactional enqueue*: the chat message insert and the job enqueue commit atomically, so there is no window where a message exists but its run was lost. One fewer system to operate, and the queue is inspectable with SQL.

**Why pgvector and not Pinecone/Weaviate?** At demo-to-startup scale, vector search next to the relational data wins: one query can join chunk embeddings against document metadata, permissions, and freshness. Retrieval is behind an interface; if the corpus ever hits tens of millions of vectors, a dedicated store is a bounded swap, not a rewrite.

**Why no agent framework?** The orchestrator loop — decide, call a tool, observe, compact context when it grows, stop when the answer is supported — is a few hundred lines of straight-line Go. Owning it means owning the failure surface: deduplication of repeated tool calls, honest failure when every source is down, token budgets, and a complete event log. Frameworks hide exactly the parts that need to be visible here.

**How does human-in-the-loop work?** It is a queue feature, and it is what the run event log was built for: the log is complete enough to reconstruct the agent's transcript at any point, so pausing is just persisting. A proposed write moves the run to `awaiting_approval` with the pending action stored, the worker is released, and a decision enqueues a resume job that rebuilds the transcript from the events and continues from the iteration it stopped at — iterations, token totals and evidence all carried over, recovered from the log rather than from a second source of truth. `ReconstructTranscript` is production code, not a test helper, precisely because resuming a run and replaying one are the same operation. The same mechanism would gate mid-run clarifying questions.

**How does it scale?** The API server and queue workers are stateless and scale horizontally as-is. The measured bottlenecks have cheap upgrade paths that don't change the architecture: SSE polling → Postgres LISTEN/NOTIFY, River → Kafka if job volume demands it, pgvector → dedicated vector store past ~10M vectors, trace events → OTel + columnar storage.

## What comes next

- **Guardrails** — prompt-injection checks on retrieved content, output faithfulness check before answering
- **CI eval gates** — run the eval suite against recorded baselines on every PR; fail on regression
- **Persistent memory** — post-run extraction of durable facts, embedded and retrieved into future runs
- **Answer feedback** — thumbs-up/down on answers feeding the eval set
- **MCP** — reimplement the tool layer as MCP servers behind the same tool interface
- **Multi-tenancy & hosted deploy** — org scoping, per-tenant rate limits, hosted Postgres (Neon) + Go binary + Vercel frontend
