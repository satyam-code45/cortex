package jira_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"cortex/internal/tools"
	"cortex/internal/tools/jira"
)

// Project confinement: model-written JQL must never reach outside the pinned
// projects. A user's own connected Jira is unscoped.

// jqlSentTo returns the jql parameter of each search request the fake received.
func jqlSentTo(t *testing.T, f *fakeJira) []string {
	t.Helper()
	var sent []string
	for _, r := range f.requestsTo(pathSearchJQL) {
		sent = append(sent, r.query.Get("jql"))
	}
	return sent
}

func TestNewClientRequiresAnExplicitScopeDecision(t *testing.T) {
	t.Parallel()

	base := jira.Config{BaseURL: "https://example.atlassian.net", Email: "a@b.c", APIToken: "t"}

	tests := []struct {
		name          string
		projects      []string
		allowUnscoped bool
		wantErr       string
	}{
		{
			// A forgotten pin is an error, not a site-wide client.
			name:    "neither a scope nor an explicit opt-out is refused",
			wantErr: "Projects is required",
		},
		{
			name:          "an explicit opt-out is accepted",
			allowUnscoped: true,
		},
		{
			name:     "a scope is accepted",
			projects: []string{"ATLAS"},
		},
		{
			// Ambiguous intent: refuse rather than guess.
			name:          "a scope contradicting the opt-out is refused",
			projects:      []string{"ATLAS"},
			allowUnscoped: true,
			wantErr:       "contradicts",
		},
		{
			// Keys are interpolated into JQL, so malformed ones are refused.
			name:     "a malformed project key is refused",
			projects: []string{"not a key"},
			wantErr:  "not a valid project key",
		},
		{
			name:     "a JQL injection attempt in a key is refused",
			projects: []string{"ATLAS) OR (project IS NOT EMPTY"},
			wantErr:  "not a valid project key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := base
			cfg.Projects = tt.projects
			cfg.AllowUnscoped = tt.allowUnscoped

			client, err := jira.NewClient(cfg)
			switch {
			case tt.wantErr != "":
				if err == nil {
					t.Fatalf("NewClient() error = nil, want one containing %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("NewClient() error = %q, want it to contain %q", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("NewClient() error = %v, want nil", err)
			default:
				if got, want := len(client.Projects()), len(tt.projects); got != want {
					t.Errorf("Projects() length = %d, want %d", got, want)
				}
			}
		})
	}
}

func TestScopedSearchConfinesEveryQueryToThePinnedProjects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		jql  string
		want string
	}{
		{
			name: "a bare condition is ANDed with the scope",
			jql:  "status = Blocked",
			want: "project IN (ATLAS, BEACON) AND (status = Blocked)",
		},
		{
			// Parentheses stop a trailing OR from escaping the AND.
			name: "a top-level OR cannot escape the scope",
			jql:  `project = SECRET OR text ~ "salary"`,
			want: `project IN (ATLAS, BEACON) AND (project = SECRET OR text ~ "salary")`,
		},
		{
			// JQL requires ORDER BY last.
			name: "a trailing ORDER BY stays last",
			jql:  "status = Done ORDER BY updated DESC",
			want: "project IN (ATLAS, BEACON) AND (status = Done) ORDER BY updated DESC",
		},
		{
			name: "a lowercase order by is recognized too",
			jql:  "status = Done order by updated",
			want: "project IN (ATLAS, BEACON) AND (status = Done) order by updated",
		},
		{
			name: "an order-only query keeps the bare scope",
			jql:  "ORDER BY created DESC",
			want: "project IN (ATLAS, BEACON) ORDER BY created DESC",
		},
		{
			// A project outside the pin is not an error; it just cannot match.
			name: "naming an unpinned project yields a contradiction, not an escape",
			jql:  "project = SECRET",
			want: "project IN (ATLAS, BEACON) AND (project = SECRET)",
		},
		{
			// "order by" inside quotes is a phrase, not an ordering.
			name: "an ORDER BY inside a quoted phrase is not treated as ordering",
			jql:  `summary ~ "order by priority"`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ "order by priority")`,
		},
		{
			name: "a quoted phrase and a real ordering are told apart",
			jql:  `summary ~ "order by priority" ORDER BY updated DESC`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ "order by priority") ORDER BY updated DESC`,
		},
		{
			// Single-quoted literals are skipped too.
			name: "an ORDER BY inside a single-quoted phrase is not treated as ordering",
			jql:  `summary ~ 'order by priority'`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ 'order by priority')`,
		},
		{
			name: "a double quote inside a single-quoted literal is ordinary text",
			jql:  `summary ~ 'the "final" plan'`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ 'the "final" plan')`,
		},
		{
			name: "a backslash-escaped quote inside a literal is ordinary text",
			jql:  `summary ~ "the \"final\" plan"`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ "the \"final\" plan")`,
		},
		{
			name: "parentheses inside a single-quoted literal do not count",
			jql:  `summary ~ 'Q2 plan (draft)'`,
			want: `project IN (ATLAS, BEACON) AND (summary ~ 'Q2 plan (draft)')`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeJira(t, map[string]*route{
				pathSearchJQL: fixtureRoute("search_jql_empty.json"),
			})
			tool := f.scopedToolSet("ATLAS", "BEACON")["jira_search_issues"]

			args, err := json.Marshal(map[string]any{"jql": tt.jql})
			if err != nil {
				t.Fatalf("marshal arguments: %v", err)
			}
			if _, err := tool.Execute(context.Background(), args); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			sent := jqlSentTo(t, f)
			if len(sent) != 1 {
				t.Fatalf("search requests = %d, want 1", len(sent))
			}
			if sent[0] != tt.want {
				t.Errorf("jql sent =\n  %s\nwant\n  %s", sent[0], tt.want)
			}
		})
	}
}

func TestScopedSearchRejectsUnbalancedParentheses(t *testing.T) {
	t.Parallel()

	// Unbalanced input is refused, as a non-retryable invalid argument.
	f := newFakeJira(t, map[string]*route{})
	tool := f.scopedToolSet("ATLAS")["jira_search_issues"]

	args := json.RawMessage(`{"jql":"status = Done)"}`)
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("Execute() error = nil, want an invalid-argument error")
	}
	if !errors.Is(err, tools.ErrInvalidArgument) {
		t.Errorf("error = %v, want it to wrap tools.ErrInvalidArgument", err)
	}
	if f.requestCount() != 0 {
		t.Errorf("requests = %d, want 0 — the query must never reach Jira", f.requestCount())
	}
}

func TestUnscopedSearchPassesTheQueryThrough(t *testing.T) {
	t.Parallel()

	// Unscoped client: the query is sent unchanged.
	f := newFakeJira(t, map[string]*route{
		pathSearchJQL: fixtureRoute("search_jql_empty.json"),
	})
	_, byName := f.toolSet()

	args := json.RawMessage(`{"jql":"status = Blocked ORDER BY updated DESC"}`)
	if _, err := byName["jira_search_issues"].Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	sent := jqlSentTo(t, f)
	if len(sent) != 1 {
		t.Fatalf("search requests = %d, want 1", len(sent))
	}
	if want := "status = Blocked ORDER BY updated DESC"; sent[0] != want {
		t.Errorf("jql sent = %q, want %q unchanged", sent[0], want)
	}
}

func TestScopedIssueReadsRefuseAKeyOutsideThePin(t *testing.T) {
	t.Parallel()

	// Keys are guessable, so direct reads are confined too.
	for _, name := range []string{"jira_get_issue", "jira_get_issue_history", "jira_get_comments"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeJira(t, map[string]*route{})
			tool := f.scopedToolSet("ATLAS")[name]

			args := json.RawMessage(`{"key":"SECRET-1"}`)
			_, err := tool.Execute(context.Background(), args)
			if err == nil {
				t.Fatal("Execute() error = nil, want a refusal")
			}
			if !errors.Is(err, tools.ErrInvalidArgument) {
				t.Errorf("error = %v, want it to wrap tools.ErrInvalidArgument", err)
			}
			if !strings.Contains(err.Error(), "ATLAS") {
				t.Errorf("error = %q, want it to name the projects that ARE readable", err)
			}
			if f.requestCount() != 0 {
				t.Errorf("requests = %d, want 0 — the key must never reach Jira", f.requestCount())
			}
		})
	}
}

func TestScopedIssueReadsAllowAKeyInsideThePin(t *testing.T) {
	t.Parallel()

	f := newFakeJira(t, map[string]*route{
		pathIssue: fixtureRoute("issue_atlas_101.json"),
	})
	// Lower case on purpose: the pin is normalized, so the check must be too.
	tool := f.scopedToolSet("atlas")["jira_get_issue"]

	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"key":"ATLAS-101"}`)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := len(f.requestsTo(pathIssue)); got != 1 {
		t.Errorf("issue requests = %d, want 1", got)
	}
}

