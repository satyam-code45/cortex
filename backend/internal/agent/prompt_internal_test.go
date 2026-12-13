package agent

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Demo mode must render a prompt byte-identical to the pre-split constant
// (testdata/system_prompt_demo.golden): run_started stores it and eval baselines depend on it.

func TestDemoSystemPromptIsByteIdenticalToThePreSplitPrompt(t *testing.T) {
	golden, err := os.ReadFile("testdata/system_prompt_demo.golden")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if systemPrompt != string(golden) {
		t.Errorf("the reassembled demo prompt differs from the pre-split constant\n"+
			"len(got) = %d, len(want) = %d\nfirst divergence: %s",
			len(systemPrompt), len(golden), firstDivergence(systemPrompt, string(golden)))
	}

	// canWrite false: the demo registry holds read tools only.
	got := buildSystemPrompt("2026-08-21", []string{"jira_search_issues", "notion_search"},
		Sources{Mode: ModeDemo}, false)
	want := string(golden) + "\n\nToday's date is 2026-08-21." +
		"\nTools available: jira_search_issues, notion_search."
	if got != want {
		t.Errorf("demo-mode buildSystemPrompt differs from the pre-split rendering\nfirst divergence: %s",
			firstDivergence(got, want))
	}
}

// firstDivergence shows where two strings first differ, for readable failures.
func firstDivergence(a, b string) string {
	limit := min(len(a), len(b))
	for i := range limit {
		if a[i] != b[i] {
			start := max(0, i-40)
			return fmt.Sprintf("at byte %d: got %q, want %q",
				i, a[start:min(len(a), i+40)], b[start:min(len(b), i+40)])
		}
	}
	return "one is a prefix of the other"
}

// The user-mode source guide lists only connected sources, never the demo
// knowledge base, and adds hop discipline only with more than one source.
func TestBuildSystemPromptUserModeCarriesOnlyConnectedSources(t *testing.T) {
	tests := []struct {
		name        string
		connected   []string
		wantParts   []string
		absentParts []string
	}{
		{
			name:      "jira only",
			connected: []string{"jira"},
			wantParts: []string{
				"For this run you can see JIRA — the system this user connected",
				"JIRA — the work itself",
				// Single source: the honest-gap rule replaces cross-source hops.
				"say so plainly and answer the part your source does hold",
			},
			absentParts: []string{
				"NOTION — the written record",
				"GMAIL — anything that came from outside",
				"KNOWLEDGE BASE",
				"You can see three systems",
				"ask which of the other two would record the missing half",
			},
		},
		{
			name:      "jira and gmail",
			connected: []string{"gmail", "jira"},
			wantParts: []string{
				"GMAIL and JIRA — the systems this user connected",
				"JIRA — the work itself",
				"GMAIL — anything that came from outside",
				// Two sources: the hop discipline is back.
				"When a source gives you\n   half an answer",
			},
			absentParts: []string{
				"NOTION — the written record",
				"KNOWLEDGE BASE",
				"You can see three systems",
			},
		},
		{
			name:      "all three connected",
			connected: []string{"gmail", "jira", "notion"},
			wantParts: []string{
				"GMAIL, JIRA and NOTION",
				"JIRA — the work itself",
				"NOTION — the written record",
				"GMAIL — anything that came from outside",
			},
			// The knowledge base indexes the demo corpus, so never promise it on a user run.
			absentParts: []string{"KNOWLEDGE BASE"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSystemPrompt("2026-08-21", nil, Sources{Mode: ModeUser, Connected: tt.connected}, false)
			for _, part := range tt.wantParts {
				if !strings.Contains(got, part) {
					t.Errorf("user-mode prompt lacks %q", part)
				}
			}
			for _, part := range tt.absentParts {
				if strings.Contains(got, part) {
					t.Errorf("user-mode prompt still contains %q", part)
				}
			}
			if !strings.Contains(got, "Today's date is 2026-08-21.") {
				t.Error("user-mode prompt lacks the date line")
			}
		})
	}
}

// A user run tells the model to translate plain-word questions into each tool's query language.
func TestUserPromptMakesTranslatingPlainLanguageTheModelsJob(t *testing.T) {
	got := buildSystemPrompt("2026-12-11", nil, Sources{Mode: ModeUser, Connected: []string{"gmail"}}, false)
	for _, want := range []string{"PLAIN LANGUAGE", "is your job,\nnever theirs", "Never ask them for keywords"} {
		if !strings.Contains(got, want) {
			t.Errorf("user prompt lacks %q", want)
		}
	}
	if strings.Index(got, "PLAIN LANGUAGE") > strings.Index(got, "Today's date is") {
		t.Error("the section must come before the date line it refers to")
	}
	if demo := buildSystemPrompt("2026-12-11", nil, Sources{Mode: ModeDemo}, false); strings.Contains(demo, "PLAIN LANGUAGE") {
		t.Error("the pinned demo prompt changed")
	}
}
