package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"cortex/internal/tools"
)

type namedTool string

func (n namedTool) Name() string            { return string(n) }
func (n namedTool) Description() string     { return "stub" }
func (n namedTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (n namedTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{}, nil
}

func stubRegistry(t *testing.T, names ...string) *tools.Registry {
	t.Helper()
	list := make([]tools.Tool, 0, len(names))
	for _, n := range names {
		list = append(list, namedTool(n))
	}
	reg, err := tools.NewRegistry(list...)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestRestrictSources(t *testing.T) {
	demo := []string{"gmail_search", "jira_search_issues", "jira_create_issue", "notion_search", "search_knowledge_base", "delegate_to_claude_code"}
	tests := []struct {
		name      string
		chosen    []string
		wantTools []string
		wantKept  []string
		wantErr   error
		unchanged bool
	}{
		{name: "no choice keeps everything", chosen: nil, unchanged: true},
		{name: "choosing every source keeps everything", chosen: []string{"gmail", "jira", "notion"}, unchanged: true},
		{
			name:      "one source drops the others and the knowledge base",
			chosen:    []string{"jira"},
			wantTools: []string{"delegate_to_claude_code", "jira_create_issue", "jira_search_issues"},
			wantKept:  []string{"jira"},
		},
		{
			name:      "two sources",
			chosen:    []string{"gmail", "notion"},
			wantTools: []string{"delegate_to_claude_code", "gmail_search", "notion_search"},
			wantKept:  []string{"gmail", "notion"},
		},
		{
			name:      "a source the workspace lacks leaves nothing to search",
			chosen:    []string{"gmail"},
			wantTools: []string{"delegate_to_claude_code"},
			wantErr:   ErrNoChosenSources,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			names := demo
			if errors.Is(tc.wantErr, ErrNoChosenSources) {
				names = []string{"jira_search_issues", "delegate_to_claude_code"}
			}
			reg := stubRegistry(t, names...)
			src := Sources{Mode: ModeDemo}
			got, gotSrc, err := restrictSources(reg, src, tc.chosen)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.unchanged {
				if got != reg || gotSrc.Chosen {
					t.Fatalf("expected the registry and sources unchanged, got %v %+v", got.Names(), gotSrc)
				}
				return
			}
			if !slices.Equal(got.Names(), tc.wantTools) {
				t.Errorf("tools = %v, want %v", got.Names(), tc.wantTools)
			}
			if !gotSrc.Chosen || !slices.Equal(gotSrc.Connected, tc.wantKept) {
				t.Errorf("sources = %+v, want chosen with %v", gotSrc, tc.wantKept)
			}
		})
	}
}

func TestRestrictedPromptNamesOnlyTheChosenSources(t *testing.T) {
	p := buildSystemPrompt("2026-12-10", []string{"jira_search_issues"}, Sources{Mode: ModeDemo, Connected: []string{"jira"}, Chosen: true}, false)
	if !strings.Contains(p, "JIRA — the system the user chose for this question") {
		t.Errorf("prompt does not name the chosen source:\n%s", p)
	}
	if strings.Contains(p, "knowledge base (search_knowledge_base)") || strings.Contains(p, "- GMAIL") {
		t.Errorf("prompt still describes a source the run cannot reach:\n%s", p)
	}
}
