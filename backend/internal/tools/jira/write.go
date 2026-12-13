package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Write operations against Jira. cmd/seed calls these directly; the agent's
// write tools only reach them after a human approves the proposal.

// projectKeyPattern matches a Jira project key: uppercase, starts with a letter.
var projectKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// maxSummaryPages is a runaway backstop for the idempotency scan, not a real limit.
const maxSummaryPages = 200

// KanbanTemplateKey creates a team-managed kanban board, which is what a free
// site offers. SimpleTemplateKey is the fallback if a site rejects it.
const (
	KanbanTemplateKey = "com.pyxis.greenhopper.jira:gh-simplified-agility-kanban"
	SimpleTemplateKey = "com.pyxis.greenhopper.jira:gh-simplified-basic"
)

// Project is a Jira project, narrowed to what the seeder needs. ID is a
// json.Number because POST /project returns a number and GET returns a string.
type Project struct {
	ID   json.Number `json:"id"`
	Key  string      `json:"key"`
	Name string      `json:"name"`
	// IssueTypes is populated by GET /project/{key} only, not by project search.
	IssueTypes []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Subtask bool   `json:"subtask"`
	} `json:"issueTypes"`
}

// Account describes the account an API token authenticates as. Email may be
// empty: Atlassian privacy settings can hide it even on /myself.
type Account struct {
	AccountID   string
	DisplayName string
	Email       string
}

// Myself returns the account the API token authenticates as. It doubles as the
// live credential check when a user pastes a key.
func (c *Client) Myself(ctx context.Context) (Account, error) {
	var user userValue
	if err := c.get(ctx, "/rest/api/3/myself", nil, &user); err != nil {
		return Account{}, fmt.Errorf("get current user: %w", err)
	}
	if user.AccountID == "" {
		return Account{}, errors.New("jira: /myself returned no accountId")
	}
	return Account{
		AccountID:   user.AccountID,
		DisplayName: user.DisplayName,
		Email:       user.EmailAddress,
	}, nil
}

// CurrentUser returns the account the API token authenticates as.
func (c *Client) CurrentUser(ctx context.Context) (accountID, displayName string, err error) {
	account, err := c.Myself(ctx)
	if err != nil {
		return "", "", err
	}
	return account.AccountID, account.DisplayName, nil
}

// GetProject looks up a project by key. It returns (nil, nil) when the project
// does not exist.
func (c *Client) GetProject(ctx context.Context, key string) (*Project, error) {
	if !projectKeyPattern.MatchString(key) {
		return nil, fmt.Errorf("jira: %q is not a valid project key", key)
	}
	var project Project
	err := c.get(ctx, "/rest/api/3/project/"+url.PathEscape(key), nil, &project)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.NotFound() {
			return nil, nil
		}
		return nil, fmt.Errorf("get project %s: %w", key, err)
	}
	return &project, nil
}

// projectSearchResponse is the body of GET /rest/api/3/project/search.
type projectSearchResponse struct {
	Values []Project `json:"values"`
	IsLast bool      `json:"isLast"`
}

// listProjects returns the projects visible to the account, filtered to the pin
// for a scoped client so it never leaks other project keys. Uses the paged
// /project/search; the deprecated /project is unbounded.
func (c *Client) listProjects(ctx context.Context) ([]Project, error) {
	query := url.Values{}
	query.Set("maxResults", strconv.Itoa(maxProjectsListed))
	query.Set("orderBy", "key")

	var resp projectSearchResponse
	if err := c.get(ctx, "/rest/api/3/project/search", query, &resp); err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	if len(c.projects) == 0 {
		return resp.Values, nil
	}
	confined := make([]Project, 0, len(c.projects))
	for _, p := range resp.Values {
		if slices.Contains(c.projects, strings.ToUpper(p.Key)) {
			confined = append(confined, p)
		}
	}
	return confined, nil
}

// ProjectSpec describes a project to create.
type ProjectSpec struct {
	Key           string
	Name          string
	Description   string
	LeadAccountID string
}

