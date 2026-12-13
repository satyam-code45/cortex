package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"

	"cortex/internal/agent"
)

// AgentRunWorker executes one queued agent run. Thin on purpose: the logic is
// in agent.Orchestrator, testable without River.
type AgentRunWorker struct {
	river.WorkerDefaults[AgentRunArgs]

	orchestrator *agent.Orchestrator
	logger       *slog.Logger
}

// NewAgentRunWorker builds the worker.
func NewAgentRunWorker(orchestrator *agent.Orchestrator, logger *slog.Logger) (*AgentRunWorker, error) {
	if orchestrator == nil {
		return nil, errors.New("jobs: orchestrator is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &AgentRunWorker{orchestrator: orchestrator, logger: logger}, nil
}

// Work runs the agent loop for the job's run. It errors (and River retries)
// only when an outcome could not be recorded; ordinary failures are saved as
// 'failed' and return nil.
func (w *AgentRunWorker) Work(ctx context.Context, job *river.Job[AgentRunArgs]) error {
	w.logger.Info("agent run job started",
		"run_id", job.Args.RunID, "job_id", job.ID, "attempt", job.Attempt)

	if err := w.orchestrator.Run(ctx, job.Args.RunID); err != nil {
		return fmt.Errorf("run agent %s: %w", job.Args.RunID, err)
	}

	w.logger.Info("agent run job finished", "run_id", job.Args.RunID, "job_id", job.ID)
	return nil
}
