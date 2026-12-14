// Package agent holds the orchestrator: the loop that answers a question by
// investigating with tools. Tool failures, bad arguments, timeouts and oversized
// results become observations the model can recover from, never a crashed run.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"cortex/internal/llm"
	"cortex/internal/store"
	"cortex/internal/tools"
)

const (
	// DefaultMaxIterations bounds one investigation and so caps a run's cost.
	DefaultMaxIterations = 12

	DefaultToolTimeout = 15 * time.Second

	// totalOutageThreshold is how many consecutive failed executions, with zero
	// successes in the run, fail the run outright (~8 upstream tries counting
	// retries). One success anywhere disables the guard.
	totalOutageThreshold = 4

	// DefaultMaxToolContentChars is the per-result budget (~4k tokens). Results
	// are re-sent every iteration, so unbounded ones compound.
	DefaultMaxToolContentChars = 16000

	// headFraction of the budget is kept verbatim before the overflow is
	// summarized; the head holds the useful specifics.
	headFraction = 0.6

	// maxSummarizerInputChars caps the overflow sent to the utility model
	// (~30k tokens). Only guards pathological results against a context-length
	// rejection.
	maxSummarizerInputChars = 120000

	// DefaultContextTokenBudget is the estimated transcript size that triggers
	// compaction. Mirrors config.DefaultContextTokenBudget.
	DefaultContextTokenBudget = 80000

	// estimateCharsPerToken: used instead of the provider's InputTokens, which
	// lags one turn and would miss the observations just appended.
	estimateCharsPerToken = 4

	// keepRecentToolMessages newest observations are never compacted, roughly
	// the whole latest iteration.
	keepRecentToolMessages = 4

	// compactMinChars: smaller observations are not worth a summarizer call.
	compactMinChars = 1000

	// compactHeadroomDivisor targets 90% of the budget so the next iteration
	// does not immediately re-trigger compaction.
	compactHeadroomDivisor = 10

	// compactFallbackChars is the hard cut used when the summarizer fails
	// during compaction; no second provider call.
	compactFallbackChars = 1000

	llmTimeout = 90 * time.Second

	// persistTimeout bounds the terminal write-back, which runs detached from the
	// job context so a shutdown cannot leave a run 'running'.
	persistTimeout = 10 * time.Second
)

// DB is the subset of *pgxpool.Pool the orchestrator needs.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Config configures an Orchestrator.
type Config struct {
	DB       DB
	Provider llm.Provider
	Registry *tools.Registry

	// ProviderForUser supplies each run's provider from the owner's stored key
	// (BYOK). ErrLLMKeyUnavailable fails the run; other errors are retried. No
	// fallback to Provider, so a missing key never bills the server. Nil: use Provider.
	ProviderForUser func(ctx context.Context, userID uuid.UUID) (llm.Provider, error)

	// RegistryForUser supplies each run's registry from the owner's connections:
	// full demo registry or only connected sources, never a mix. ErrNoUsableSources
	// fails the run (with an empty registry for the trace); other errors are
	// retried. Nil: use Registry.
	RegistryForUser func(ctx context.Context, userID uuid.UUID) (*tools.Registry, Sources, error)

	// Model is the reasoning model driving the loop.
	Model string
	// UtilityModel is the cheaper model used to summarize oversized results.
	UtilityModel string

	MaxIterations       int
	ToolTimeout         time.Duration
	MaxToolContentChars int

	// WritesPerUserPerHour caps writes executed or in flight per user per hour,
	// enforced at proposal time so the model can explain it. Zero disables.
	WritesPerUserPerHour int
	// ContextTokenBudget caps the estimated transcript size before compaction.
	ContextTokenBudget int

	Logger *slog.Logger
	// Now is injectable so tests can pin the prompt's date.
	Now func() time.Time
}

// Sources reports which workspace a run's tools reach (demo or connected). It is
// recorded on run_started.
type Sources struct {
	Mode      string   // ModeDemo or ModeUser
	Connected []string // sorted source names; empty in an unrestricted demo run
	// Chosen is set when the question was limited to a subset; Connected then
	// lists what was kept.
	Chosen bool
}

// Workspace modes for Sources.Mode.
const (
	ModeDemo = "demo"
	ModeUser = "user"
)

// Orchestrator runs agent loops.
type Orchestrator struct {
	db              DB
	provider        llm.Provider
	providerForUser func(ctx context.Context, userID uuid.UUID) (llm.Provider, error)
	registryForUser func(ctx context.Context, userID uuid.UUID) (*tools.Registry, Sources, error)
	registry        *tools.Registry

	model        string
	utilityModel string

	maxIterations       int
	toolTimeout         time.Duration
	maxToolContentChars int
	contextTokenBudget  int

	writesPerUserPerHour int

	logger *slog.Logger
	now    func() time.Time
}

// New validates the configuration and builds an Orchestrator.
func New(cfg Config) (*Orchestrator, error) {
	if cfg.DB == nil {
		return nil, errors.New("agent: DB is required")
	}
	// Need one of each pair (fallback or per-user factory), not both: BYOK
	// servers have no shared provider, and non-demo servers no shared registry.
	if cfg.Provider == nil && cfg.ProviderForUser == nil {
		return nil, errors.New("agent: one of Provider or ProviderForUser is required")
	}
	if cfg.Registry == nil && cfg.RegistryForUser == nil {
		return nil, errors.New("agent: one of Registry or RegistryForUser is required")
	}
	if cfg.Model == "" {
		return nil, errors.New("agent: Model is required")
	}

	o := &Orchestrator{
		db:                  cfg.DB,
		provider:            cfg.Provider,
		providerForUser:     cfg.ProviderForUser,
		registryForUser:     cfg.RegistryForUser,
		registry:            cfg.Registry,
		model:               cfg.Model,
		utilityModel:        cfg.UtilityModel,
		maxIterations:       cfg.MaxIterations,
		toolTimeout:         cfg.ToolTimeout,
		maxToolContentChars: cfg.MaxToolContentChars,
		contextTokenBudget:  cfg.ContextTokenBudget,

		writesPerUserPerHour: cfg.WritesPerUserPerHour,

		logger: cfg.Logger,
		now:    cfg.Now,
	}
	if o.utilityModel == "" {
		o.utilityModel = cfg.Model
	}
	if o.maxIterations <= 0 {
		o.maxIterations = DefaultMaxIterations
	}
	if o.toolTimeout <= 0 {
		o.toolTimeout = DefaultToolTimeout
	}
	if o.maxToolContentChars <= 0 {
		o.maxToolContentChars = DefaultMaxToolContentChars
	}
	if o.contextTokenBudget <= 0 {
		o.contextTokenBudget = DefaultContextTokenBudget
	}
	if o.logger == nil {
		o.logger = slog.Default()
	}
	if o.now == nil {
		o.now = time.Now
	}
	return o, nil
}

