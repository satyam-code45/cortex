package tools

import (
	"context"
	"encoding/json"
)

// Write tools never perform the write: Execute returns a Proposal, a human
// approves it, and a separate job calls the matching Writer. Everything the
// agent reads is untrusted text, so a human must sit between deciding and acting.

// Proposal is a write a tool wants performed. Payload is the complete, final
// request: the approved JSON is exactly what executes.
type Proposal struct {
	// Source is the system the write targets: "gmail", "jira" or "notion".
	Source string
	// Action names the capability, e.g. "gmail.send"; it resolves to a Writer.
	Action string
	// Payload is the exact request to perform, as JSON.
	Payload json.RawMessage
	// Summary is a one-line consequence, e.g. "send an email to ines@example.com",
	// shown in the audit list and approval card alongside the full payload.
	Summary string
}

// Proposing marks a Tool whose Execute proposes a write instead of performing
// one, so the prompt and registry know before any call whether writes exist.
type Proposing interface {
	Tool
	// ProposesWrite is a marker; it is never called.
	ProposesWrite()
}

// WriteOutcome is what performing an approved action produced.
type WriteOutcome struct {
	// Summary is told to the agent when its run resumes, e.g. "created ATLAS-101".
	Summary string
	// Detail is stored on the action row: the message id, issue key or page id
	// that proves the write landed.
	Detail map[string]any
}

// Writer performs one approved action against its upstream system. It is kept
// apart from Tool so the agent loop structurally never sees a side effect.
type Writer interface {
	// Action is the proposal action name this Writer performs.
	Action() string
	// Execute performs the write with the human-approved payload, which may
	// differ from what the agent proposed.
	Execute(ctx context.Context, payload json.RawMessage) (WriteOutcome, error)
}
