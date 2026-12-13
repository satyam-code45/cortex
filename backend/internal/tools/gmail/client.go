// Package gmail holds a thin Gmail REST client and the agent tools built on it.
// It returns only what the model needs, since every byte is paid for on each
// later loop iteration.
package gmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"cortex/internal/tools"
	"net/url"
	"strings"
	"time"

	"cortex/internal/tools/httpx"
)

const (
	// apiBaseURL is the Gmail REST root.
	apiBaseURL = "https://gmail.googleapis.com"

	// DefaultMinInterval is the gap between requests; search fan-out bursts
	// otherwise trip Gmail's per-user quota.
	DefaultMinInterval = 100 * time.Millisecond
)

// Config configures a Client.
type Config struct {
	// TokenSource supplies access tokens.
	TokenSource *TokenSource

	// QueryScope (e.g. `label:vantage-labs`) is ANDed into every search.
	// Required unless AllowUnscoped: any Google account can drive the agent.
	QueryScope string

	// AllowUnscoped permits an empty QueryScope: for a user's own connected
	// mailbox and the fixture seeder. The shared demo mailbox client must
	// never set it.
	AllowUnscoped bool

	// HTTPClient is optional; a timeout-bearing client is built when nil.
	HTTPClient *http.Client
	// BaseURL overrides the Gmail API root, for tests.
	BaseURL string
	// MaxRetries defaults to httpx.DefaultMaxRetries.
	MaxRetries int
	// MinInterval defaults to DefaultMinInterval; negative disables the throttle.
	MinInterval time.Duration
	// MaxRetryDelay caps one backoff wait.
	MaxRetryDelay time.Duration
	// Logger receives retry and throttle diagnostics.
	Logger *slog.Logger
}

// Client talks to one Gmail mailbox.
type Client struct {
	http       *httpx.Client
	queryScope string
}

// NewClient validates the configuration and builds a Client.
func NewClient(cfg Config) (*Client, error) {
	if cfg.TokenSource == nil {
		return nil, errors.New("gmail: TokenSource is required")
	}
	scoped := strings.TrimSpace(cfg.QueryScope) != ""
	if !scoped && !cfg.AllowUnscoped {
		return nil, errors.New("gmail: QueryScope is required — an unscoped client could search the whole mailbox")
	}
	if scoped && cfg.AllowUnscoped {
		return nil, errors.New("gmail: AllowUnscoped contradicts a non-empty QueryScope — pick one")
	}

	base := cfg.BaseURL
	if base == "" {
		base = apiBaseURL
	}
	minInterval := cfg.MinInterval
	if minInterval == 0 {
		minInterval = DefaultMinInterval
	}

	source := cfg.TokenSource
	transport, err := httpx.New(httpx.Config{
		Name:          "gmail",
		BaseURL:       base,
		HTTPClient:    cfg.HTTPClient,
		MaxRetries:    cfg.MaxRetries,
		MinInterval:   minInterval,
		MaxRetryDelay: cfg.MaxRetryDelay,
		Logger:        cfg.Logger,
		Authorize: func(ctx context.Context, req *http.Request) error {
			token, err := source.AccessToken(ctx)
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

	return &Client{
		http:       transport,
		queryScope: strings.TrimSpace(cfg.QueryScope),
	}, nil
}

// QueryScope reports the scope ANDed into every search, empty if unscoped.
func (c *Client) QueryScope() string {
	return c.queryScope
}

// APIError is a non-2xx response from Gmail. Google's message is kept so the
// model can fix a bad query; the request URL is never included.
type APIError struct {
	StatusCode int
	// Status is Google's symbolic status, e.g. "PERMISSION_DENIED".
	Status string
	// Message is Google's human-readable explanation.
	Message string
}

func (e *APIError) Error() string {
	switch {
	case e.Status != "" && e.Message != "":
		return fmt.Sprintf("gmail: HTTP %d (%s): %s", e.StatusCode, e.Status, e.Message)
	case e.Message != "":
		return fmt.Sprintf("gmail: HTTP %d: %s", e.StatusCode, e.Message)
	default:
		return fmt.Sprintf("gmail: HTTP %d", e.StatusCode)
	}
}

// NotFound reports whether the message does not exist.
func (e *APIError) NotFound() bool { return e.StatusCode == http.StatusNotFound }

// Permanent reports whether retrying is pointless.
func (e *APIError) Permanent() bool { return httpx.PermanentStatus(e.StatusCode) }

// parseAPIError extracts Google's error envelope from a failure response.
func parseAPIError(status int, raw []byte) error {
	apiErr := &APIError{StatusCode: status}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return apiErr
	}
	var body struct {
		Error struct {
			Code    int    `json:"code"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return apiErr
	}
	apiErr.Status = body.Error.Status
	apiErr.Message = body.Error.Message
	return apiErr
}

// scopedQuery ANDs the configured scope into a user query. The query is
// parenthesized so a top-level OR cannot escape the scope, and unbalanced
// parens are rejected since `) OR from:x (` would break out anyway.
func (c *Client) scopedQuery(query string) (string, error) {
	trimmed := strings.TrimSpace(query)
	if c.queryScope == "" {
		return trimmed, nil
	}
	if trimmed == "" {
		return c.queryScope, nil
	}
	if !parensBalanced(trimmed) {
		// ErrInvalidArgument stops the loop retrying.
		return "", fmt.Errorf("the search query has unbalanced parentheses, which is not allowed "+
			"while the mailbox is scoped to %q; rewrite it with matched parentheses: %w",
			c.queryScope, tools.ErrInvalidArgument)
	}
	return c.queryScope + " (" + trimmed + ")", nil
}

// parensBalanced reports whether parentheses outside quoted strings are matched.
func parensBalanced(query string) bool {
	depth := 0
	inQuote := false
	for i := range len(query) {
		switch query[i] {
		case '"':
			inQuote = !inQuote
		case '(':
			if !inQuote {
				depth++
			}
		case ')':
			if !inQuote {
				depth--
				if depth < 0 {
					return false
				}
			}
		}
	}
	return depth == 0 && !inQuote
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.http.Get(ctx, path, query, out)
}

func (c *Client) postRaw(ctx context.Context, path string, query url.Values, body, out any) error {
	return c.http.Do(ctx, httpx.Request{
		Method: http.MethodPost,
		Path:   path,
		Query:  query,
		Body:   body,
	}, out)
}