// runState is the mutable state of one investigation.
type runState struct {
	runID          uuid.UUID
	conversationID uuid.UUID
	// ownerID funds completion calls when BYOK is on.
	ownerID uuid.UUID
	// provider is the owner's (BYOK) or the orchestrator-wide one.
	provider llm.Provider
	// registry is the demo registry or the owner's sources, never a mix.
	registry *tools.Registry
	// sources is recorded on run_started.
	sources Sources
	started time.Time

	// messages is the transcript as the model sees it.
	messages []llm.Message
	system   string

	// cache holds results already produced this run, keyed by tool name and
	// canonical arguments; models often re-issue identical calls. Evidence is
	// cached too so a cache hit's tool_calls row stays truthful. It keeps the
	// original observation even after compaction, so a repeat call recovers the
	// full result as a new, replayable tool message.
	cache map[string]cachedResult

	// compacted marks tool messages (by ToolCallID) already rewritten, so a
	// summary is never re-summarized.
	compacted map[string]bool

	// checked: the completeness check fires at most once per run.
	checked bool

	// toolSuccesses counts usable observations, including cache hits.
	toolSuccesses int
	// consecutiveToolFailures counts execution failures in a row. Validation
	// failures are the model's fault and neither increment nor reset it.
	consecutiveToolFailures int

	// pending collects writes proposed this iteration; non-empty at iteration end
	// pauses the run. Collected per iteration so one request can propose
	// several writes and the human sees all of them.
	pending []pausedAction

	// reported holds action ids whose decision was already fed back, so a second
	// resume does not repeat it.
	reported map[uuid.UUID]bool

	// resumeInjection is the decision turn a resumed run opens with. Passed
	// through generate so it lands in the event payload and replay is exact.
	resumeInjection []llm.Message

	iterations   int
	toolCalls    int
	inputTokens  int
	outputTokens int
}

// errPaused is returned by investigate when the loop stopped for human approval.
// It travels the error path but must not fail the run or the River job.
var errPaused = errors.New("agent: run paused for human approval")

// cachedResult is a tool result already produced this run.
type cachedResult struct {
	observation string
	evidence    []tools.EvidenceItem
	summary     string
}

// Run executes the agent loop for one queued run. Ordinary failures are recorded
// as 'failed' and return nil (retrying would only spend money again); an error
// means the failure could not be recorded.
func (o *Orchestrator) Run(ctx context.Context, runID uuid.UUID) error {
	env, found, err := o.resolveEnvironment(ctx, runID)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	state, ok, err := o.begin(ctx, runID, env.ownerID, env.registry, env.sources)
	if err != nil {
		return err
	}
	if !ok {
		// Already in a terminal state: a retried job, or a duplicate enqueue.
		o.logger.Info("agent: run already finished, skipping", "run_id", runID)
		return nil
	}

	return o.drive(ctx, state, env.noSourcesErr)
}

// runEnvironment is what a run needs resolved before it is claimed.
type runEnvironment struct {
	ownerID  uuid.UUID
	registry *tools.Registry
	sources  Sources
	// noSourcesErr: the owner has connections but all are broken. The run is
	// still claimed and failed so its trace records the attempt.
	noSourcesErr error
}

