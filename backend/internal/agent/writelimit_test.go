package agent_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/llm"
)

// The hourly write limit counts executed writes by execution time; counting by
// proposal time lets aged proposals (up to ACTION_TTL) bypass it.

// seedWriteExecutedAgo records a write proposed earlier and executed later,
// relative to fixedNow (the orchestrator's clock), not the database's now().
func seedWriteExecutedAgo(
	t *testing.T,
	pool *pgxpool.Pool,
	userID, runID uuid.UUID,
	key string,
	proposedAgo, executedAgo time.Duration,
) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO agent_actions
		   (agent_run_id, user_id, source, action, proposed_payload, idempotency_key, status,
		    proposed_at, decided_at, executed_at)
		 VALUES ($1, $2, 'gmail', 'gmail.send', '{}'::jsonb, $3, 'executed', $4, $5, $5)`,
		runID, userID, key,
		fixedNow.Add(-proposedAgo), fixedNow.Add(-executedAgo)); err != nil {
		t.Fatalf("seed an executed write: %v", err)
	}
}

// Writes executed in the last hour count however long ago they were proposed.
func TestTheHourlyLimitCountsWritesByWhenTheyWentOut(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "reply to Ines confirming we received the sandbox notice")
	sendEmail := newSendEmailTool()

	// Proposed three hours ago, executed five minutes ago: two writes within the hour.
	for i := range 2 {
		seedWriteExecutedAgo(t, pool, seeded.userID, seeded.runID,
			fmt.Sprintf("aged-%d", i), 3*time.Hour, 5*time.Minute)
	}

	provider := newFakeProvider(t,
		providerStep{
			kind:      toolsCall,
			toolCalls: []llm.ToolCall{toolCall("call_1", "gmail_send_email", `{"note":"reply"}`)},
		},
		// Scripted so the run finishes either way; the assertion is on the rows.
		providerStep{
			kind: toolsCall,
			text: "I could not propose the email: the hourly write limit was reached.",
		},
	)

	o := newApprovalOrchestrator(t, pool, provider, newRegistry(t, sendEmail),
		approvalOptions{writesPerUserPerHour: 2})
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	pending := 0
	for _, row := range loadActions(t, pool, seeded.runID) {
		if row.status == "pending" {
			pending++
		}
	}
	if pending != 0 {
		t.Errorf("pending proposals = %d, want 0 — two writes went out in the last hour, "+
			"which is the ceiling, so the third must be refused before a row is written", pending)
	}
}

// A write executed over an hour ago is outside the window.
func TestTheHourlyLimitReleasesWritesOlderThanTheWindow(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "reply to Ines confirming we received the sandbox notice")
	sendEmail := newSendEmailTool()

	for i := range 2 {
		seedWriteExecutedAgo(t, pool, seeded.userID, seeded.runID,
			fmt.Sprintf("yesterday-%d", i), 26*time.Hour, 25*time.Hour)
	}

	provider := newFakeProvider(t, providerStep{
		kind:      toolsCall,
		toolCalls: []llm.ToolCall{toolCall("call_1", "gmail_send_email", `{"note":"reply"}`)},
	})

	o := newApprovalOrchestrator(t, pool, provider, newRegistry(t, sendEmail),
		approvalOptions{writesPerUserPerHour: 2})
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	pending := 0
	for _, row := range loadActions(t, pool, seeded.runID) {
		if row.status == "pending" {
			pending++
		}
	}
	if pending != 1 {
		t.Errorf("pending proposals = %d, want 1 — yesterday's writes are outside the hourly window",
			pending)
	}
}
