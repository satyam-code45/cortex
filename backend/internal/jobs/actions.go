package jobs

import (
	"time"

	"github.com/google/uuid"
)

// The approval-gate jobs:
//   - ExecuteWriteArgs performs one approved write exactly once (job row plus
//     compare-and-set on the action status).
//   - ResumeRunArgs continues a paused run; separate from AgentRunArgs so
//     River's retry accounting stays unambiguous.
//   - ExpireActionsArgs periodically sweeps undecided proposals.

// WriteActionQueue is the River queue for write executions and expiry sweeps,
// kept apart so approved writes never wait behind agent runs.
const WriteActionQueue = "write_actions"

// ExecuteWriteArgs identifies the approved action to perform. Only the id: the
// approved payload lives on the action row.
type ExecuteWriteArgs struct {
	ActionID uuid.UUID `json:"action_id"`
}

// Kind is River's stable identifier for this job type. Persisted in river_job,
// so renaming it orphans queued writes.
func (ExecuteWriteArgs) Kind() string { return "execute_write" }

// ResumeRunArgs identifies the paused run to continue.
type ResumeRunArgs struct {
	RunID uuid.UUID `json:"run_id"`
}

// Kind is River's stable identifier for this job type.
func (ResumeRunArgs) Kind() string { return "resume_run" }

// ExpireActionsArgs carries nothing: the sweep's input is the table.
type ExpireActionsArgs struct{}

// Kind is River's stable identifier for this job type.
func (ExpireActionsArgs) Kind() string { return "expire_actions" }

// expireInterval is how often the expiry sweep runs. Approval already refuses
// stale rows; the sweep only unsticks runs and bounds the pending set.
const expireInterval = time.Hour

// expireBatch caps one sweep; a backlog drains over successive runs.
const expireBatch = 200