// resolveEnvironment resolves a run's owner and tool registry. Shared with resume
// so both build the same tool list as recorded on run_started. found is false
// when the run row is gone.
func (o *Orchestrator) resolveEnvironment(ctx context.Context, runID uuid.UUID) (runEnvironment, bool, error) {
	// Resolved before the claim because run_started (emitted inside the claim
	// transaction) records the registry. The rows read here are immutable.
	var ownerID uuid.UUID
	var chosen []string
	err := o.withTx(ctx, func(q store.Querier) error {
		owner, err := q.GetAgentRunOwner(ctx, runID)
		if err != nil {
			return fmt.Errorf("resolve run owner: %w", err)
		}
		ownerID = owner
		chosen, err = q.GetAgentRunSources(ctx, runID)
		if err != nil {
			return fmt.Errorf("resolve run sources: %w", err)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Orphaned job (e.g. a reseed cascaded the run away). Retrying cannot help.
		o.logger.Warn("agent: run no longer exists, skipping", "run_id", runID)
		return runEnvironment{}, false, nil
	}
	if err != nil {
		return runEnvironment{}, false, fmt.Errorf("resolve owner for run %s: %w", runID, err)
	}

	// ErrNoUsableSources and ErrNoSources are permanent: claim and fail the run
	// honestly, never substitute demo data. Other errors go back to River.
	// Misclassifying a transient error as permanent leaves the run unclaimed
	// while River retries and the event stream waits forever.
	env := runEnvironment{ownerID: ownerID, registry: o.registry, sources: Sources{Mode: ModeDemo}}
	if o.registryForUser != nil {
		reg, src, err := o.registryForUser(ctx, ownerID)
		if err != nil && !errors.Is(err, ErrNoUsableSources) && !errors.Is(err, ErrNoSources) {
			return runEnvironment{}, false, fmt.Errorf("resolve tool registry for run %s: %w", runID, err)
		}
		// connections.ForUser returns a nil registry with ErrNoSourcesConnected;
		// run_started reads tool names off it, so use an empty one, not nil.
		if reg == nil {
			empty, regErr := tools.NewRegistry()
			if regErr != nil {
				return runEnvironment{}, false, fmt.Errorf("build empty registry for run %s: %w", runID, regErr)
			}
			reg = empty
		}
		env.registry, env.sources, env.noSourcesErr = reg, src, err
	}
	// Applied on the shared path so a resumed run gets exactly the same tools.
	if env.noSourcesErr == nil {
		env.registry, env.sources, env.noSourcesErr = restrictSources(env.registry, env.sources, chosen)
	}
	return env, true, nil
}

// drive runs a claimed run to a terminal state or a pause. Shared with resume:
// a resumed run is the same run with a rebuilt transcript.
func (o *Orchestrator) drive(ctx context.Context, state *runState, noSourcesErr error) error {
	runID := state.runID

	if noSourcesErr != nil {
		// Different remedies: reconnect broken sources vs connect one.
		reason := "your connected sources need attention — reconnect them on the Connections page"
		if errors.Is(noSourcesErr, ErrNoSources) {
			reason = "this question had no sources to search — connect a source on the Connections page, or switch on the demo workspace"
		}
		if errors.Is(noSourcesErr, ErrNoChosenSources) {
			reason = "none of the sources chosen for this question is available — pick another, or connect it on the Connections page"
		}
		o.logger.Error("agent: run has no usable sources", "run_id", runID, "error", noSourcesErr)
		if failErr := o.fail(ctx, state, reason); failErr != nil {
			return fmt.Errorf("record failed run %s: %w", runID, failErr)
		}
		return nil
	}

	// Resolved after the claim. ErrLLMKeyUnavailable fails the run without
	// retry; anything else is transient and retried, so a DB blip never tells a
	// valid-key user to add a key.
	state.provider = o.provider
	if o.providerForUser != nil {
		provider, err := o.providerForUser(ctx, state.ownerID)
		switch {
		case errors.Is(err, ErrLLMKeyUnavailable):
			o.logger.Error("agent: run has no usable llm key", "run_id", runID, "error", err)
			if failErr := o.fail(ctx, state, "llm key required — add your API key in Settings"); failErr != nil {
				return fmt.Errorf("record failed run %s: %w", runID, failErr)
			}
			return nil
		case err != nil:
			return fmt.Errorf("resolve provider for run %s: %w", runID, err)
		}
		state.provider = provider
	}

	answer, forced, err := o.investigate(ctx, state)
	if errors.Is(err, errPaused) {
		// Not a failure: pause releases the worker, and a decision enqueues a fresh
		// job that rebuilds the loop from the event log.
		return o.pause(ctx, state)
	}
	if err != nil {
		reason := safeReason(err)
		o.logger.Error("agent: run failed", "run_id", runID, "error", err)
		if failErr := o.fail(ctx, state, reason); failErr != nil {
			return fmt.Errorf("record failed run %s: %w", runID, failErr)
		}
		return nil
	}

	// The citation pass cannot fail the run: it degrades to the uncited draft.
	cited := o.cite(ctx, state, answer)

	if err := o.complete(ctx, state, cited, forced); err != nil {
		// Still drive to a terminal state: a 'running' row with no finished_at
		// looks in flight forever.
		o.logger.Error("agent: failed to persist answer", "run_id", runID, "error", err)
		if failErr := o.fail(ctx, state, "failed to persist answer"); failErr != nil {
			return fmt.Errorf("record persist failure for run %s: %w", runID, failErr)
		}
	}
	return nil
}

// ErrLLMKeyUnavailable marks a ProviderForUser failure that will not heal on
// retry (no key, undecryptable key, unsupported provider).
var ErrLLMKeyUnavailable = errors.New("agent: llm key unavailable")

// ErrNoUsableSources marks a RegistryForUser result where the owner has
// connections but all are broken. Permanent: the user must reconnect.
var ErrNoUsableSources = errors.New("agent: no usable sources")

// ErrNoSources marks an owner with nothing connected and no demo workspace.
// Permanent, like ErrNoUsableSources, but the remedy is "connect something".
// Lives here because connections imports agent (connections.ErrNoSourcesConnected
// wraps it).
var ErrNoSources = errors.New("agent: no sources connected")

// providerError marks an error from the LLM provider so it goes through
// llm.SafeErrorMessage instead of being reported verbatim.
type providerError struct{ err error }

func (e *providerError) Error() string { return e.err.Error() }
func (e *providerError) Unwrap() error { return e.err }

// safeReason renders an error as a short reason safe to persist. Only provider
// errors go through llm.SafeErrorMessage; its catch-all would blame the LLM for
// our own failures (e.g. Postgres).
func safeReason(err error) string {
	var provider *providerError
	if errors.As(err, &provider) {
		return llm.SafeErrorMessage(provider.err)
	}
	// Errors from this package carry no URLs or credentials.
	return err.Error()
}

// begin claims the run, loads its conversation, and opens the transcript in one
// transaction, so a run is fully started or not at all. The registry is resolved
// by the caller, keeping credential round trips out of the transaction.
func (o *Orchestrator) begin(ctx context.Context, runID, ownerID uuid.UUID, registry *tools.Registry, sources Sources) (*runState, bool, error) {
	state := &runState{
		runID:     runID,
		ownerID:   ownerID,
		registry:  registry,
		sources:   sources,
		started:   o.now(),
		cache:     make(map[string]cachedResult),
		compacted: make(map[string]bool),
	}

	claimed := true
	err := o.withTx(ctx, func(q store.Querier) error {
		run, err := q.StartAgentRun(ctx, runID)
		if errors.Is(err, pgx.ErrNoRows) {
			claimed = false
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim run: %w", err)
		}
		state.conversationID = run.ConversationID

		history, err := q.ListMessagesByConversation(ctx, run.ConversationID)
		if err != nil {
			return fmt.Errorf("list conversation messages: %w", err)
		}
		// The question is already the last row (inserted with the job enqueue).
		state.messages = make([]llm.Message, 0, len(history))
		recorded := make([]eventMessage, 0, len(history))
		for _, m := range history {
			state.messages = append(state.messages, llm.Message{Role: llm.Role(m.Role), Content: m.Content})
			recorded = append(recorded, eventMessage{Role: m.Role, Content: m.Content})
		}

		// canWrite comes from the registry so the prompt matches the tools sent.
		state.system = buildSystemPrompt(o.now().UTC().Format("2006-01-02"),
			state.registry.Names(), state.sources, len(state.registry.WriteNames()) > 0)

		return appendEvent(ctx, q, runID, EventRunStarted, runStartedPayload{
			ConversationID: run.ConversationID,
			Query:          run.Query,
			Model:          o.model,
			MaxIterations:  o.maxIterations,
			SystemPrompt:   state.system,
			Tools:          state.registry.Names(),
			Sources: sourcesPayload{
				Mode:      state.sources.Mode,
				Connected: connectedOrEmpty(state.sources.Connected),
				Chosen:    state.sources.Chosen,
			},
			History: recorded,
		})
	})
	if err != nil {
		return nil, false, fmt.Errorf("begin run %s: %w", runID, err)
	}
	return state, claimed, nil
}

// investigate is the loop. forced reports that the answer was forced by the
// iteration cap.
func (o *Orchestrator) investigate(ctx context.Context, state *runState) (answer string, forced bool, err error) {
	definitions := state.registry.Definitions()

	// pending is the turn to inject on the next generation; routing it through
	// generate keeps transcript and event log in step. A resumed run starts with
	// the human's decisions here, so replay includes them.
	pending := state.resumeInjection
	state.resumeInjection = nil
	// Explicit flag: a completeness check also opens with an injected turn.
	resuming := len(pending) > 0

	// A resumed run continues its iteration count; waiting costs no iterations.
	for iteration := state.iterations + 1; iteration <= o.maxIterations; iteration++ {
		state.iterations = iteration

		// Compact before the generation that would pay for an oversized transcript.
		if err := o.compactIfNeeded(ctx, state, iteration); err != nil {
			return "", false, err
		}

		purpose := PurposeAgentLoop
		switch {
		case resuming:
			purpose = PurposeResume
		case len(pending) > 0:
			purpose = PurposeCompletenessCheck
		}
		resp, err := o.generate(ctx, state, iteration, purpose, definitions, pending...)
		pending = nil
		resuming = false
		if err != nil {
			return "", false, err
		}

		if len(resp.ToolCalls) == 0 {
			if strings.TrimSpace(resp.Text) != "" {
				if !state.checked {
					// First answer: review it against the question. The draft is
					// queued as an injection, not appended, so it also lands in an
					// event payload and replay stays exact.
					state.checked = true
					pending = []llm.Message{
						{Role: llm.RoleAssistant, Content: resp.Text},
						{Role: llm.RoleUser, Content: completenessCheckInstruction},
					}
					continue
				}
				return resp.Text, false, nil
			}
			// Empty completion is a transient provider outcome: spend another
			// iteration rather than give up. The loop bound prevents spinning.
			o.logger.Warn("agent: model returned neither text nor tool calls",
				"run_id", state.runID, "iteration", iteration)
			continue
		}

		// The provider requires every tool message to answer a visible tool call,
		// so the assistant turn goes first.
		state.messages = append(state.messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})

		for _, call := range resp.ToolCalls {
			observation, err := o.runTool(ctx, state, iteration, call)
			if err != nil {
				// Only bookkeeping failures; tool failures are observations.
				return "", false, err
			}
			state.messages = append(state.messages, llm.Message{
				Role:       llm.RoleTool,
				Content:    observation,
				ToolCallID: call.ID,
			})
			state.toolCalls++

			// Checked after the failed call is recorded so the trace shows what
			// was tried. The error text is ours, safe to persist verbatim.
			if state.toolSuccesses == 0 && state.consecutiveToolFailures >= totalOutageThreshold {
				return "", false, fmt.Errorf(
					"agent: external sources unreachable: %d consecutive tool failures and no successful tool call",
					state.consecutiveToolFailures)
			}
		}

		// Pause only after every call of the iteration is recorded, so the person
		// deciding sees all proposed writes, not just the first.
		if len(state.pending) > 0 {
			return "", false, errPaused
		}
	}

	// Cap reached or model stalled: force an answer with no tools. The
	// transcript is longest here, so compact once more first.
	if err := o.compactIfNeeded(ctx, state, state.iterations); err != nil {
		return "", false, err
	}

	// Queued turns go first. A resumed run already at its cap never ran the loop
	// body, so the human's decisions are still in pending and must precede the
	// forced instruction.
	closing := append(pending, llm.Message{Role: llm.RoleUser, Content: forcedAnswerInstruction})
	resp, err := o.generate(ctx, state, state.iterations, PurposeFinalAnswer, nil, closing...)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(resp.Text) == "" {
		return "", false, errors.New("agent: model produced no answer")
	}
	return resp.Text, true, nil
}

// generate makes one provider call, recording an llm_calls row and an llm_call
// event, and accumulating token totals.
func (o *Orchestrator) generate(
	ctx context.Context,
	state *runState,
	iteration int,
	purpose string,
	definitions []llm.ToolDef,
	injected ...llm.Message,
) (llm.Response, error) {
	model := o.model
	if purpose == PurposeToolOutputSummary {
		model = o.utilityModel
	}

	// Injected turns are appended only here so the transcript and event log can
	// never diverge.
	state.messages = append(state.messages, injected...)

	callCtx, cancel := context.WithTimeout(ctx, llmTimeout)
	defer cancel()

	request := llm.Request{Model: model, System: state.system, Messages: state.messages}

	start := o.now()
	var (
		resp llm.Response
		err  error
	)
	if len(definitions) > 0 {
		resp, err = state.provider.GenerateWithTools(callCtx, request, definitions)
	} else {
		resp, err = state.provider.Generate(callCtx, request)
	}
	latency := o.now().Sub(start)
	if err != nil {
		return llm.Response{}, &providerError{err: fmt.Errorf("%s generation: %w", purpose, err)}
	}

	state.inputTokens += resp.InputTokens
	state.outputTokens += resp.OutputTokens

	if err := o.recordLLMCall(ctx, state, iteration, purpose, model, request, resp, latency, injected); err != nil {
		return llm.Response{}, err
	}
	return resp, nil
}

// summarize compresses one piece of tool output in a call outside the run
// transcript. purpose is recorded on the llm_calls row.
func (o *Orchestrator) summarize(ctx context.Context, state *runState, iteration int, purpose, overflow string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, llmTimeout)
	defer cancel()

	request := llm.Request{
		Model:  o.utilityModel,
		System: summarizeInstruction,
		Messages: []llm.Message{{
			Role:    llm.RoleUser,
			Content: overflow,
		}},
	}

	start := o.now()
	resp, err := state.provider.Generate(callCtx, request)
	latency := o.now().Sub(start)
	if err != nil {
		return "", &providerError{err: fmt.Errorf("summarize tool output: %w", err)}
	}

	state.inputTokens += resp.InputTokens
	state.outputTokens += resp.OutputTokens

	if err := o.recordLLMCall(ctx, state, iteration, purpose,
		o.utilityModel, request, resp, latency, nil); err != nil {
		return "", err
	}
	return resp.Text, nil
}

