package main

// Jira seeding: projects, issues, and their replayed history.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cortex/internal/config"
	"cortex/internal/tools/jira"
)

const seedTimeout = 30 * time.Minute

// person is a synthetic employee; only the name is used.
type person struct {
	Name string `json:"name"`
	Role string `json:"role"`
	Team string `json:"team"`
}

type project struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Lead        string `json:"lead"`
}

// companyFile is the shape of company.json.
type companyFile struct {
	Company     string    `json:"company"`
	Description string    `json:"description"`
	People      []person  `json:"people"`
	Projects    []project `json:"projects"`
}

// issueFixture is one issue to seed, with the history to replay onto it.
type issueFixture struct {
	Project     string           `json:"project"`
	Type        string           `json:"type"`
	Summary     string           `json:"summary"`
	Description string           `json:"description"`
	Owner       string           `json:"owner"`
	Priority    string           `json:"priority"`
	Labels      []string         `json:"labels"`
	DueDate     string           `json:"due_date"`
	DueChanges  []string         `json:"due_date_changes"`
	Transitions []string         `json:"transitions"`
	Comments    []commentFixture `json:"comments"`
}

type commentFixture struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

// mutations counts the API calls this fixture will make, for the dry run.
func (f issueFixture) mutations() int {
	// Two per transition: available transitions must be read before each move.
	return 1 + len(f.Comments) + len(f.DueChanges) + 2*len(f.Transitions)
}
func runJira(logger *slog.Logger, confirm bool, fixturesDir, only string, limit int) error {
	dir, err := resolveFixturesDir(fixturesDir)
	if err != nil {
		return err
	}

	var co companyFile
	if err := readJSON(filepath.Join(dir, "company.json"), &co); err != nil {
		return err
	}
	var fixtures []issueFixture
	if err := readJSON(filepath.Join(dir, "issues.json"), &fixtures); err != nil {
		return err
	}

	projects := co.Projects
	if only != "" {
		only = strings.ToUpper(only)
		projects = filterProjects(projects, only)
		if len(projects) == 0 {
			return fmt.Errorf("no project %q in company.json", only)
		}
		fixtures = filterIssues(fixtures, only)
	}
	if limit > 0 && limit < len(fixtures) {
		fixtures = fixtures[:limit]
	}

	logger.Info("fixtures loaded",
		"dir", dir, "company", co.Company, "people", len(co.People),
		"projects", len(projects), "issues", len(fixtures))

	if !confirm {
		reportPlan(logger, projects, fixtures)
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	client, err := jira.NewClient(jira.Config{
		BaseURL:  cfg.JiraBaseURL,
		Email:    cfg.JiraEmail,
		APIToken: cfg.JiraAPIToken,
		// Operator CLI that creates the projects, so it can't be scoped to them.
		AllowUnscoped: true,
		// Jira throttles bulk writes with Retry-After of 30-60s; honour it.
		MaxRetryDelay: 90 * time.Second,
		Logger:        logger,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, seedTimeout)
	defer cancel()

	accountID, displayName, err := client.CurrentUser(ctx)
	if err != nil {
		return err
	}
	logger.Info("authenticated to jira", "account", displayName, "base_url", cfg.JiraBaseURL)

	s := &seeder{client: client, logger: logger, leadAccountID: accountID}

	if err := s.ensureProjects(ctx, projects); err != nil {
		return err
	}
	if err := s.loadExisting(ctx, projects); err != nil {
		return err
	}
	return s.seedIssues(ctx, fixtures)
}

// seeder holds the state shared across the seed.
type seeder struct {
	client        *jira.Client
	logger        *slog.Logger
	leadAccountID string

	// existing maps summary to issue key, for idempotency. One search per project,
	// since JQL `summary ~` is fuzzy and per-issue lookups would be wrong.
	existing map[string]string

	created int
	skipped int
	failed  int

	// partialKey is set once the issue exists so a replay failure can name it.
	partialKey string
	// partial collects the keys of issues that exist with incomplete history.
	partial []string
}

// ensureProjects creates missing projects and never touches existing ones
// (the site has a pre-existing KAN project that isn't ours).
func (s *seeder) ensureProjects(ctx context.Context, projects []project) error {
	for _, p := range projects {
		found, err := s.client.GetProject(ctx, p.Key)
		if err != nil {
			return err
		}
		if found != nil {
			s.logger.Info("project already exists", "key", found.Key, "name", found.Name)
			continue
		}
		created, err := s.client.CreateProject(ctx, jira.ProjectSpec{
			Key:           p.Key,
			Name:          p.Name,
			Description:   p.Description,
			LeadAccountID: s.leadAccountID,
		})
		if err != nil {
			return err
		}
		// The create response has no name, so log the fixture's.
		s.logger.Info("project created", "key", created.Key, "name", p.Name)
	}
	return nil
}

// loadExisting reads the summaries already present in each project.
func (s *seeder) loadExisting(ctx context.Context, projects []project) error {
	s.existing = make(map[string]string)
	for _, p := range projects {
		summaries, err := s.client.ListIssueSummaries(ctx, p.Key)
		if err != nil {
			return err
		}
		for summary, key := range summaries {
			s.existing[summary] = key
		}
		s.logger.Info("existing issues read", "project", p.Key, "count", len(summaries))
	}
	return nil
}

// seedIssues creates each missing issue and replays its history. Per-issue
// failures are logged and skipped; the seed is idempotent.
func (s *seeder) seedIssues(ctx context.Context, fixtures []issueFixture) error {
	for i, f := range fixtures {
		if ctx.Err() != nil {
			return fmt.Errorf("seed interrupted after %d issues: %w", i, ctx.Err())
		}
		if key, exists := s.existing[f.Summary]; exists {
			s.skipped++
			s.logger.Debug("issue already seeded, skipping", "key", key, "summary", f.Summary)
			continue
		}
		if err := s.seedIssue(ctx, f); err != nil {
			s.failed++
			// Partial issues are not self-healing: a re-run skips them. Log the key
			// so an operator can delete it and re-run.
			s.logger.Error("failed to seed issue",
				"project", f.Project, "summary", f.Summary,
				"partial_key", s.partialKey, "error", err)
			if s.partialKey != "" {
				s.partial = append(s.partial, s.partialKey)
			}
			continue
		}
		s.created++
		if s.created%10 == 0 {
			s.logger.Info("progress", "created", s.created, "of", len(fixtures))
		}
	}

	s.logger.Info("seed complete",
		"created", s.created, "skipped", s.skipped, "failed", s.failed)
	if len(s.partial) > 0 {
		// A re-run skips these and looks clean, so say so explicitly.
		s.logger.Error("issues exist with INCOMPLETE history and will be skipped on a re-run; "+
			"delete them in Jira, then re-run to rebuild them",
			"keys", strings.Join(s.partial, ", "))
	}
	if s.failed > 0 {
		return fmt.Errorf("%d issue(s) failed to seed; issues that were never created are "+
			"retried on a re-run, but any listed above as incomplete must be deleted first",
			s.failed)
	}
	return nil
}

// seedIssue creates one issue and replays its history onto it, in order.
func (s *seeder) seedIssue(ctx context.Context, f issueFixture) error {
	s.partialKey = ""
	key, err := s.client.CreateIssue(ctx, jira.IssueSpec{
		ProjectKey:  f.Project,
		Summary:     f.Summary,
		Description: f.Description,
		IssueType:   f.Type,
		Priority:    f.Priority,
		Labels:      ownerLabels(f),
		DueDate:     f.DueDate,
	})
	if err != nil {
		return err
	}
	// The issue exists now; later failures leave it partial.
	s.partialKey = key

	// Comments first, so they read as the reason the dates moved.
	for _, comment := range f.Comments {
		// One API account posts everything, so the author is named in the body.
		body := fmt.Sprintf("%s: %s", comment.Author, comment.Body)
		if err := s.client.AddComment(ctx, key, body); err != nil {
			return fmt.Errorf("comment on %s: %w", key, err)
		}
	}

	// One PUT per change so each lands as a changelog row.
	for _, due := range f.DueChanges {
		if err := s.client.SetDueDate(ctx, key, due); err != nil {
			return fmt.Errorf("due date change on %s: %w", key, err)
		}
	}

	for _, status := range f.Transitions {
		if err := s.client.TransitionToStatus(ctx, key, status); err != nil {
			return fmt.Errorf("transition %s to %q: %w", key, status, err)
		}
	}

	s.existing[f.Summary] = key
	s.partialKey = ""
	s.logger.Debug("issue seeded",
		"key", key, "comments", len(f.Comments),
		"due_changes", len(f.DueChanges), "transitions", len(f.Transitions))
	return nil
}

// ownerLabels adds the owner as a label, since the free site has one real user
// and `assignee` can't carry it.
func ownerLabels(f issueFixture) []string {
	labels := make([]string, 0, len(f.Labels)+1)
	labels = append(labels, f.Labels...)
	if f.Owner != "" {
		labels = append(labels, "owner-"+f.Owner)
	}
	return labels
}

// reportPlan prints what a real run would do, without writing anything.
func reportPlan(logger *slog.Logger, projects []project, fixtures []issueFixture) {
	perProject := make(map[string]int, len(projects))
	perProjectCalls := make(map[string]int, len(projects))
	total := 0
	for _, f := range fixtures {
		perProject[f.Project]++
		perProjectCalls[f.Project] += f.mutations()
		total += f.mutations()
	}

	fmt.Println("PLAN ONLY — no requests will be sent to Jira. Re-run with --confirm to apply.")
	fmt.Println()
	fmt.Println("Projects to create if absent:")
	for _, p := range projects {
		fmt.Printf("  %-8s %s\n", p.Key, p.Name)
	}
	fmt.Println()
	fmt.Println("Issues to seed:")
	for _, p := range projects {
		fmt.Printf("  %-8s %3d issues, ~%d API calls\n",
			p.Key, perProject[p.Key], perProjectCalls[p.Key])
	}
	fmt.Println()
	fmt.Printf("Total: %d issues, ~%d API calls (plus %d project lookups and %d existence searches).\n",
		len(fixtures), total, len(projects), len(projects))
	fmt.Printf("At the client's %s minimum spacing that is roughly %s of wall clock.\n",
		jira.DefaultMinInterval, (time.Duration(total) * jira.DefaultMinInterval).Round(time.Second))
	fmt.Println()
	fmt.Println("A real run skips any issue whose exact summary already exists, so re-running is safe.")
	fmt.Println("To apply:  make seed        (which passes --confirm)")

	fmt.Println()
	fmt.Println("Sample of the history that will be replayed:")
	shown := 0
	for _, f := range fixtures {
		if len(f.Comments) == 0 && len(f.DueChanges) == 0 {
			continue
		}
		fmt.Printf("  [%s] %s\n", f.Project, f.Summary)
		fmt.Printf("      create due=%s, then %d comment(s), %d due-date change(s) %v, %d transition(s) %v\n",
			orNone(f.DueDate), len(f.Comments), len(f.DueChanges), f.DueChanges,
			len(f.Transitions), f.Transitions)
		shown++
		if shown == 5 {
			break
		}
	}
	logger.Info("plan complete; nothing was written", "issues", len(fixtures), "api_calls", total)
}

func filterProjects(projects []project, key string) []project {
	var out []project
	for _, p := range projects {
		if p.Key == key {
			out = append(out, p)
		}
	}
	return out
}

func filterIssues(fixtures []issueFixture, key string) []issueFixture {
	var out []issueFixture
	for _, f := range fixtures {
		if f.Project == key {
			out = append(out, f)
		}
	}
	return out
}