// CreateProject creates a team-managed software project, falling back to the
// basic template if the site rejects kanban.
func (c *Client) CreateProject(ctx context.Context, spec ProjectSpec) (*Project, error) {
	if !projectKeyPattern.MatchString(spec.Key) {
		return nil, fmt.Errorf("jira: %q is not a valid project key (2-10 uppercase chars)", spec.Key)
	}

	attempt := func(templateKey string) (*Project, error) {
		body := map[string]any{
			"key":                spec.Key,
			"name":               spec.Name,
			"projectTypeKey":     "software",
			"projectTemplateKey": templateKey,
			"assigneeType":       "PROJECT_LEAD",
		}
		if spec.Description != "" {
			body["description"] = spec.Description
		}
		if spec.LeadAccountID != "" {
			body["leadAccountId"] = spec.LeadAccountID
		}
		var project Project
		if err := c.post(ctx, "/rest/api/3/project", body, &project); err != nil {
			return nil, err
		}
		return &project, nil
	}

	project, err := attempt(KanbanTemplateKey)
	if err == nil {
		return project, nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 400 {
		c.logger.Warn("jira: kanban template rejected, retrying with the basic template",
			"project", spec.Key, "error", err)
		project, fallbackErr := attempt(SimpleTemplateKey)
		if fallbackErr == nil {
			return project, nil
		}
		// Join both: the fallback may have failed for an unrelated reason.
		return nil, fmt.Errorf("create project %s: %w", spec.Key, errors.Join(err, fallbackErr))
	}
	return nil, fmt.Errorf("create project %s: %w", spec.Key, err)
}

// IssueSpec describes an issue to create.
type IssueSpec struct {
	ProjectKey  string
	Summary     string
	Description string
	IssueType   string
	Priority    string
	Labels      []string
	DueDate     string // YYYY-MM-DD, empty for none
}

// CreateIssue creates one issue and returns its key. If Jira rejects optional
// fields (they depend on the project's screens), it retries without them.
func (c *Client) CreateIssue(ctx context.Context, spec IssueSpec) (string, error) {
	if spec.Summary == "" {
		return "", errors.New("jira: issue summary is required")
	}

	build := func(stage int) map[string]any {
		fields := map[string]any{
			"project":   map[string]string{"key": spec.ProjectKey},
			"summary":   spec.Summary,
			"issuetype": map[string]string{"name": issueTypeOr(spec.IssueType)},
		}
		if spec.Description != "" {
			fields["description"] = TextToADF(spec.Description)
		}
		// Stage 0: all fields. 1: no priority. 2: no labels or due date either.
		if stage < 1 && spec.Priority != "" {
			fields["priority"] = map[string]string{"name": spec.Priority}
		}
		if stage < 2 {
			if len(spec.Labels) > 0 {
				fields["labels"] = sanitizeLabels(spec.Labels)
			}
			if spec.DueDate != "" {
				fields["duedate"] = spec.DueDate
			}
		}
		return map[string]any{"fields": fields}
	}

	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}

	// Priority is decorative and goes first. Labels (the intended owner) and the
	// due date (an eval fact) go last, and loudly.
	firstErr := c.post(ctx, "/rest/api/3/issue", build(0), &created)
	if firstErr == nil {
		return created.Key, nil
	}
	var apiErr *APIError
	if !errors.As(firstErr, &apiErr) || apiErr.StatusCode != 400 {
		return "", fmt.Errorf("create issue in %s: %w", spec.ProjectKey, firstErr)
	}

	for stage := 1; stage <= 2; stage++ {
		if stage == 1 {
			c.logger.Warn("jira: issue rejected, retrying without priority",
				"project", spec.ProjectKey, "summary", spec.Summary, "error", firstErr)
		} else {
			c.logger.Error("jira: issue rejected, retrying without labels and due date — "+
				"the intended owner and the original deadline will NOT be recorded on this issue",
				"project", spec.ProjectKey, "summary", spec.Summary)
		}
		if err := c.post(ctx, "/rest/api/3/issue", build(stage), &created); err == nil {
			return created.Key, nil
		}
	}
	return "", fmt.Errorf("create issue in %s: %w", spec.ProjectKey, firstErr)
}