// estimateTokens approximates a transcript's size (system prompt, content and
// tool-call arguments). Pure, so the context guard is deterministic.
func estimateTokens(system string, messages []llm.Message) int {
	chars := len(system)
	for _, m := range messages {
		chars += len(m.Content)
		for _, tc := range m.ToolCalls {
			chars += len(tc.Name) + len(tc.Arguments)
		}
	}
	return chars / estimateCharsPerToken
}

// compactIfNeeded brings the transcript under the token budget by replacing the
// oldest tool observations with summaries. Each rewrite is recorded as a
// context_compaction event with the full replacement text, so replay stays exact.
func (o *Orchestrator) compactIfNeeded(ctx context.Context, state *runState, iteration int) error {
	before := estimateTokens(state.system, state.messages)
	if before <= o.contextTokenBudget {
		return nil
	}
	target := o.contextTokenBudget - o.contextTokenBudget/compactHeadroomDivisor

	// Compactable tool messages, oldest first: not recent, not already compacted.
	var toolIndices []int
	for i, m := range state.messages {
		if m.Role == llm.RoleTool && !state.compacted[m.ToolCallID] {
			toolIndices = append(toolIndices, i)
		}
	}
	if len(toolIndices) > keepRecentToolMessages {
		toolIndices = toolIndices[:len(toolIndices)-keepRecentToolMessages]
	} else {
		toolIndices = nil
	}

	estimate := before
	var entries []compactionEntry
	for _, i := range toolIndices {
		if estimate <= target {
			break
		}
		content := state.messages[i].Content
		originalChars := len([]rune(content))
		if originalChars < compactMinChars {
			continue
		}

		// Same input cap as fitToContext, to avoid a doomed context-length call.
		summarizerInput := content
		if inputRunes := []rune(summarizerInput); len(inputRunes) > maxSummarizerInputChars {
			summarizerInput = string(inputRunes[:maxSummarizerInputChars])
		}

		summary, err := o.summarize(ctx, state, iteration, PurposeContextCompaction, summarizerInput)
		if err != nil || strings.TrimSpace(summary) == "" {
			// Deterministic hard cut while the provider is degraded. The event
			// carries the replacement verbatim, so replay is unaffected.
			if err != nil {
				o.logger.Warn("agent: compaction summarization failed, hard-cutting instead",
					"run_id", state.runID, "error", err)
			}
			runes := []rune(content)
			cut := min(compactFallbackChars, len(runes))
			summary = string(runes[:cut]) + "\n[…the rest of this result was dropped during compaction]"
		}

		// Re-fenced as untrusted (derived from third-party text). The marker line
		// tells the model the observation is lossy.
		replacement := fence("tool_result", ` compacted="true"`, "untrusted",
			fmt.Sprintf("[compacted: summary of an earlier tool result, %d chars original]\n%s",
				originalChars, summary))

		state.messages[i].Content = replacement
		state.compacted[state.messages[i].ToolCallID] = true
		entries = append(entries, compactionEntry{
			ToolCallID:    state.messages[i].ToolCallID,
			Content:       replacement,
			OriginalChars: originalChars,
		})
		estimate = estimateTokens(state.system, state.messages)
	}

	if len(entries) == 0 {
		// Nothing safe to shrink; the iteration cap still bounds the run.
		o.logger.Warn("agent: transcript over context budget but nothing compactable",
			"run_id", state.runID, "estimated_tokens", before, "budget", o.contextTokenBudget)
		return nil
	}

	after := estimateTokens(state.system, state.messages)
	o.logger.Info("agent: compacted transcript",
		"run_id", state.runID, "compacted", len(entries),
		"tokens_before", before, "tokens_after", after, "budget", o.contextTokenBudget)

	err := o.withTx(ctx, func(q store.Querier) error {
		return appendEvent(ctx, q, state.runID, EventContextCompaction, contextCompactionPayload{
			Iteration:    iteration,
			TokensBefore: before,
			TokensAfter:  after,
			Budget:       o.contextTokenBudget,
			Compactions:  entries,
		})
	})
	if err != nil {
		return fmt.Errorf("record context compaction: %w", err)
	}
	return nil
}

