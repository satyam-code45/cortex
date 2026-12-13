package jira

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"cortex/internal/tools"
)

// The indexing crawl. It lives here to share the live tools' comment fetch and
// ADF flattening, so the indexed copy matches what the agent reads live.

const (
	// IndexMaxIssues is the default ceiling on one crawl.
	IndexMaxIssues = 400

	// indexFieldSet is wider than searchFields: it needs the description.
	indexFieldSet = "key,summary,description,status,assignee,reporter,priority,issuetype,resolution,project,parent,duedate,created,updated,labels"

	// indexOrder puts recent issues first so a capped crawl keeps the live end.
	// Atlassian rejects a sort-only JQL as unbounded; buildJQL adds the restriction.
	indexOrder = "ORDER BY updated DESC"
)

// Source adapts a Client to the indexing pipeline.
type Source struct {
	client *Client
	limit  int
	// projects restricts the crawl; empty means every visible project.
	projects []string
	logger   *slog.Logger
}

var _ tools.DocumentSource = (*Source)(nil)

// NewSource builds the indexing source. limit <= 0 uses IndexMaxIssues; empty
// projects means every project the account can see.
func NewSource(c *Client, limit int, projects []string, logger *slog.Logger) *Source {
	if limit <= 0 {
		limit = IndexMaxIssues
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Source{client: c, limit: limit, projects: projects, logger: logger}
}

// Name identifies the source.
func (s *Source) Name() string { return sourceJira }

// FetchAll crawls issues and folds each one's comment thread into its document.
// Comments are rarely self-contained, so they stay with their issue rather than
// being embedded separately. Costs one extra request per issue.
func (s *Source) FetchAll(ctx context.Context) ([]tools.Document, error) {
	jql, err := s.buildJQL(ctx)
	if err != nil {
		return nil, err
	}

	issues, err := s.searchForIndex(ctx, jql)
	if err != nil {
		return nil, err
	}

	documents := make([]tools.Document, 0, len(issues))
	for _, iss := range issues {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		comments, _, err := s.client.fetchComments(ctx, iss.Key)
		if err != nil {
			// Index the issue anyway; the next run picks the comments up.
			s.logger.Warn("jira: indexing an issue without its comments",
				"issue", iss.Key, "error", err)
		}

		documents = append(documents, tools.Document{
			Source:     sourceJira,
			ExternalID: iss.Key,
			Title:      fmt.Sprintf("%s %s", iss.Key, iss.Fields.Summary),
			URL:        s.client.BrowseURL(iss.Key),
			Content:    renderIssueDocument(iss, comments),
			Metadata: map[string]any{
				"status":   iss.Fields.Status.name("unknown"),
				"assignee": iss.Fields.Assignee.display("unassigned"),
				"type":     iss.Fields.IssueType.name("unknown"),
				"labels":   iss.Fields.Labels,
				"due_date": iss.Fields.DueDate,
				"comments": len(comments),
			},
			Timestamp: parseJiraTime(iss.Fields.Updated),
		})
	}
	return documents, nil
}

// buildJQL produces the crawl query, bounded by a project list (discovered from
// the site when none is configured) rather than a date window that would
// eventually drop old issues.
func (s *Source) buildJQL(ctx context.Context) (string, error) {
	keys := s.projects
	if len(keys) == 0 {
		projects, err := s.client.listProjects(ctx)
		if err != nil {
			return "", fmt.Errorf("jira: discover projects to index: %w", err)
		}
		for _, p := range projects {
			keys = append(keys, p.Key)
		}
	}

	// Keys are interpolated into JQL, so they are validated.
	valid := make([]string, 0, len(keys))
	for _, key := range keys {
		normalized := strings.ToUpper(strings.TrimSpace(key))
		if normalized == "" {
			continue
		}
		if !projectKeyPattern.MatchString(normalized) {
			s.logger.Warn("jira: skipping an invalid project key for the index crawl", "key", key)
			continue
		}
		valid = append(valid, normalized)
	}

	if len(valid) == 0 {
		// An unbounded query would be rejected anyway; name the real problem.
		return "", fmt.Errorf("jira: no valid projects to index (configured: %d)", len(s.projects))
	}

	return fmt.Sprintf("project IN (%s) %s", strings.Join(valid, ", "), indexOrder), nil
}

// searchForIndex runs the crawl query with indexFieldSet, which unlike
// searchIssues includes the description.
func (s *Source) searchForIndex(ctx context.Context, jql string) ([]issue, error) {
	var (
		collected []issue
		pageToken string
	)

	for len(collected) < s.limit {
		query := url.Values{}
		query.Set("jql", jql)
		query.Set("fields", indexFieldSet)
		query.Set("maxResults", strconv.Itoa(min(s.limit-len(collected), searchPageSize)))
		if pageToken != "" {
			query.Set("nextPageToken", pageToken)
		}

		var page searchResponse
		if err := s.client.get(ctx, "/rest/api/3/search/jql", query, &page); err != nil {
			return nil, fmt.Errorf("jira: list issues for indexing: %w", err)
		}
		collected = append(collected, page.Issues...)

		if page.NextPageToken == "" || page.IsLast || len(page.Issues) == 0 {
			break
		}
		pageToken = page.NextPageToken
	}

	return collected[:min(len(collected), s.limit)], nil
}

// renderIssueDocument flattens an issue and its thread into indexable text.
// Fields are written as prose ("Status: Blocked") so they embed and retrieve well.
func renderIssueDocument(iss issue, comments []comment) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# %s: %s\n\n", iss.Key, iss.Fields.Summary)
	fmt.Fprintf(&b, "Project: %s. Type: %s. Status: %s. Priority: %s.\n",
		projectName(iss.Fields.Project),
		iss.Fields.IssueType.name("unknown"),
		iss.Fields.Status.name("unknown"),
		iss.Fields.Priority.name("none"))
	fmt.Fprintf(&b, "Assignee: %s. Reporter: %s. Due: %s. Updated: %s.\n",
		iss.Fields.Assignee.display("unassigned"),
		iss.Fields.Reporter.display("unknown"),
		formatDate(iss.Fields.DueDate),
		formatDate(iss.Fields.Updated))
	if len(iss.Fields.Labels) > 0 {
		fmt.Fprintf(&b, "Labels: %s.\n", strings.Join(iss.Fields.Labels, ", "))
	}
	if iss.Fields.Parent != nil && iss.Fields.Parent.Key != "" {
		fmt.Fprintf(&b, "Parent: %s %s.\n", iss.Fields.Parent.Key, iss.Fields.Parent.Fields.Summary)
	}

	if description := ADFToText(iss.Fields.Description); strings.TrimSpace(description) != "" {
		b.WriteString("\n## Description\n\n")
		b.WriteString(description)
		b.WriteString("\n")
	}

	if len(comments) > 0 {
		b.WriteString("\n## Comments\n")
		for _, c := range comments {
			body := strings.TrimSpace(ADFToText(c.Body))
			if body == "" {
				continue
			}
			// Leading blank line so the chunker splits between comments.
			fmt.Fprintf(&b, "\n%s — %s:\n%s\n",
				formatDate(c.Created), c.Author.display("unknown"), body)
		}
	}

	return b.String()
}

// projectName reads a possibly-absent project reference.
func projectName(p *projectValue) string {
	if p == nil || p.Name == "" {
		return "unknown"
	}
	return p.Name
}
