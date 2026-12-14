# <img src="frontend/public/logo.svg" width="36" height="36" align="top" alt=""> Crossread

**An AI analyst that answers questions across Jira, Notion and Gmail, and cites every claim.**

Ask *"Why was the payment integration delayed and how did it affect the launch date?"* and Crossread investigates on its own. It reads the blocked tickets in Jira, finds the vendor named only in a Notion plan, digs the root cause out of a Gmail thread, and returns the full chain with a citation for every claim. You can watch each step live as it happens.

**Live:** https://cortex-seven-flax.vercel.app (sign in with Google or email, bring your own OpenAI key)

![Crossread answering a question with its tool calls and citations](docs/screenshot.jpg)

## Highlights

- **Hand-written agent loop in Go.** Plan, call a tool, observe, repeat, with no agent framework. It handles repeated tool calls, token budgets, context compaction, and failing honestly when every source is down.
- **Fully traceable runs.** Every LLM call, tool call and retrieved document is stored as an event stream and streamed to the browser over SSE. The trace panel shows the agent move from Jira to Notion to Gmail, and any finished run can be replayed step by step.
- **Answers it can't support are refused, not invented.** Measured by a 20-case evaluation suite: correctness 55% → **85%**, faithfulness 70% → **95%**, and zero made-up answers on the negative cases.
- **Human-approved write actions.** Crossread can send email, update Jira and edit Notion, but only after a person approves the exact payload. The paused run holds no worker, resumes from its event log, and each write runs exactly once.
- **One binary, one database.** The API server, job queue and agent run in a single Go process. One Postgres holds the relational data, the vectors (pgvector) and the job queue (River).

## Architecture

```mermaid
flowchart LR
    subgraph Browser
        UI["Next.js chat UI<br/>+ live trace panel"]
    end
    subgraph GoBinary["One Go binary"]
        API["API server (Chi)"]
        Q["River job queue"]
        AG["Agent orchestrator<br/>(plan → tool call → observe, iterate)"]
        TOOLS["Tools: Jira · Notion · Gmail<br/>+ knowledge base (pgvector)"]
    end
    subgraph Postgres["One Postgres"]
        REL["relational data"]
        VEC["vectors (pgvector)"]
        JOBS["job queue"]
    end
    EXT["Jira Cloud · Notion · Gmail APIs"]
    LLM["OpenAI"]

    UI -- "POST /api/chat" --> API
    API -- "enqueue run" --> Q
    Q --> AG
    AG <--> TOOLS
    TOOLS <--> EXT
    AG <--> LLM
    AG -- "run events" --> REL
    API -- "SSE stream" --> UI
    Q --- JOBS
    TOOLS --- VEC
```

A chat message enqueues an agent run. A River worker runs the loop: the model picks the next tool, Crossread runs it and feeds the result back, and this repeats until the answer is supported or the agent honestly can't answer. Every tool result carries evidence metadata, so citations point at real Jira issues, Notion pages and Gmail messages.

## Evaluation

A 20-case ground-truth suite (single-hop, multi-hop, cross-source and negative cases), graded by LLM judges plus mechanical checks:

| metric | baseline | after tuning | threshold |
|---|---|---|---|
| correctness | 55% | **85%** | ≥ 80% ✓ |
| faithfulness | 70% | **95%** | ≥ 85% ✓ |
| negative honesty | 3/3 | **3/3** | zero hallucinated answers ✓ |
| citation source accuracy | 85% | 75% | informative |
| citation support | 60% | 65% | informative |
| efficiency | 80% | 90% | informative |

These are single-run numbers from a suite that was also used for tuning, with about ±10 points of run-to-run variance. Every run is stored keyed by git SHA, so regressions show up. A full pass costs about $2 in OpenAI spend.

## Tech stack

- **Backend:** Go, Chi, pgx + sqlc, goose migrations, River job queue, openai-go
- **Data:** PostgreSQL 16 with pgvector
- **Frontend:** Next.js, TypeScript, Tailwind
- **Integrations:** Jira Cloud, Notion and Gmail APIs (one-click OAuth connect for Jira and Notion), Google or email/password sign-in, reset emails over SMTP or Brevo
- **Testing:** table-driven Go tests, frontend tests, GitHub Actions CI, LLM-judged eval suite

## Running locally

### Prerequisites