// recordLLMCall writes the llm_calls row and llm_call event for one generation.
func (o *Orchestrator) recordLLMCall(
	ctx context.Context,
	state *runState,
	iteration int,
	purpose, model string,
	request llm.Request,
	resp llm.Response,
	latency time.Duration,
	injected []llm.Message,
) error {
	latencyMS := int32(latency.Milliseconds())
	inputTokens := int32(resp.InputTokens)
	outputTokens := int32(resp.OutputTokens)

	calls := make([]eventToolCall, 0, len(resp.ToolCalls))
	for _, tc := range resp.ToolCalls {
		calls = append(calls, toEventToolCall(tc))
	}

	err := o.withTx(ctx, func(q store.Querier) error {
		if _, err := q.InsertLLMCall(ctx, store.InsertLLMCallParams{
			AgentRunID:   state.runID,
			Purpose:      purpose,
			Model:        model,
			InputTokens:  &inputTokens,
			OutputTokens: &outputTokens,
			LatencyMs:    &latencyMS,
		}); err != nil {
			return fmt.Errorf("insert llm call: %w", err)
		}
		return appendEvent(ctx, q, state.runID, EventLLMCall, llmCallPayload{
			Purpose:          purpose,
			Model:            model,
			Iteration:        iteration,
			InjectedMessages: toEventMessages(injected),
			MessageCount:     len(request.Messages),
			Text:             resp.Text,
			ToolCalls:        calls,
			InputTokens:      resp.InputTokens,
			OutputTokens:     resp.OutputTokens,
			LatencyMS:        latency.Milliseconds(),
		})
	})
	if err != nil {
		return fmt.Errorf("record llm call: %w", err)
	}
	return nil
}

