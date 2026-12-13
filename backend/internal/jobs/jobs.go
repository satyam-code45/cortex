// Package jobs holds the River job definitions, their workers and the client.
// River's InsertTx enqueues in our transaction, so a run row and its job
// commit or roll back together.
package jobs

import (
	"github.com/google/uuid"
)

// AgentRunQueue is the River queue agent runs are enqueued on, with its own
// concurrency.
const AgentRunQueue = "agent_runs"

// AgentRunArgs identifies the run a job should execute. Only the id: the run
// data is already in Postgres.
type AgentRunArgs struct {
	RunID uuid.UUID `json:"run_id"`
}

// Kind is River's stable identifier for this job type. Persisted in river_job,
// so renaming it orphans queued jobs.
func (AgentRunArgs) Kind() string { return "agent_run" }
