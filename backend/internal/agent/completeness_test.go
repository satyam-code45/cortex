package agent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"cortex/internal/agent"
	"cortex/internal/llm"
	"cortex/internal/tools"
)

func resultTool(name, content string) *fakeTool {
	return &fakeTool{
		name: name,
		// The validator rejects undeclared properties, so declare both argument names
		// the tests script.
		schema: json.RawMessage(
			`{"type":"object","properties":{"jql":{"type":"string"},"query":{"type":"string"}}}`),
		run: func(_ int, _ json.RawMessage) (tools.Result, error) {
			return tools.Result{
				Content: content,
				Evidence: []tools.EvidenceItem{{
					Source:     "test",
					ExternalID: name,
					Title:      content,
				}},
			}, nil
		},
	}
}

// The completeness check asks the model to re-read its first answer against the
// question; prompt instructions alone did not make it follow leads.

// The draft is not the answer: the post-check reply is what the user gets.
func TestCompletenessCheckCanReplaceTheAnswer(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "why did the launch slip?")

	search := resultTool("jira_search_issues", "ATLAS-1 blocked on the provider")
	mail := resultTool("gmail_search", "2026-06-08 Nordwind: v3 refunds sandbox delayed")

	provider := newFakeProvider(t,
		providerStep{kind: toolsCall, toolCalls: []llm.ToolCall{
			toolCall("call_1", "jira_search_issues", `{"jql":"project = ATLAS"}`),
		}},
		// The draft stops at the lead.
		providerStep{kind: toolsCall, text: "ATLAS-1 is blocked on the provider; the notice came by email."},
		// Handed the check, it reads the email.
		providerStep{
			kind: toolsCall,
			assert: func(t *testing.T, call recordedCall) {
				t.Helper()
				last := call.messages[len(call.messages)-1]
				if last.Role != llm.RoleUser || !strings.Contains(last.Content, completenessCheckMarker) {
					t.Errorf("call #3 did not receive the completeness check; last turn = %s %q",
						last.Role, truncateForMessage(last.Content))
				}
				prev := call.messages[len(call.messages)-2]
				if prev.Role != llm.RoleAssistant || !strings.Contains(prev.Content, "came by email") {
					t.Errorf("the check must review the draft answer; previous turn = %s %q",
						prev.Role, truncateForMessage(prev.Content))
				}
			},
			toolCalls: []llm.ToolCall{
				toolCall("call_2", "gmail_search", `{"query":"Nordwind"}`),
			},
		},
		providerStep{kind: toolsCall, text: "The launch slipped because Nordwind delayed the sandbox, notified 2026-06-08."},
	)

	o := newOrchestrator(t, pool, provider, newRegistry(t, search, mail), orchestratorOptions{})
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	run := loadRun(t, pool, seeded.runID)
	if run.status != "completed" {
		t.Fatalf("status = %q, want completed", run.status)
	}
	if run.answer == nil || !strings.Contains(*run.answer, "2026-06-08") {
		t.Errorf("answer = %v, want the post-check answer carrying the date it went and fetched",
			run.answer)
	}
	if mail.executions() != 1 {
		t.Errorf("gmail executions = %d, want 1 — the check exists to make this hop happen", mail.executions())
	}
}

// The check fires once, so a stubborn model cannot burn the iteration budget re-drafting.
func TestCompletenessCheckRunsOnlyOnce(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "what is blocked?")

	search := resultTool("jira_search_issues", "ATLAS-1 blocked")

	provider := newFakeProvider(t,
		providerStep{kind: toolsCall, toolCalls: []llm.ToolCall{
			toolCall("call_1", "jira_search_issues", `{"jql":"project = ATLAS"}`),
		}},
		providerStep{kind: toolsCall, text: "first draft"},
		// The post-check answer is final even though still thin.
		providerStep{kind: toolsCall, text: "second draft"},
	)

	o := newOrchestrator(t, pool, provider, newRegistry(t, search), orchestratorOptions{})
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Three loop calls plus the citation pass; a fifth would mean a second check.
	if got := provider.callCount(); got != 4 {
		t.Errorf("provider calls = %d, want 4 (two drafts, one check, one citation pass)", got)
	}
	if run := loadRun(t, pool, seeded.runID); run.answer == nil || *run.answer != "second draft" {
		t.Errorf("answer = %v, want %q", run.answer, "second draft")
	}

	purposes := purposesOf(loadLLMCalls(t, pool, seeded.runID))
	var checks int
	for _, p := range purposes {
		if p == agent.PurposeCompletenessCheck {
			checks++
		}
	}
	if checks != 1 {
		t.Errorf("completeness_check llm_calls = %d, want exactly 1 (purposes: %v)", checks, purposes)
	}
}

// Both injected turns must reach run_events, or replay resumes from a conversation that never happened.
func TestCompletenessCheckTurnsAreReconstructable(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "why did it slip?")

	search := resultTool("jira_search_issues", "ATLAS-1 blocked")

	provider := newFakeProvider(t,
		providerStep{kind: toolsCall, toolCalls: []llm.ToolCall{
			toolCall("call_1", "jira_search_issues", `{"jql":"project = ATLAS"}`),
		}},
		providerStep{kind: toolsCall, text: "draft answer"},
		providerStep{kind: toolsCall, text: "final answer"},
	)

	o := newOrchestrator(t, pool, provider, newRegistry(t, search), orchestratorOptions{})
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	_, messages, err := agent.ReconstructTranscript(loadEvents(t, pool, seeded.runID))
	if err != nil {
		t.Fatalf("ReconstructTranscript: %v", err)
	}
	assertSameTranscript(t, messages, provider.lastCall(t).messages)

	var sawDraft, sawCheck bool
	for _, m := range messages {
		if m.Role == llm.RoleAssistant && m.Content == "draft answer" {
			sawDraft = true
		}
		if m.Role == llm.RoleUser && strings.Contains(m.Content, completenessCheckMarker) {
			sawCheck = true
		}
	}
	if !sawDraft {
		t.Error("the draft answer is missing from the reconstructed transcript")
	}
	if !sawCheck {
		t.Error("the completeness-check instruction is missing from the reconstructed transcript")
	}
}