// runTool resolves, validates and executes one tool call and returns the
// observation. Every tool failure becomes an observation; the error return is
// only for failing to record what happened.
func (o *Orchestrator) runTool(ctx context.Context, state *runState, iteration int, call llm.ToolCall) (string, error) {
	start := o.now()

	tool, found := state.registry.Get(call.Name)

	canonical, canonicalErr := tools.CanonicalJSON(call.Arguments)
	if err := o.withTx(ctx, func(q store.Querier) error {
		return appendEvent(ctx, q, state.runID, EventToolCallStarted, toolCallStartedPayload{
			Iteration:          iteration,
			ToolCallID:         call.ID,
			Tool:               call.Name,
			Arguments:          normalizeArgs(call.Arguments),
			CanonicalArguments: canonical,
		})
	}); err != nil {
		return "", fmt.Errorf("record tool call start: %w", err)
	}

	finish := func(observation, status, errText string, opts toolOutcome) (string, error) {
		latencyMS := o.now().Sub(start).Milliseconds()
		payload := toolCallFinishedPayload{
			Iteration:        iteration,
			ToolCallID:       call.ID,
			Tool:             call.Name,
			Observation:      observation,
			RawContentLength: opts.rawLength,
			Truncated:        opts.truncated,
			Summarized:       opts.summarized,
			EvidenceCount:    len(opts.evidence),
			Evidence:         toEventEvidence(opts.evidence),
			Status:           status,
			Error:            errText,
			CacheHit:         opts.cacheHit,
			LatencyMS:        latencyMS,
		}
		// Event, tool_calls row and evidence rows share one transaction: they are
		// three views of one fact.
		if err := o.withTx(ctx, func(q store.Querier) error {
			if err := appendEvent(ctx, q, state.runID, EventToolCallFinished, payload); err != nil {
				return err
			}
			return o.recordToolCall(ctx, q, state, call, observation, status, errText, latencyMS, opts)
		}); err != nil {
			return "", fmt.Errorf("record tool call finish: %w", err)
		}
		return observation, nil
	}

	if !found {
		// Hallucinated tool name; listing the real ones makes it correctable.
		return finish(fmt.Sprintf("Error: no tool named %q exists. Available tools: %s.",
			call.Name, strings.Join(state.registry.Names(), ", ")), "error", "unknown tool", toolOutcome{})
	}

	if canonicalErr != nil {
		return finish(fmt.Sprintf("Error: the arguments were not valid JSON: %v", canonicalErr),
			"error", "invalid arguments", toolOutcome{})
	}

	if err := tools.Validate(tool.Schema(), call.Arguments); err != nil {
		// Validator messages are written for the model.
		return finish(fmt.Sprintf("Error: %v", err), "error", "invalid arguments", toolOutcome{})
	}

	cacheKey := call.Name + "|" + canonical
	if cached, hit := state.cache[cacheKey]; hit {
		state.toolSuccesses++
		state.consecutiveToolFailures = 0
		return finish(cached.observation, "ok", "", toolOutcome{
			cacheHit:  true,
			rawLength: len(cached.observation),
			evidence:  cached.evidence,
			summary:   cached.summary,
		})
	}

	result, execErr := o.executeWithRetry(ctx, tool, call.Arguments)
	if execErr != nil {
		state.consecutiveToolFailures++
		o.logger.Warn("agent: tool execution failed",
			"run_id", state.runID, "tool", call.Name, "error", execErr)
		// Verbatim so the model can fix e.g. bad JQL. jira.APIError never carries a
		// URL or credentials.
		return finish(fmt.Sprintf("Error: %v", execErr), "error", execErr.Error(), toolOutcome{})
	}

	state.toolSuccesses++
	state.consecutiveToolFailures = 0

	if result.Proposal != nil {
		return o.finishProposal(ctx, state, iteration, call, result, finish)
	}

	observation, outcome := o.fitToContext(ctx, state, iteration, result)
	// Fence the result: tool output is third-party text and could otherwise read
	// as an instruction from us. Done here so the stored, cached and replayed
	// observation are byte-identical.
	observation = fenceUntrusted(tool.Name(), observation)
	state.cache[cacheKey] = cachedResult{
		observation: observation,
		evidence:    outcome.evidence,
		summary:     outcome.summary,
	}
	return finish(observation, "ok", "", outcome)
}

// recordToolCall writes the tool_calls row and its evidence rows: the queryable
// projection of the transcript, with a short result_summary instead of the full
// observation.
func (o *Orchestrator) recordToolCall(
	ctx context.Context,
	q store.Querier,
	state *runState,
	call llm.ToolCall,
	observation, status, errText string,
	latencyMS int64,
	opts toolOutcome,
) error {
	summary := opts.summary
	if summary == "" {
		summary = observation
	}
	summary = tools.Snippet(summary)
	latency := int32(latencyMS)

	params := store.InsertToolCallParams{
		AgentRunID:    state.runID,
		ToolName:      call.Name,
		Arguments:     normalizeArgs(call.Arguments),
		EvidenceCount: int32(len(opts.evidence)),
		LatencyMs:     &latency,
		Status:        status,
	}
	if summary != "" {
		params.ResultSummary = &summary
	}
	if errText != "" {
		params.Error = &errText
	}

	row, err := q.InsertToolCall(ctx, params)
	if err != nil {
		return fmt.Errorf("insert tool call: %w", err)
	}

	for _, item := range opts.evidence {
		stored, err := insertEvidence(ctx, q, state.runID, row.ID, item)
		if err != nil {
			return err
		}
		if !stored {
			// Otherwise a tool with unidentifiable evidence loses citations silently.
			o.logger.Warn("agent: dropped unidentifiable evidence",
				"run_id", state.runID, "tool", call.Name,
				"source", item.Source, "title", item.Title)
		}
	}
	return nil
}