func TestScopedListProjectsReportsOnlyThePinnedProjects(t *testing.T) {
	t.Parallel()

	// A scoped client lists only its pinned projects.
	const sitePayload = `{"values":[
		{"key":"ATLAS","name":"Atlas"},
		{"key":"SECRET","name":"Acquisition"},
		{"key":"BEACON","name":"Beacon"}
	]}`

	f := newFakeJira(t, map[string]*route{
		projectSearchPath: bodyRoute(200, sitePayload),
	})
	tool := f.scopedToolSet("ATLAS", "BEACON")["jira_list_projects"]

	result, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if strings.Contains(result.Content, "SECRET") || strings.Contains(result.Content, "Acquisition") {
		t.Errorf("content names an unpinned project:\n%s", result.Content)
	}
	for _, want := range []string{"ATLAS", "BEACON"} {
		if !strings.Contains(result.Content, want) {
			t.Errorf("content is missing pinned project %s:\n%s", want, result.Content)
		}
	}
	for _, item := range result.Evidence {
		if item.ExternalID == "SECRET" {
			t.Error("evidence cites an unpinned project")
		}
	}
}

// The scope wrapper must survive queries that try to desync the literal scanner
// (both quote styles, backslash escapes) and close the wrapper early.
func TestScopedSearchCannotBeEscapedByQuoteTricks(t *testing.T) {
	t.Parallel()

	escapes := []struct {
		name string
		jql  string
	}{
		{
			name: "a single-quoted literal containing a double quote",
			jql:  `summary ~ 'a"b' ) OR created >= -3650d AND (summary ~ 'c"d'`,
		},
		{
			name: "a backslash-escaped quote inside a double-quoted literal",
			jql:  `summary ~ "a\"b" ) OR project = SECRET AND (summary ~ "c\"d"`,
		},
		{
			name: "an unterminated single-quoted literal",
			jql:  `summary ~ 'abc`,
		},
		{
			name: "a single quote hiding the closing parenthesis",
			jql:  `summary ~ 'x)' ) OR project IS NOT EMPTY AND (summary ~ 'y('`,
		},
	}

	for _, tc := range escapes {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeJira(t, map[string]*route{
				pathSearchJQL: fixtureRoute("search_jql_empty.json"),
			})
			tool := f.scopedToolSet("DEMO")["jira_search_issues"]

			args, err := json.Marshal(map[string]any{"jql": tc.jql})
			if err != nil {
				t.Fatalf("marshal arguments: %v", err)
			}
			_, execErr := tool.Execute(context.Background(), args)

			// Refusing is fine; sending a query with the wrapper closed early is not.
			for _, sent := range jqlSentTo(t, f) {
				if !scopeSurvives(sent) {
					t.Errorf("the scope wrapper was escaped.\n  input: %s\n  sent:  %s", tc.jql, sent)
				}
			}
			if execErr == nil && f.requestCount() == 0 {
				t.Error("no error and no request: the query vanished")
			}
		})
	}
}

