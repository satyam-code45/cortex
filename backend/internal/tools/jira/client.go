// Package jira holds a thin Jira Cloud REST v3 client and the agent tools built
// on it. Each tool requests only the fields it needs, since issue JSON is large
// and every byte reaching the model is paid for on each loop iteration.
package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"cortex/internal/tools"
	"cortex/internal/tools/httpx"
)

const (
	// DefaultTimeout bounds a single HTTP round trip; a backstop for callers
	// without their own deadline, such as the seeder.
	DefaultTimeout = httpx.DefaultTimeout

	// DefaultMaxRetries is how many times a throttled or 5xx request is retried.
	DefaultMaxRetries = httpx.DefaultMaxRetries

	// DefaultMinInterval is the minimum gap between requests from one client,
	// keeping bulk writes under Jira's rate budget.
	DefaultMinInterval = httpx.DefaultMinInterval

	// DefaultMaxRetryDelay caps a single backoff wait. Short for the agent's 15s
	// per-tool budget; the seeder raises it to honour Jira's 30-60s Retry-After.
	DefaultMaxRetryDelay = httpx.DefaultMaxRetryDelay

	// maxResponseBytes caps a successful body; one issue with 50 maximal
	// comments can otherwise reach ~1.6MB.
	maxResponseBytes = httpx.DefaultMaxResponseBytes

	// maxErrorBodyBytes caps error reads; Jira may return a full HTML page.
	maxErrorBodyBytes = httpx.DefaultMaxErrorBodyBytes
)

// Config configures a Client.
type Config struct {
	// BaseURL is the API root requests go to: the site root, e.g.
	// https://your-site.atlassian.net, for an API token, or
	// https://api.atlassian.com/ex/jira/{cloudid} for an OAuth connection.
	BaseURL string
	// SiteURL is the human-facing site that browse links point at. Empty means
	// BaseURL, which is the site itself whenever an API token is in use.
	SiteURL string
	// Email is the Atlassian account email used for basic auth.
	Email string
	// APIToken is the account's API token.
	APIToken string
	// AccessToken, when set, replaces Email and APIToken: each request carries
	// the bearer token it returns. An OAuth connection sets it, so a token that
	// expires mid-run is refreshed rather than failing the next call.
	AccessToken func(ctx context.Context) (string, error)

	// Projects confines this client to a set of project keys: JQL is ANDed with
	// `project IN (...)` and direct reads outside the set are refused. Enforced
	// here, not via the model's JQL, because the demo token can see the whole site.
	Projects []string
	// AllowUnscoped permits an empty Projects, so a forgotten pin is an error
	// rather than a site-wide client. Set for a user's own connected Jira.
	AllowUnscoped bool

	// HTTPClient is optional; a timeout-bearing client is built when nil.
	HTTPClient *http.Client
	// MaxRetries defaults to DefaultMaxRetries.
	MaxRetries int
	// MinInterval defaults to DefaultMinInterval. Zero disables throttling only
	// if explicitly set negative.
	MinInterval time.Duration
	// MaxRetryDelay defaults to DefaultMaxRetryDelay; raise it for bulk work.
	MaxRetryDelay time.Duration
	// Logger receives retry and throttle diagnostics.
	Logger *slog.Logger
}

// Client talks to one Jira Cloud site. It is safe for concurrent use and
// throttles its own requests, since Jira budgets per account.
type Client struct {
	http *httpx.Client
	// siteURL is where browse links point; see Config.SiteURL.
	siteURL string
	logger  *slog.Logger
	// projects is the normalized, validated pin; empty means unscoped.
	projects []string
}