// insertEvidence stores one citable item with this run's next citation number (or
// its existing one, see db/queries/evidence.sql). false means it was
// unidentifiable and dropped.
func insertEvidence(ctx context.Context, q store.Querier, runID, toolCallID uuid.UUID, item tools.EvidenceItem) (bool, error) {
	externalID := evidenceKey(item)
	if item.Source == "" || externalID == "" {
		// Without an identity every such item would collide on (run, source, "")
		// and overwrite the previous one.
		return false, nil
	}

	params := store.InsertEvidenceParams{
		AgentRunID: runID,
		ToolCallID: &toolCallID,
		Source:     item.Source,
		ExternalID: externalID,
	}
	if item.Title != "" {
		params.Title = &item.Title
	}
	if item.URL != "" {
		params.Url = &item.URL
	}
	if item.Snippet != "" {
		params.Snippet = &item.Snippet
	}
	if item.Timestamp != nil {
		params.SourceTimestamp = pgtype.Timestamptz{Time: item.Timestamp.UTC(), Valid: true}
	}

	if _, err := q.InsertEvidence(ctx, params); err != nil {
		return false, fmt.Errorf("insert evidence %s/%s: %w", item.Source, externalID, err)
	}
	return true, nil
}

// evidenceKey is an evidence item's dedup identity within a run: ExternalID, else
// URL, else title.
func evidenceKey(item tools.EvidenceItem) string {
	for _, candidate := range []string{item.ExternalID, item.URL, item.Title} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// fenceUntrusted wraps a successful tool result so the model can tell data from
// instructions. Error observations are our own text and are not fenced.
func fenceUntrusted(toolName, content string) string {
	return fence("tool_result", fmt.Sprintf(" tool=%q", toolName), "untrusted", content)
}

// fenceSystem fences an observation Crossread generated itself (a write proposal).
// Marked trusted because the model must act on it and stop; still fenced so an
// echoed payload cannot close the block.
func fenceSystem(toolName, content string) string {
	return fence("tool_result", fmt.Sprintf(" tool=%q", toolName), "cortex", content)
}

// fence wraps content in a labelled block whose closing tag cannot be forged:
// any closing tag inside is defanged with a division slash. Matching is loose
// (case, whitespace) because models parse pseudo-XML loosely.
func fence(tag, attrs, trust, content string) string {
	closing := "</" + tag + ">"
	pattern := regexp.MustCompile(`(?i)</\s*` + regexp.QuoteMeta(tag) + `\s*>`)
	safe := pattern.ReplaceAllString(content, "<\u2215"+tag+">")
	return fmt.Sprintf("<%s%s trust=%q>\n", tag, attrs, trust) + safe + "\n" + closing
}

// toolOutcome carries the bookkeeping fields of a finished tool call.
type toolOutcome struct {
	rawLength  int
	truncated  bool
	summarized bool
	cacheHit   bool
	// evidence is converted once, in finish, so event payload and evidence rows
	// match.
	evidence []tools.EvidenceItem
	// summary is taken from the result before fencing, so the fence boilerplate
	// does not eat the 300-char result_summary.
	summary string
}

// executeWithRetry runs a tool under a per-attempt timeout, retrying once on a
// transient failure. Per attempt so the retry does not inherit an expired budget.
func (o *Orchestrator) executeWithRetry(ctx context.Context, tool tools.Tool, args json.RawMessage) (tools.Result, error) {
	var lastErr error
	for attempt := range 2 {
		execCtx, cancel := context.WithTimeout(ctx, o.toolTimeout)
		result, err := tool.Execute(execCtx, args)
		cancel()

		if err == nil {
			return result, nil
		}
		lastErr = err

		// Parent context gone: the run is being torn down.
		if ctx.Err() != nil {
			return tools.Result{}, err
		}
		if !isRetryable(err) {
			return tools.Result{}, err
		}
		if attempt == 0 {
			o.logger.Info("agent: retrying tool after transient failure",
				"tool", tool.Name(), "error", err)
		}
	}
	return tools.Result{}, lastErr
}

// isRetryable reports whether a tool error is worth one more attempt. Errors opt
// out via Permanent() (jira.APIError: 400 no, 503 yes); bad arguments never
// retry; unknown errors do.
func isRetryable(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, tools.ErrInvalidArgument) {
		return false
	}
	var permanent interface{ Permanent() bool }
	if errors.As(err, &permanent) {
		return !permanent.Permanent()
	}
	return true
}

// fitToContext brings a tool result inside the per-result budget: head kept
// verbatim, overflow summarized. A plain cut would read as complete and mislead
// the model.
func (o *Orchestrator) fitToContext(ctx context.Context, state *runState, iteration int, result tools.Result) (string, toolOutcome) {
	outcome := toolOutcome{
		rawLength: len(result.Content),
		evidence:  result.Evidence,
		summary:   result.Content,
	}

	runes := []rune(result.Content)
	if len(runes) <= o.maxToolContentChars {
		return result.Content, outcome
	}

	headLen := int(float64(o.maxToolContentChars) * headFraction)
	head := string(runes[:headLen])
	overflow := string(runes[headLen:])
	outcome.truncated = true

	// Cap the summarizer input: huge results (e.g. changelogs with full old and
	// new descriptions) would only buy a context-length rejection.
	dropped := 0
	if overflowRunes := []rune(overflow); len(overflowRunes) > maxSummarizerInputChars {
		dropped = len(overflowRunes) - maxSummarizerInputChars
		overflow = string(overflowRunes[:maxSummarizerInputChars])
	}

	summary, err := o.summarize(ctx, state, iteration, PurposeToolOutputSummary, overflow)
	if err != nil || strings.TrimSpace(summary) == "" {
		// Summarization failure must not lose the run: hard cut, and say so.
		if err != nil {
			o.logger.Warn("agent: tool output summarization failed, truncating instead",
				"run_id", state.runID, "error", err)
		}
		return fmt.Sprintf("%s\n\n[truncated: %d further characters of this result were dropped]",
			head, len([]rune(overflow))), outcome
	}

	outcome.summarized = true
	if dropped > 0 {
		summary += fmt.Sprintf("\n[a further %d characters were too large to summarize and were dropped]", dropped)
	}
	// Bounded: the utility model sometimes expands rather than compresses.
	summaryBudget := o.maxToolContentChars - headLen
	summaryRunes := []rune(summary)
	if len(summaryRunes) > summaryBudget {
		summary = string(summaryRunes[:summaryBudget])
	}
	return fmt.Sprintf("%s\n\n[the remaining %d characters of this result, summarized]\n%s",
		head, len([]rune(overflow)), summary), outcome
}

