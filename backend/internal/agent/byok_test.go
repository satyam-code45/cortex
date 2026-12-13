package agent_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/agent"
	"cortex/internal/llm"
)

// A run executes on its owner's key; the server provider is never used, even as a fallback.

func newBYOKOrchestrator(
	t *testing.T,
	pool *pgxpool.Pool,
	serverProvider llm.Provider,
	forUser func(ctx context.Context, userID uuid.UUID) (llm.Provider, error),
) *agent.Orchestrator {
	t.Helper()
	o, err := agent.New(agent.Config{
		DB:              pool,
		Provider:        serverProvider,
		ProviderForUser: forUser,
		Registry:        newRegistry(t, &fakeTool{name: "jira_search_issues"}),
		Model:           testModel,
		UtilityModel:    testUtilityModel,
		Logger:          discardLogger(),
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("build orchestrator: %v", err)
	}
	return o
}

func TestRunUsesTheOwnersProviderNotTheServers(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "which Atlas issues are blocked?")

	// The server provider is unscripted: any call to it fails the test.
	serverProvider := newFakeProvider(t)
	ownerProvider := newFakeProvider(t,
		providerStep{kind: toolsCall, text: "answered on the owner's key"},
	)

	var askedFor []uuid.UUID
	o := newBYOKOrchestrator(t, pool, serverProvider,
		func(_ context.Context, userID uuid.UUID) (llm.Provider, error) {
			askedFor = append(askedFor, userID)
			return ownerProvider, nil
		})

	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(askedFor) != 1 || askedFor[0] != seeded.userID {
		t.Errorf("provider was resolved for %v, want exactly the run owner %s", askedFor, seeded.userID)
	}
	if serverProvider.callCount() != 0 {
		t.Errorf("the server's provider took %d calls during a user's run, want 0", serverProvider.callCount())
	}
	if ownerProvider.callCount() == 0 {
		t.Error("the owner's provider was never called")
	}

	run := loadRun(t, pool, seeded.runID)
	if run.status != "completed" {
		t.Fatalf("run status = %q, want completed (error %v)", run.status, run.errText)
	}
	if run.answer == nil || *run.answer != "answered on the owner's key" {
		t.Errorf("answer = %v, want the owner-provider answer", run.answer)
	}
}

// A permanently unusable key fails the run with the settings pointer, never falling back to the server key.
func TestRunWithoutAUsableKeyFailsAndNeverBorrowsTheServers(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "which Atlas issues are blocked?")

	serverProvider := newFakeProvider(t)
	o := newBYOKOrchestrator(t, pool, serverProvider,
		func(_ context.Context, _ uuid.UUID) (llm.Provider, error) {
			return nil, fmt.Errorf("%w: no llm key on file", agent.ErrLLMKeyUnavailable)
		})

	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v (an unusable key is a failed run, not a job error)", err)
	}

	if serverProvider.callCount() != 0 {
		t.Errorf("the server's provider took %d calls, want 0 — a missing user key must not bill the server", serverProvider.callCount())
	}

	run := loadRun(t, pool, seeded.runID)
	if run.status != "failed" {
		t.Fatalf("run status = %q, want failed", run.status)
	}
	if run.errText == nil || *run.errText != "llm key required — add your API key in Settings" {
		t.Errorf("run error = %v, want the settings pointer the UI shows", run.errText)
	}
	if !run.finished {
		t.Error("run has no finished_at; a failed run must be terminal")
	}
}

// A transient resolver failure is a job error for River to retry, not a run failure.
func TestRunWithATransientKeyLoadErrorIsRetriedNotFailed(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "which Atlas issues are blocked?")

	serverProvider := newFakeProvider(t)
	ownerProvider := newFakeProvider(t,
		providerStep{kind: toolsCall, text: "answered after the blip"},
	)
	calls := 0
	o := newBYOKOrchestrator(t, pool, serverProvider,
		func(_ context.Context, _ uuid.UUID) (llm.Provider, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("keys: load key: connection reset")
			}
			return ownerProvider, nil
		})

	if err := o.Run(context.Background(), seeded.runID); err == nil {
		t.Fatal("Run returned nil for a transient key-load failure, want an error so River retries")
	}
	run := loadRun(t, pool, seeded.runID)
	if run.status == "failed" {
		t.Fatalf("run was permanently failed on a transient error (error %v)", run.errText)
	}

	// The retry reclaims the 'running' row and succeeds on the owner's key.
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run retry: %v", err)
	}
	run = loadRun(t, pool, seeded.runID)
	if run.status != "completed" {
		t.Fatalf("run status after retry = %q, want completed (error %v)", run.status, run.errText)
	}
	if serverProvider.callCount() != 0 {
		t.Errorf("the server's provider took %d calls across both attempts, want 0", serverProvider.callCount())
	}
}

// With no resolver (cmd/eval, server-initiated runs), the orchestrator-wide provider is used.
func TestRunWithoutResolverUsesTheServerProvider(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "eval question")

	serverProvider := newFakeProvider(t,
		providerStep{kind: toolsCall, text: "answered on the server's key"},
	)
	o := newBYOKOrchestrator(t, pool, serverProvider, nil)

	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	run := loadRun(t, pool, seeded.runID)
	if run.status != "completed" {
		t.Fatalf("run status = %q, want completed (error %v)", run.status, run.errText)
	}
	if serverProvider.callCount() == 0 {
		t.Error("the server provider was never called on the eval path")
	}
}