// NewClient validates the configuration and builds a Client.
func NewClient(cfg Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("jira: BaseURL is required")
	}
	if cfg.AccessToken == nil {
		if cfg.Email == "" {
			return nil, errors.New("jira: Email is required")
		}
		if cfg.APIToken == "" {
			return nil, errors.New("jira: APIToken is required")
		}
	}
	site := strings.TrimRight(strings.TrimSpace(cfg.SiteURL), "/")
	if site == "" {
		site = base
	}

	// Validated here because the keys are interpolated into JQL, which has no
	// bound parameters.
	projects := make([]string, 0, len(cfg.Projects))
	for _, key := range cfg.Projects {
		normalized := strings.ToUpper(strings.TrimSpace(key))
		if normalized == "" {
			continue
		}
		if !projectKeyPattern.MatchString(normalized) {
			return nil, fmt.Errorf("jira: %q is not a valid project key", key)
		}
		if !slices.Contains(projects, normalized) {
			projects = append(projects, normalized)
		}
	}
	if len(projects) == 0 && !cfg.AllowUnscoped {
		return nil, errors.New("jira: Projects is required — an unscoped client could read every project on the site")
	}
	if len(projects) > 0 && cfg.AllowUnscoped {
		return nil, errors.New("jira: AllowUnscoped contradicts a non-empty Projects — pick one")
	}

	email, apiToken, accessToken := cfg.Email, cfg.APIToken, cfg.AccessToken
	transport, err := httpx.New(httpx.Config{
		Name:              "jira",
		BaseURL:           base,
		HTTPClient:        cfg.HTTPClient,
		MaxRetries:        cfg.MaxRetries,
		MinInterval:       cfg.MinInterval,
		MaxRetryDelay:     cfg.MaxRetryDelay,
		MaxResponseBytes:  maxResponseBytes,
		MaxErrorBodyBytes: maxErrorBodyBytes,
		Logger:            cfg.Logger,
		Authorize: func(ctx context.Context, req *http.Request) error {
			if accessToken == nil {
				req.SetBasicAuth(email, apiToken)
				return nil
			}
			token, err := accessToken(ctx)
			if err != nil {
				return err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		},
		ParseError: parseAPIError,
	})
	if err != nil {
		return nil, err
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Client{http: transport, siteURL: site, logger: logger, projects: projects}, nil
}

// Projects reports the project keys this client is confined to, empty for an
// unscoped client.
func (c *Client) Projects() []string {
	return slices.Clone(c.projects)
}

// orderByAt reports whether a case-insensitive ORDER BY keyword begins at jql[i].
// Hand-rolled because a regexp at every byte is quadratic on unbounded,
// model-written input.
func orderByAt(jql string, i int) bool {
	if i > 0 && isJQLWord(jql[i-1]) {
		return false // mid-word, e.g. the tail of "REORDER"
	}
	j := skipFolded(jql, i, "ORDER")
	if j < 0 {
		return false
	}
	spaced := j
	for spaced < len(jql) && isJQLSpace(jql[spaced]) {
		spaced++
	}
	if spaced == j {
		return false // ORDER must be followed by whitespace
	}
	k := skipFolded(jql, spaced, "BY")
	if k < 0 {
		return false
	}
	return k == len(jql) || !isJQLWord(jql[k])
}

// skipFolded returns the index just past word if it appears at jql[i],
// compared case-insensitively, or -1.
func skipFolded(jql string, i int, word string) int {
	if i+len(word) > len(jql) {
		return -1
	}
	for n := range len(word) {
		c := jql[i+n]
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != word[n] {
			return -1
		}
	}
	return i + len(word)
}

func isJQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isJQLWord reports whether c can appear inside a JQL bareword, which is what
// makes ORDER a keyword here and part of an identifier there.
func isJQLWord(c byte) bool {
	return c == '_' || ('0' <= c && c <= '9') ||
		('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z')
}

// splitOrderBy separates a JQL query's condition from its trailing ORDER BY,
// since JQL requires the ordering after the scope wrapper. Only an ORDER BY
// outside string literals and at paren depth zero counts; cutting anywhere else
// would let the wrapper close early and leak out of the scope.
func splitOrderBy(jql string) (condition, order string) {
	var lex jqlLexer
	depth := 0
	for i := range len(jql) {
		if !lex.step(jql[i]) {
			continue
		}
		switch jql[i] {
		case '(':
			depth++
			continue
		case ')':
			depth--
			continue
		}
		if depth != 0 {
			continue
		}
		// Anchored on the keyword so a query that is only ORDER BY is found too.
		if orderByAt(jql, i) {
			return strings.TrimSpace(jql[:i]), strings.TrimSpace(jql[i:])
		}
	}
	return strings.TrimSpace(jql), ""
}

// scopedJQL confines a model-supplied (so attacker-influenced) JQL query to the
// pinned projects. The condition is parenthesized so a top-level OR cannot
// escape the AND.
func (c *Client) scopedJQL(jql string) (string, error) {
	trimmed := strings.TrimSpace(jql)
	if len(c.projects) == 0 {
		return trimmed, nil
	}

	scope := "project IN (" + strings.Join(c.projects, ", ") + ")"
	if trimmed == "" {
		return scope, nil
	}

	// Unbalanced input could move where the wrapped condition ends and break
	// out of the scope. Rejected, not repaired, before the split.
	if !parensBalanced(trimmed) {
		return "", fmt.Errorf("the JQL has unbalanced parentheses or quotes, which is not allowed "+
			"while this Jira is scoped to %s; rewrite it with matched pairs: %w",
			strings.Join(c.projects, ", "), tools.ErrInvalidArgument)
	}

	condition, order := splitOrderBy(trimmed)
	switch {
	case condition == "" && order == "":
		return scope, nil
	case condition == "":
		return scope + " " + order, nil
	case order == "":
		return scope + " AND (" + condition + ")", nil
	default:
		return scope + " AND (" + condition + ") " + order, nil
	}
}

// jqlLexer tracks whether the byte being read sits inside a string literal.
// It must match Jira exactly (both ' and " delimit, backslash escapes), or a
// `)` Jira sees could be skipped and close the scope wrapper early. Shared by
// both scanners so they cannot drift apart.
type jqlLexer struct {
	// quote is the delimiter of the open literal, 0 when outside one.
	quote byte
	// escaped means the previous byte was a backslash inside a literal.
	escaped bool
}

// step consumes one byte and reports whether it lies outside a string literal.
func (l *jqlLexer) step(c byte) bool {
	switch {
	case l.escaped:
		l.escaped = false
	case l.quote != 0:
		switch c {
		case '\\':
			l.escaped = true
		case l.quote:
			l.quote = 0
		}
	case c == '\'' || c == '"':
		l.quote = c
	default:
		return true
	}
	return false
}

// unterminated reports whether the input ended inside a string literal.
func (l *jqlLexer) unterminated() bool { return l.quote != 0 }

// parensBalanced reports whether parentheses outside string literals are
// balanced and every literal is closed; an open literal would swallow the
// wrapper scopedJQL appends.
func parensBalanced(jql string) bool {
	var lex jqlLexer
	depth := 0
	for i := range len(jql) {
		if !lex.step(jql[i]) {
			continue
		}
		switch jql[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0 && !lex.unterminated()
}

// requireAllowedIssue refuses an issue key outside the pinned projects. Keys are
// guessable, so direct reads need the same confinement as search.
func (c *Client) requireAllowedIssue(key string) error {
	if len(c.projects) == 0 {
		return nil
	}
	project, _, found := strings.Cut(strings.ToUpper(strings.TrimSpace(key)), "-")
	if found && slices.Contains(c.projects, project) {
		return nil
	}
	return fmt.Errorf("issue %s is outside the projects this Crossread deployment can read (%s): %w",
		key, strings.Join(c.projects, ", "), tools.ErrInvalidArgument)
}

// BrowseURL returns the human-facing URL for an issue key, used by citations.
func (c *Client) BrowseURL(key string) string {
	return c.siteURL + "/browse/" + url.PathEscape(key)
}

// APIError is a non-2xx response from Jira. Messages are Jira's own strings,
// fed back to the model so it can fix bad JQL. The URL is omitted so an error
// can never carry credentials into run_events.
type APIError struct {
	StatusCode int
	Messages   []string
}

func (e *APIError) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("jira: HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("jira: HTTP %d: %s", e.StatusCode, strings.Join(e.Messages, "; "))
}

// NotFound reports whether the error is a 404.
func (e *APIError) NotFound() bool { return e.StatusCode == http.StatusNotFound }

// Permanent reports whether retrying is pointless. 429s and 5xx were already
// retried by the transport.
func (e *APIError) Permanent() bool { return httpx.PermanentStatus(e.StatusCode) }

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.http.Get(ctx, path, query, out)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	return c.http.Post(ctx, path, body, out)
}

func (c *Client) put(ctx context.Context, path string, body, out any) error {
	return c.http.Put(ctx, path, body, out)
}

// parseAPIError extracts Jira's error strings from a failure response.
func parseAPIError(status int, raw []byte) error {
	apiErr := &APIError{StatusCode: status}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return apiErr
	}

	// Jira reports failures in three shapes depending on the endpoint.
	var body struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
		ErrorMessage  string            `json:"errorMessage"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		// Not JSON (an HTML error page, say): the status is all we trust.
		return apiErr
	}

	apiErr.Messages = append(apiErr.Messages, body.ErrorMessages...)
	if body.ErrorMessage != "" {
		apiErr.Messages = append(apiErr.Messages, body.ErrorMessage)
	}
	// Sorted so identical runs persist identical run_events.
	for _, field := range slices.Sorted(maps.Keys(body.Errors)) {
		apiErr.Messages = append(apiErr.Messages, fmt.Sprintf("%s: %s", field, body.Errors[field]))
	}
	return apiErr
}
