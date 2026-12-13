package eval

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/agent"
	"cortex/internal/llm"
	"cortex/internal/store"
)

// evalUserEmail keeps eval conversations out of the dev user's list.
const evalUserEmail = "eval@cortex.local"

// statusPending mirrors the chat handler's initial run status.
const statusPending = "pending"

// RunnerConfig configures a Runner.
type RunnerConfig struct {
	DB           *pgxpool.Pool
	Orchestrator *agent.Orchestrator
	Grader       *Grader
	// Model is recorded on each agent_runs row, mirroring the chat handler.
	Model string
	// Concurrency is the worker-pool size; the -concurrency flag, default 4.
	Concurrency int
	// UserEmail owns the eval's conversations; defaults to evalUserEmail.
	UserEmail string
	Logger    *slog.Logger
}

// Runner executes eval cases through the real orchestrator, bypassing River.
type Runner struct {
	db          *pgxpool.Pool
	orch        *agent.Orchestrator
	grader      *Grader
	model       string
	concurrency int
	userEmail   string
	logger      *slog.Logger
}

// NewRunner validates the configuration and builds a Runner.
func NewRunner(cfg RunnerConfig) (*Runner, error) {
	if cfg.DB == nil {
		return nil, errors.New("eval: DB is required")
	}
	if cfg.Orchestrator == nil {
		return nil, errors.New("eval: Orchestrator is required")
	}
	if cfg.Grader == nil {
		return nil, errors.New("eval: Grader is required")
	}
	if cfg.Model == "" {
		return nil, errors.New("eval: Model is required")
	}
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	userEmail := cfg.UserEmail
	if userEmail == "" {
		userEmail = evalUserEmail
	}
	return &Runner{
		db:          cfg.DB,
		orch:        cfg.Orchestrator,
		grader:      cfg.Grader,
		model:       cfg.Model,
		concurrency: concurrency,
		userEmail:   userEmail,
		logger:      logger,
	}, nil
}

// Run executes and grades every case. Results are sorted by case ID.
func (r *Runner) Run(ctx context.Context, cases []Case) []CaseResult {
	pending := make(chan Case)
	results := make(chan CaseResult)

	var wg sync.WaitGroup
	for range r.concurrency {
		wg.Go(func() {
			for c := range pending {
				results <- r.runCase(ctx, c)
			}
		})
	}
	go func() {
		for _, c := range cases {
			pending <- c
		}
		close(pending)
		wg.Wait()
		close(results)
	}()

	collected := make([]CaseResult, 0, len(cases))
	for result := range results {
		r.logger.Info("eval: case graded",
			"case", result.CaseID, "status", result.Status, "tool_calls", result.ToolCalls)
		collected = append(collected, result)
	}
	sort.Slice(collected, func(i, j int) bool { return collected[i].CaseID < collected[j].CaseID })
	return collected
}