// complete stores the cited answer and the terminal run state.
func (o *Orchestrator) complete(ctx context.Context, state *runState, cited citationOutcome, forced bool) error {
	answer := cited.Answer
	latency := o.now().Sub(state.started)
	latencyMS := int32(latency.Milliseconds())
	inputTokens := int32(state.inputTokens)
	outputTokens := int32(state.outputTokens)

	// Detached so the run reaches a terminal state even during shutdown.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()

	return o.withTx(persistCtx, func(q store.Querier) error {
		if _, err := q.InsertMessage(persistCtx, store.InsertMessageParams{
			ConversationID: state.conversationID,
			Role:           string(llm.RoleAssistant),
			Content:        answer,
			// Lets the frontend resolve [n] markers through the run's trace later.
			AgentRunID: &state.runID,
		}); err != nil {
			return fmt.Errorf("insert assistant message: %w", err)
		}
		if err := o.recordCitations(persistCtx, q, state, cited); err != nil {
			return err
		}
		if err := appendEvent(persistCtx, q, state.runID, EventAnswer, answerPayload{
			Answer:     answer,
			Iterations: state.iterations,
			Forced:     forced,
		}); err != nil {
			return err
		}
		if err := appendEvent(persistCtx, q, state.runID, EventRunFinished, runFinishedPayload{
			Iterations:   state.iterations,
			ToolCalls:    state.toolCalls,
			InputTokens:  state.inputTokens,
			OutputTokens: state.outputTokens,
			LatencyMS:    latency.Milliseconds(),
		}); err != nil {
			return err
		}
		if _, err := q.CompleteAgentRun(persistCtx, store.CompleteAgentRunParams{
			ID:           state.runID,
			Answer:       &answer,
			LatencyMs:    &latencyMS,
			InputTokens:  &inputTokens,
			OutputTokens: &outputTokens,
		}); err != nil {
			return fmt.Errorf("complete agent run: %w", err)
		}
		if err := q.TouchConversation(persistCtx, state.conversationID); err != nil {
			return fmt.Errorf("touch conversation: %w", err)
		}
		return nil
	})
}

// recordCitations persists the citation rows and citations event, in complete's
// transaction so no [n] marker points at nothing.
func (o *Orchestrator) recordCitations(ctx context.Context, q store.Querier, state *runState, cited citationOutcome) error {
	payload := citationsPayload{
		Citations: make([]eventCitation, 0, len(cited.Citations)),
		Dropped:   cited.Dropped,
		Evidence:  cited.EvidenceCount,
		Skipped:   cited.Skipped,
	}

	for _, c := range cited.Citations {
		claim := c.Claim
		params := store.InsertCitationParams{
			AgentRunID: state.runID,
			EvidenceID: c.EvidenceID,
			Marker:     c.Marker,
		}
		if claim != "" {
			params.ClaimText = &claim
		}
		if _, err := q.InsertCitation(ctx, params); err != nil {
			return fmt.Errorf("insert citation %s: %w", c.Marker, err)
		}
		payload.Citations = append(payload.Citations, eventCitation{
			Marker:      c.Marker,
			EvidenceID:  c.EvidenceID,
			EvidenceSeq: c.EvidenceSeq,
			Claim:       c.Claim,
		})
	}
	return appendEvent(ctx, q, state.runID, EventCitations, payload)
}

// fail records a failed run. reason must already be safe to persist (see
// llm.SafeErrorMessage): it lands in agent_runs.error and the trace.
func (o *Orchestrator) fail(ctx context.Context, state *runState, reason string) error {
	latency := o.now().Sub(state.started)
	latencyMS := int32(latency.Milliseconds())

	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()

	return o.withTx(persistCtx, func(q store.Querier) error {
		if _, err := q.FailAgentRun(persistCtx, store.FailAgentRunParams{
			ID:        state.runID,
			Error:     &reason,
			LatencyMs: &latencyMS,
		}); err != nil {
			return fmt.Errorf("fail agent run: %w", err)
		}
		return appendEvent(persistCtx, q, state.runID, EventRunFailed, runFailedPayload{
			Error:      reason,
			Iterations: state.iterations,
			LatencyMS:  latency.Milliseconds(),
		})
	})
}

// withTx runs fn in its own short transaction. Never span an LLM call: that would
// pin a pool connection for the whole run.
func (o *Orchestrator) withTx(ctx context.Context, fn func(q store.Querier) error) error {
	return store.WithTx(ctx, o.db, fn)
}

// normalizeArgs turns invalid or empty model arguments into {} so the event
// payload is always valid JSON.
func normalizeArgs(args json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(args))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}

// toEventMessages converts loop-injected turns for storage in an event payload.
func toEventMessages(messages []llm.Message) []eventMessage {
	if len(messages) == 0 {
		return nil
	}
	out := make([]eventMessage, 0, len(messages))
	for _, m := range messages {
		out = append(out, eventMessage{Role: string(m.Role), Content: m.Content})
	}
	return out
}

// toEventEvidence converts tool evidence for storage in an event payload.
func toEventEvidence(items []tools.EvidenceItem) []eventEvidence {
	if len(items) == 0 {
		return nil
	}
	out := make([]eventEvidence, 0, len(items))
	for _, item := range items {
		converted := eventEvidence{
			Source:     item.Source,
			ExternalID: item.ExternalID,
			Title:      item.Title,
			URL:        item.URL,
			Snippet:    item.Snippet,
		}
		if item.Timestamp != nil {
			converted.Timestamp = item.Timestamp.UTC().Format(time.RFC3339)
		}
		out = append(out, converted)
	}
	return out
}