// AddComment posts a comment. text is converted to ADF, which REST v3 requires.
func (c *Client) AddComment(ctx context.Context, issueKey, text string) error {
	key, err := normalizeIssueKey(issueKey)
	if err != nil {
		return err
	}
	body := map[string]any{"body": TextToADF(text)}
	if err := c.post(ctx, "/rest/api/3/issue/"+url.PathEscape(key)+"/comment", body, nil); err != nil {
		return fmt.Errorf("add comment to %s: %w", key, err)
	}
	return nil
}

// SetDueDate sets or changes an issue's due date. Each call writes a changelog
// row, which is the only evidence a deadline moved.
func (c *Client) SetDueDate(ctx context.Context, issueKey, dueDate string) error {
	key, err := normalizeIssueKey(issueKey)
	if err != nil {
		return err
	}
	body := map[string]any{"fields": map[string]any{"duedate": dueDate}}
	if err := c.put(ctx, "/rest/api/3/issue/"+url.PathEscape(key), body, nil); err != nil {
		return fmt.Errorf("set due date on %s: %w", key, err)
	}
	return nil
}

// Transition is an available workflow transition.
type Transition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   struct {
		Name string `json:"name"`
	} `json:"to"`
}

// Transitions lists the transitions currently available on an issue. IDs are
// per-project and depend on current status, so re-read before each move.
func (c *Client) Transitions(ctx context.Context, issueKey string) ([]Transition, error) {
	key, err := normalizeIssueKey(issueKey)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Transitions []Transition `json:"transitions"`
	}
	path := "/rest/api/3/issue/" + url.PathEscape(key) + "/transitions"
	if err := c.get(ctx, path, nil, &resp); err != nil {
		return nil, fmt.Errorf("list transitions for %s: %w", key, err)
	}
	return resp.Transitions, nil
}

// TransitionToStatus moves an issue to the named status, matching the
// transition's destination status first and its name as a fallback.
func (c *Client) TransitionToStatus(ctx context.Context, issueKey, statusName string) error {
	key, err := normalizeIssueKey(issueKey)
	if err != nil {
		return err
	}
	available, err := c.Transitions(ctx, key)
	if err != nil {
		return err
	}

	// Both passes compare trimmed and case-insensitively.
	target := strings.ToLower(strings.TrimSpace(statusName))
	match := func(candidate string) bool {
		return strings.ToLower(strings.TrimSpace(candidate)) == target
	}
	var chosen *Transition
	for i := range available {
		if match(available[i].To.Name) {
			chosen = &available[i]
			break
		}
	}
	if chosen == nil {
		for i := range available {
			if match(available[i].Name) {
				chosen = &available[i]
				break
			}
		}
	}
	if chosen == nil {
		names := make([]string, 0, len(available))
		for _, t := range available {
			names = append(names, fmt.Sprintf("%s→%s", t.Name, t.To.Name))
		}
		return fmt.Errorf("no transition on %s leads to status %q (available: %s)",
			key, statusName, strings.Join(names, ", "))
	}

	body := map[string]any{"transition": map[string]string{"id": chosen.ID}}
	path := "/rest/api/3/issue/" + url.PathEscape(key) + "/transitions"
	if err := c.post(ctx, path, body, nil); err != nil {
		return fmt.Errorf("transition %s to %s: %w", key, statusName, err)
	}
	return nil
}