The quickstart takes about 15 minutes **once you have these in hand** (allow an evening if you're creating them from scratch). **[`setup.md`](docs/setup.md) is the click-by-click guide to obtaining every credential below**, including what goes wrong and why:

- **Docker + Docker Compose**, **Go 1.26+**, **Node 20+**, `make`
- **OpenAI API key** — the server uses it for embeddings/indexing; each signed-in user additionally adds their own key in the UI for chat (bring-your-own-key)
- **Jira** — an Atlassian Cloud site (free plan works) with the Jira product installed, plus an API token from id.atlassian.com
- **Notion** — a free workspace with an internal integration (notion.so/my-integrations); share a parent page with the integration
- **Google Cloud project** with the Gmail API enabled and an OAuth consent screen in **Testing** mode (your demo Google account listed as a test user), holding **two OAuth clients**:
  - a **Desktop** client — used once by `make gmail-auth` to seed and read the demo mailbox (scopes: `gmail.readonly`, `gmail.insert`, `gmail.labels`)
  - a **Web application** client — user sign-in, with redirect URIs `http://localhost:8080/api/auth/google/callback` and `http://localhost:8080/api/connections/gmail/callback`
- A Gmail account you're comfortable seeding ~16 fixture emails into (they're labeled, backdated, and stay in your mailbox)

Write actions need two extra scopes (`gmail.send`, `gmail.compose` for drafts) and are off until you enable them per source — see [Write actions](docs/design.md#write-actions).

### Quickstart

```bash
git clone https://github.com/satyam-code45/crossread.git && cd crossread
cp .env.example .env       # fill in the keys — every variable is documented in the file
docker compose up -d       # Postgres 16 + pgvector on :5432
make migrate               # application schema + job-queue schema
make gmail-auth            # one-time OAuth consent for the demo mailbox (Desktop client)
make seed                  # load the fixture corpus into Jira, Notion, and Gmail
make dev                   # API server + queue workers on :8080
make web                   # (second terminal) frontend on :3000
make index                 # (once the server is up) crawl + embed the corpus into the knowledge base
```

Notes on `.env`: the Jira, Notion and Gmail credentials are **optional** — they configure the *demo workspace*, a read-only showcase users can opt into. Leave them out and Crossread runs bring-your-own-sources: every user connects their own Jira, Notion and Gmail in the app, and a new account connects one before it can ask anything. The quickstart above configures a demo because it is the fastest way to see the agent work.

With a demo configured, `JIRA_PROJECTS` and `GMAIL_QUERY_SCOPE` become required and pin it to your demo projects and the fixture label, so a signed-in user can never reach data outside the demo set. `AUTH_API_TOKEN` must be set too: `make index` authenticates with it, so an empty value fails the last step. Put your own Google address in `AUTH_ALLOWED_EMAILS` and add it as a consent-screen test user — leaving it empty admits **any** Google account, gated only by your consent screen's test-user list, and a demo workspace is somebody's real Jira and real mailbox.

Then in the browser at **http://localhost:3000**:

1. You land on **/login** → *Continue with Google*, or sign up with email (reset links need `SMTP_*` or `BREVO_API_KEY` set)
2. Chat is locked until you add your own OpenAI key under **Settings** (*Validate & save* — stored encrypted, only the last 4 digits ever come back)
3. Go to **Connections** and tick **Use demo workspace** — a new account starts with nothing connected and searches nothing until you either connect a source or opt into the demo. With the demo on you investigate the seeded corpus across all three sources plus the knowledge base. (Connecting your own Jira/Notion/Gmail switches your runs to *only* your sources — never a mix.)
4. Back on **Chat**, ask away.
5. Watch the trace panel on the right while a run is live: every tool call, its arguments, latency, and what came back.

Then try the questions in the [demo script](docs/demo.md).

### Development commands

```bash
make check       # full gate: build + vet + tests (backend + frontend)
make test        # backend tests (integration tests need the compose Postgres)
make eval        # run the eval suite (spends OpenAI tokens)
make seed-plan   # show what `make seed` would write, without writing
```

SQL lives in `backend/db/queries` (sqlc) and `backend/db/migrations` (goose). Logging is stdlib `slog`. Tests are table-driven.

Credential setup is documented in [`setup.md`](docs/setup.md); the demo script with expected behaviour notes is in [`demo.md`](docs/demo.md).

## Documentation

- [Design notes](docs/design.md): why no framework, Redis or Pinecone, how write approval works, and how it scales
- [Credential setup](docs/setup.md): step by step for OpenAI, Jira, Notion and Google
- [Demo script](docs/demo.md): three questions of increasing difficulty with expected answers
- [Deployment](docs/deploy.md): Neon, Render and Vercel

## License

[MIT](LICENSE)
