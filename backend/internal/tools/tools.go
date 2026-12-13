// Package tools defines the Tool contract and the registry the agent loop
// resolves calls through. Content is what the model sees; Evidence is what
// citations are built from, so every read result must populate it.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"cortex/internal/llm"
)

// ErrInvalidArgument marks a failure caused by the arguments, not the upstream
// system, so the agent loop knows a retry cannot help. Wrap it with %w.
var ErrInvalidArgument = errors.New("invalid argument")

// Tool is one capability the agent can invoke. Arguments are validated by the
// agent loop, so an invalid call becomes an observation the model can correct.
type Tool interface {
	// Name is the identifier the model calls, e.g. "jira_search_issues".
	Name() string
	// Description is prompt text charged on every LLM call, so keep it tight.
	Description() string
	// Schema is a JSON Schema object describing the arguments.
	Schema() json.RawMessage
	// Execute runs the tool. The loop turns a returned error into an observation.
	Execute(ctx context.Context, args json.RawMessage) (Result, error)
}

// Result is what a tool returns.
type Result struct {
	// Content is the observation handed to the model. Compact and plain-text.
	Content string
	// Evidence lists the source documents behind Content. Required for any claim
	// about retrieved data; write proposals carry Proposal instead.
	Evidence []EvidenceItem
	// Proposal is set only by a write tool, in place of performing the write.
	// The agent loop persists it in the same transaction as the tool event and
	// pauses the run for human approval.
	Proposal *Proposal
}

// EvidenceItem is a single citable source behind a tool result.
type EvidenceItem struct {
	// Source is the system the item came from, e.g. "jira".
	Source string
	// ExternalID identifies the item within that system, e.g. "ATLAS-145".
	ExternalID string
	// Title is a human-readable label, e.g. the issue summary.
	Title string
	// URL points at the original; citations render it.
	URL string
	// Snippet is the specific text the claim rests on.
	Snippet string
	// Timestamp is when the source last changed; nil when unknown.
	Timestamp *time.Time
}

// MaxSnippetRunes caps the text stored on an EvidenceItem, which is persisted
// per run and rendered in the trace panel.
const MaxSnippetRunes = 300

// Snippet shortens text for an EvidenceItem, collapsing whitespace.
func Snippet(text string) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= MaxSnippetRunes {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:MaxSnippetRunes])) + "…"
}

// Registry resolves tool names to tools and renders the definitions sent to the
// model.
type Registry struct {
	byName map[string]Tool
	// names is sorted so the prompt's tool list is stable (prompt caching).
	names []string
}

// NewRegistry builds a registry from the given tools. It fails at startup on a
// duplicate name or an unparseable schema rather than mid-run.
func NewRegistry(list ...Tool) (*Registry, error) {
	r := &Registry{byName: make(map[string]Tool, len(list))}
	for _, t := range list {
		name := t.Name()
		if name == "" {
			return nil, fmt.Errorf("tools: a tool has an empty name")
		}
		if _, exists := r.byName[name]; exists {
			return nil, fmt.Errorf("tools: duplicate tool name %q", name)
		}
		var schema map[string]any
		if err := json.Unmarshal(t.Schema(), &schema); err != nil {
			return nil, fmt.Errorf("tools: tool %q has an invalid schema: %w", name, err)
		}
		r.byName[name] = t
		r.names = append(r.names, name)
	}
	sort.Strings(r.names)
	return r, nil
}

// Get returns the tool registered under name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.byName[name]
	return t, ok
}

// Names returns the registered tool names, sorted.
func (r *Registry) Names() []string {
	out := make([]string, len(r.names))
	copy(out, r.names)
	return out
}

// WriteNames returns the sorted names of tools that propose writes. Empty means
// the run cannot propose a write at all.
func (r *Registry) WriteNames() []string {
	out := make([]string, 0, len(r.names))
	for _, name := range r.names {
		if _, ok := r.byName[name].(Proposing); ok {
			out = append(out, name)
		}
	}
	return out
}

// Filter returns a registry holding only the tools keep accepts.
func (r *Registry) Filter(keep func(name string) bool) *Registry {
	out := &Registry{byName: make(map[string]Tool, len(r.names))}
	for _, name := range r.names {
		if keep(name) {
			out.byName[name] = r.byName[name]
			out.names = append(out.names, name)
		}
	}
	return out
}

// Len reports how many tools are registered.
func (r *Registry) Len() int { return len(r.byName) }

// Definitions renders the registry as the tool list the provider expects.
func (r *Registry) Definitions() []llm.ToolDef {
	defs := make([]llm.ToolDef, 0, len(r.names))
	for _, name := range r.names {
		t := r.byName[name]
		defs = append(defs, llm.ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Schema(),
		})
	}
	return defs
}