// ListIssueSummaries maps every existing summary in a project to its issue key,
// for seeder idempotency. JQL `summary ~` is fuzzy, so exact matching is done here.
func (c *Client) ListIssueSummaries(ctx context.Context, projectKey string) (map[string]string, error) {
	if !projectKeyPattern.MatchString(projectKey) {
		return nil, fmt.Errorf("jira: %q is not a valid project key", projectKey)
	}

	byName := make(map[string]string)
	pageToken := ""
	// Bounded and guarded against a cursor that never advances.
	for page := 0; page < maxSummaryPages; page++ {
		query := url.Values{}
		query.Set("jql", fmt.Sprintf("project = %s ORDER BY created ASC", projectKey))
		query.Set("fields", "summary")
		query.Set("maxResults", strconv.Itoa(searchPageSize))
		if pageToken != "" {
			query.Set("nextPageToken", pageToken)
		}

		var resp searchResponse
		if err := c.get(ctx, "/rest/api/3/search/jql", query, &resp); err != nil {
			return nil, fmt.Errorf("list existing issues in %s: %w", projectKey, err)
		}
		for _, iss := range resp.Issues {
			// Keep the oldest if an interrupted run left a duplicate.
			if _, seen := byName[iss.Fields.Summary]; !seen {
				byName[iss.Fields.Summary] = iss.Key
			}
		}
		if resp.NextPageToken == "" || resp.IsLast || len(resp.Issues) == 0 {
			break
		}
		if resp.NextPageToken == pageToken {
			return nil, fmt.Errorf("list existing issues in %s: cursor did not advance", projectKey)
		}
		pageToken = resp.NextPageToken
	}
	return byName, nil
}

// issueTypeOr defaults a blank issue type to Task, which every software
// template provides.
func issueTypeOr(issueType string) string {
	if strings.TrimSpace(issueType) == "" {
		return "Task"
	}
	return issueType
}

// sanitizeLabels makes labels acceptable to Jira, which rejects whitespace:
// "Priya Raman" becomes "priya-raman".
func sanitizeLabels(labels []string) []string {
	out := make([]string, 0, len(labels))
	seen := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		cleaned := strings.ToLower(strings.Join(strings.Fields(label), "-"))
		cleaned = strings.Trim(cleaned, "-")
		if cleaned == "" {
			continue
		}
		if _, dup := seen[cleaned]; dup {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

// IssueUpdate is a set of field changes to apply to an existing issue. Fields
// are pointers so "unchanged" (nil) differs from "clear" (empty).
type IssueUpdate struct {
	Summary     *string
	Description *string
	DueDate     *string
	Labels      *[]string
}

// Empty reports whether the update would change nothing.
func (u IssueUpdate) Empty() bool {
	return u.Summary == nil && u.Description == nil && u.DueDate == nil && u.Labels == nil
}

// UpdateIssue applies field changes to one issue. Unlike CreateIssue it never
// sheds fields: a human approved the whole set, so partial success is worse.
func (c *Client) UpdateIssue(ctx context.Context, issueKey string, update IssueUpdate) error {
	key, err := normalizeIssueKey(issueKey)
	if err != nil {
		return err
	}
	if update.Empty() {
		return fmt.Errorf("jira: update of %s changes no fields", key)
	}

	fields := map[string]any{}
	if update.Summary != nil {
		fields["summary"] = *update.Summary
	}
	if update.Description != nil {
		fields["description"] = TextToADF(*update.Description)
	}
	if update.DueDate != nil {
		// An empty string clears the date; Jira wants null rather than "".
		if *update.DueDate == "" {
			fields["duedate"] = nil
		} else {
			fields["duedate"] = *update.DueDate
		}
	}
	if update.Labels != nil {
		fields["labels"] = sanitizeLabels(*update.Labels)
	}

	if err := c.put(ctx, "/rest/api/3/issue/"+url.PathEscape(key), map[string]any{"fields": fields}, nil); err != nil {
		return fmt.Errorf("update %s: %w", key, err)
	}
	return nil
}

// IssueTypeNames lists the issue type names a project accepts, sorted. Used at
// proposal time so a bad type is caught before approval.
func (c *Client) IssueTypeNames(ctx context.Context, projectKey string) ([]string, error) {
	project, err := c.GetProject(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, fmt.Errorf("jira: no project %q", projectKey)
	}
	names := make([]string, 0, len(project.IssueTypes))
	for _, t := range project.IssueTypes {
		if t.Name != "" {
			names = append(names, t.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}