// runCase runs and grades one case end to end.
func (r *Runner) runCase(ctx context.Context, c Case) CaseResult {
	result := CaseResult{CaseID: c.ID, Category: c.Category, Metrics: make(map[string]MetricResult)}

	runID, userID, err := r.setupRun(ctx, c)
	if err != nil {
		r.logger.Error("eval: case setup failed", "case", c.ID, "error", err)
		result.HarnessError = fmt.Sprintf("setup: %v", err)
		return result
	}
	result.RunID = runID

	// Errors only when the outcome can't be recorded; run failures are graded below.
	if err := r.orch.Run(ctx, runID); err != nil {
		r.logger.Error("eval: agent run unrecordable", "case", c.ID, "run_id", runID, "error", err)
		result.HarnessError = fmt.Sprintf("run: %v", err)
		return result
	}

	q := store.New(r.db)
	run, err := q.GetAgentRunForUser(ctx, store.GetAgentRunForUserParams{ID: runID, UserID: userID})
	if err != nil {
		result.HarnessError = fmt.Sprintf("read back run: %v", err)
		return result
	}
	evidence, err := q.ListEvidenceByRun(ctx, runID)
	if err != nil {
		result.HarnessError = fmt.Sprintf("read back evidence: %v", err)
		return result
	}
	citations, err := q.ListCitationsByRun(ctx, runID)
	if err != nil {
		result.HarnessError = fmt.Sprintf("read back citations: %v", err)
		return result
	}
	toolCalls, err := q.ListToolCallsByRun(ctx, runID)
	if err != nil {
		result.HarnessError = fmt.Sprintf("read back tool calls: %v", err)
		return result
	}
	// Rebuild what the model actually read from the event log, for faithfulness.
	events, err := q.ListRunEventsByRun(ctx, runID)
	if err != nil {
		result.HarnessError = fmt.Sprintf("read back run events: %v", err)
		return result
	}
	_, transcript, err := agent.ReconstructTranscript(events)
	if err != nil {
		result.HarnessError = fmt.Sprintf("reconstruct transcript: %v", err)
		return result
	}
	var observations []string
	for _, m := range transcript {
		if m.Role == llm.RoleTool {
			observations = append(observations, m.Content)
		}
	}

	result.Status = run.Status
	result.ToolCalls = len(toolCalls)
	if run.Answer != nil {
		result.Answer = *run.Answer
	}
	if run.Error != nil {
		result.RunError = *run.Error
	}
	if run.LatencyMs != nil {
		result.LatencyMS = int64(*run.LatencyMs)
	}
	if run.InputTokens != nil {
		result.InputTokens = int(*run.InputTokens)
	}
	if run.OutputTokens != nil {
		result.OutputTokens = int(*run.OutputTokens)
	}

	if run.Status != "completed" || result.Answer == "" {
		// Failed run: every metric fails with the run's error.
		detail := "run failed: " + result.RunError
		for _, metric := range MetricNames {
			result.Metrics[metric] = MetricResult{Pass: false, Detail: detail}
		}
		return result
	}

	result.Metrics[MetricCorrectness] = r.grader.Correctness(ctx, c, result.Answer)
	result.Metrics[MetricFaithfulness] = r.grader.Faithfulness(ctx, c, result.Answer, evidence, observations)
	result.Metrics[MetricCitationSupport] = r.grader.CitationSupport(ctx, c, result.Answer, citations)
	result.Metrics[MetricCitationSources] = GradeSourceOverlap(c, evidence)
	result.Metrics[MetricEfficiency] = GradeEfficiency(c, len(toolCalls))
	return result
}

// setupRun creates one run's rows in a transaction, like enqueueRun without the
// queue. A fresh conversation per case isolates history.
func (r *Runner) setupRun(ctx context.Context, c Case) (runID, userID uuid.UUID, err error) {
	err = store.WithTx(ctx, r.db, func(q store.Querier) error {
		user, err := q.UpsertUser(ctx, r.userEmail)
		if err != nil {
			return fmt.Errorf("upsert eval user: %w", err)
		}
		userID = user.ID

		title := "eval: " + c.ID
		conversation, err := q.CreateConversation(ctx, store.CreateConversationParams{
			UserID: user.ID,
			Title:  &title,
		})
		if err != nil {
			return fmt.Errorf("create conversation: %w", err)
		}

		if _, err := q.InsertMessage(ctx, store.InsertMessageParams{
			ConversationID: conversation.ID,
			Role:           string(llm.RoleUser),
			Content:        c.Question,
		}); err != nil {
			return fmt.Errorf("insert question message: %w", err)
		}

		run, err := q.InsertAgentRun(ctx, store.InsertAgentRunParams{
			ConversationID: conversation.ID,
			Query:          c.Question,
			Status:         statusPending,
			Model:          &r.model,
		})
		if err != nil {
			return fmt.Errorf("insert agent run: %w", err)
		}
		runID = run.ID
		return nil
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return runID, userID, nil
}