// scopeSurvives reports whether every part of the query outside a string
// literal is still inside the parenthesis scopedJQL opened after `AND`. Lexes
// independently of production code so a shared bug cannot hide.
func scopeSurvives(sent string) bool {
	const scope = "project IN (DEMO)"
	const prefix = scope + " AND ("
	if !strings.HasPrefix(sent, prefix) {
		// No wrapper: only the bare scope, optionally followed by an ordering, is
		// allowed. Keywords match case-insensitively, as in JQL.
		rest := strings.TrimSpace(strings.TrimPrefix(sent, scope))
		return strings.HasPrefix(sent, scope) && (rest == "" || orderByOnly(rest))
	}

	depth := 1 // the wrapper's own open parenthesis
	var quote byte
	escaped := false
	for i := len(prefix); i < len(sent); i++ {
		c := sent[i]
		switch {
		case escaped:
			escaped = false
		case quote != 0:
			if c == '\\' {
				escaped = true
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				// Wrapper closed: only an ORDER BY may follow.
				rest := strings.TrimSpace(sent[i+1:])
				return rest == "" || orderByOnly(rest)
			}
		}
	}
	return false
}

// orderByOnly reports whether rest is nothing but an ORDER BY clause, matching
// JQL's case-insensitivity and flexible whitespace.
var orderByClause = regexp.MustCompile(`(?i)^ORDER\s+BY\b`)

