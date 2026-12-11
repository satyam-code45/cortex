package agent_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"cortex/internal/agent"
	"cortex/internal/llm"
)

// A question limited to Gmail runs with only Gmail's tools: the model is
// never offered Jira or the knowledge base, run_started says so, and the
// excluded tools never execute.
func TestChosenSourcesNarrowTheRun(t *testing.T) {
	pool := testPool(t)
	seeded := seedRun(t, pool, "who told us about the delay?")
	if _, err := pool.Exec(context.Background(),
		`UPDATE agent_runs SET sources = ARRAY['gmail'] WHERE id = $1`, seeded.runID); err != nil {
		t.Fatalf("set sources: %v", err)
	}

	jira := &fakeTool{name: "jira_search_issues"}
	kb := &fakeTool{name: "search_knowledge_base"}
	gmail := &fakeTool{name: "gmail_search"}

	provider := newFakeProvider(t,
		providerStep{kind: toolsCall, toolCalls: []llm.ToolCall{
			{ID: "call-1", Name: "gmail_search", Arguments: json.RawMessage(`{"q":"delay"}`)},
		}},
		providerStep{kind: toolsCall, text: "Ines Brandt, by email"},
	)
	o := newSourcesOrchestrator(t, pool, provider, newRegistry(t, jira, kb, gmail), nil)
	if err := o.Run(context.Background(), seeded.runID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if run := loadRun(t, pool, seeded.runID); run.status != "completed" {
		t.Fatalf("run status = %q, want completed (error %v)", run.status, run.errText)
	}
	if jira.executions() != 0 || kb.executions() != 0 || gmail.executions() != 1 {
		t.Errorf("executions jira=%d kb=%d gmail=%d, want 0 0 1", jira.executions(), kb.executions(), gmail.executions())
	}

	started := runStartedOf(t, pool, seeded.runID)
	var names []string
	for _, n := range started["tools"].([]any) {
		names = append(names, n.(string))
	}
	if !slices.Equal(names, []string{"gmail_search"}) {
		t.Errorf("run_started tools = %v, want only gmail_search", names)
	}
	mode, connected := sourcesOf(t, started)
	src := started["sources"].(map[string]any)
	if mode != agent.ModeDemo || len(connected) != 1 || connected[0] != "gmail" || src["chosen"] != true {
		t.Errorf("run_started sources = %v, want demo, chosen, [gmail]", src)
	}
}
