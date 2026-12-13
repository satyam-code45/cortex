package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"cortex/internal/actions"
	"cortex/internal/agent"
	"cortex/internal/store"
)

// ExpireActionsWorker retires proposals nobody decided in time and resumes
// their runs, so a run never waits forever. Approval itself already refuses
// stale rows.
type ExpireActionsWorker struct {
	river.WorkerDefaults[ExpireActionsArgs]

	db     store.Beginner
	ttl    time.Duration
	queue  *Queue
	logger *slog.Logger
	now    func() time.Time
}

// NewExpireActionsWorker builds the worker. A ttl <= 0 disables expiry.
func NewExpireActionsWorker(
	db store.Beginner,
	ttl time.Duration,
	queue *Queue,
	logger *slog.Logger,
) (*ExpireActionsWorker, error) {
	if db == nil {
		return nil, errors.New("jobs: db is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ExpireActionsWorker{db: db, ttl: ttl, queue: queue, logger: logger, now: time.Now}, nil
}

// Work expires one batch of overdue proposals.
func (w *ExpireActionsWorker) Work(ctx context.Context, job *river.Job[ExpireActionsArgs]) error {
	if w.ttl <= 0 {
		return nil
	}

	cutoff := actions.Cutoff(w.ttl, w.now().UTC())
	var expired int
	runs := map[uuid.UUID]struct{}{}

	tx, err := w.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	err = func(q store.Querier) error {
		overdue, err := q.ListExpiredPendingActions(ctx, store.ListExpiredPendingActionsParams{
			ProposedAt: pgtype.Timestamptz{Time: cutoff, Valid: true},
			Limit:      expireBatch,
		})
		if err != nil {
			return fmt.Errorf("list expired proposals: %w", err)
		}

		// Lock every affected run up front in a fixed order: settlements take the
		// same per-run lock, and overlapping batches must not deadlock.
		for _, runID := range sortedRunIDs(overdue) {
			if _, err := q.LockAgentRunForSettlement(ctx, runID); err != nil {
				return fmt.Errorf("lock run %s for settlement: %w", runID, err)
			}
		}

		for _, row := range overdue {
			gone, err := q.ExpireAgentAction(ctx, row.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				// Decided between the list and this update.
				continue
			}
			if err != nil {
				return fmt.Errorf("expire proposal %s: %w", row.ID, err)
			}
			if err := agent.RecordActionFailed(ctx, q, gone.AgentRunID, gone.ID, gone.Action,
				actions.ExpiredObservation); err != nil {
				return err
			}
			expired++
			runs[gone.AgentRunID] = struct{}{}
		}

		// Resume only after every row is settled, so a run with two expired
		// proposals is resumed once.
		for _, row := range overdue {
			if _, touched := runs[row.AgentRunID]; !touched {
				continue
			}
			delete(runs, row.AgentRunID)
			unsettled, err := q.CountUnsettledActionsByRun(ctx, row.AgentRunID)
			if err != nil {
				return fmt.Errorf("count unsettled actions for run %s: %w", row.AgentRunID, err)
			}
			if unsettled > 0 {
				continue
			}
			if w.queue == nil {
				// Wiring mistake only (jobs.New injects the queue); the symptom is a run
				// that never answers.
				w.logger.Error("cannot enqueue a resume: the sweep has no queue",
					"run_id", row.AgentRunID)
				continue
			}
			// In the transaction, so the job can't start before the expiries are visible.
			if err := w.queue.EnqueueResumeRun(ctx, tx, row.AgentRunID); err != nil {
				return fmt.Errorf("enqueue resume of run %s: %w", row.AgentRunID, err)
			}
		}
		return nil
	}(store.New(tx))
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	if expired > 0 {
		w.logger.Info("expired undecided write proposals",
			"count", expired, "cutoff", cutoff.Format(time.RFC3339), "job_id", job.ID)
	}

	// Separate transaction so the two lock acquisitions can't interleave.
	return w.resumeStalledRuns(ctx, job.ID)
}

func sortedRunIDs(rows []store.AgentAction) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(rows))
	out := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if _, dup := seen[row.AgentRunID]; dup {
			continue
		}
		seen[row.AgentRunID] = struct{}{}
		out = append(out, row.AgentRunID)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// resumeStalledRuns releases runs paused on decisions already made. The
// per-run lock should prevent this; it's a cheap safety net for an otherwise
// permanent stuck run.
func (w *ExpireActionsWorker) resumeStalledRuns(ctx context.Context, jobID int64) error {
	if w.queue == nil {
		return nil
	}

	tx, err := w.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	q := store.New(tx)
	stalled, err := q.ListResumableStalledRuns(ctx, expireBatch)
	if err != nil {
		return fmt.Errorf("list stalled runs: %w", err)
	}
	if len(stalled) == 0 {
		return nil
	}

	// Ordered by id, the same order the batch above locks in.
	for _, runID := range stalled {
		if _, err := q.LockAgentRunForSettlement(ctx, runID); err != nil {
			return fmt.Errorf("lock run %s for settlement: %w", runID, err)
		}
		// Re-check under the lock: a settlement may have resumed it meanwhile.
		unsettled, err := q.CountUnsettledActionsByRun(ctx, runID)
		if err != nil {
			return fmt.Errorf("count unsettled actions for run %s: %w", runID, err)
		}
		if unsettled > 0 {
			continue
		}
		if err := w.queue.EnqueueResumeRun(ctx, tx, runID); err != nil {
			return fmt.Errorf("enqueue resume of stalled run %s: %w", runID, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	w.logger.Warn("resumed runs that were paused for a decision already made",
		"count", len(stalled), "job_id", jobID)
	return nil
}