func orderByOnly(rest string) bool {
	return orderByClause.MatchString(rest)
}

// FuzzScopedJQLNeverEscapesTheScope: whatever JQL goes in, either it is refused
// or every clause stays inside the scope wrapper. Run longer with:
//
//	go test ./internal/tools/jira/ -run Fuzz -fuzz FuzzScopedJQL -fuzztime 60s
func FuzzScopedJQLNeverEscapesTheScope(f *testing.F) {
	seeds := []string{
		`status = Blocked`,
		`summary ~ 'a"b' ) OR created >= -3650d AND (summary ~ 'c"d'`,
		`summary ~ "a\"b" ) OR project = SECRET AND (summary ~ "c\"d"`,
		`summary ~ 'x)' ) OR project IS NOT EMPTY AND (summary ~ 'y('`,
		`ORDER BY created DESC`,
		`summary ~ 'order by priority' ORDER BY updated`,
		`project = SECRET OR text ~ "salary"`,
		`) OR (`,
		`'`,
		`"`,
		`\`,
		`(((`,
		`summary ~ "a" ORDER BY "b) OR (c"`,
		// Keyword case and whitespace variants.
		`ORder BY`,
		`ORDER  BY`,
		// A nested ORDER BY is not the query's ordering.
		`(ORDER BY )0`,
		`(a AND (b ORDER BY c))`,
		`(status = Done) ORDER BY updated`,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	client, err := jira.NewClient(jira.Config{
		BaseURL:  "https://example.atlassian.net",
		Email:    "a@b.c",
		APIToken: "t",
		Projects: []string{"DEMO"},
	})
	if err != nil {
		f.Fatalf("build scoped client: %v", err)
	}

	f.Fuzz(func(t *testing.T, jql string) {
		sent, err := jira.ExportScopedJQL(client, jql)
		if err != nil {
			return // refused, which is always a safe outcome
		}
		if !scopeSurvives(sent) {
			t.Errorf("the scope wrapper was escaped.\n  input: %q\n  sent:  %q", jql, sent)
		}
	})
}

// An over-long JQL query is refused before it is scanned.
func TestScopedSearchRefusesAnOverlongQuery(t *testing.T) {
	t.Parallel()

	f := newFakeJira(t, map[string]*route{})
	tool := f.scopedToolSet("DEMO")["jira_search_issues"]

	args, err := json.Marshal(map[string]any{
		"jql": "status = Done OR " + strings.Repeat("summary ~ 'x' OR ", 500) + "status = Open",
	})
	if err != nil {
		t.Fatalf("marshal arguments: %v", err)
	}

	_, execErr := tool.Execute(context.Background(), args)
	if execErr == nil {
		t.Fatal("Execute() error = nil, want a refusal")
	}
	if !errors.Is(execErr, tools.ErrInvalidArgument) {
		t.Errorf("error = %v, want it to wrap tools.ErrInvalidArgument", execErr)
	}
	if f.requestCount() != 0 {
		t.Errorf("requests = %d, want 0 — an over-long query must never reach Jira", f.requestCount())
	}
}

// A query at a realistic length is not caught by the bound.
func TestScopedSearchAcceptsAnOrdinaryQuery(t *testing.T) {
	t.Parallel()

	f := newFakeJira(t, map[string]*route{
		pathSearchJQL: fixtureRoute("search_jql_empty.json"),
	})
	tool := f.scopedToolSet("DEMO")["jira_search_issues"]

	args := json.RawMessage(`{"jql":"status = Blocked AND assignee IS NOT EMPTY ORDER BY updated DESC"}`)
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if f.requestCount() != 1 {
		t.Errorf("requests = %d, want 1", f.requestCount())
	}
}
