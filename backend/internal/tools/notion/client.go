// Package notion holds a thin Notion REST client and the agent tools built on
// it. Block trees are flattened to markdown at the boundary to save tokens.
package notion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cortex/internal/tools/httpx"
)

const (
	apiBaseURL = "https://api.notion.com"

	// APIVersion is the pinned Notion-Version header. Response shapes change
	// between versions (2026-03-11 renamed `archived` to `in_trash`).
	APIVersion = "2026-03-11"

	DefaultTimeout = httpx.DefaultTimeout

	// DefaultMinInterval sits just under Notion's documented 3 req/s average.
	DefaultMinInterval = 350 * time.Millisecond
)

// Config configures a Client.
type Config struct {
	// Token is the internal integration secret (NOTION_TOKEN).
	Token string

	// HTTPClient is optional; a timeout-bearing client is built when nil.
	HTTPClient *http.Client
	// BaseURL overrides the API root (tests only).
	BaseURL string
	// MaxRetries defaults to httpx.DefaultMaxRetries.
	MaxRetries int
	// MinInterval defaults to DefaultMinInterval; negative disables it.
	MinInterval time.Duration
	// MaxRetryDelay caps one backoff wait.
	MaxRetryDelay time.Duration
	// Logger receives retry and throttle diagnostics.
	Logger *slog.Logger
}

// Client talks to one Notion workspace.
type Client struct {
	http *httpx.Client
}

// NewClient validates the configuration and builds a Client.
func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("notion: Token is required")
	}

	base := cfg.BaseURL
	if base == "" {
		base = apiBaseURL
	}
	minInterval := cfg.MinInterval
	if minInterval == 0 {
		minInterval = DefaultMinInterval
	}

	token := cfg.Token
	transport, err := httpx.New(httpx.Config{
		Name:          "notion",
		BaseURL:       base,
		HTTPClient:    cfg.HTTPClient,
		MaxRetries:    cfg.MaxRetries,
		MinInterval:   minInterval,
		MaxRetryDelay: cfg.MaxRetryDelay,
		Logger:        cfg.Logger,
		Headers: map[string]string{
			"Notion-Version": APIVersion,
		},
		Authorize: func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		},
		ParseError: parseAPIError,
	})
	if err != nil {
		return nil, err
	}

	return &Client{http: transport}, nil
}

// APIError is a non-2xx response from Notion. It never includes the request
// URL, since errors are shown to the model and stored in run_events.
type APIError struct {
	StatusCode int
	// Code is Notion's error code, e.g. "object_not_found".
	Code string
	// Message is Notion's human-readable explanation.
	Message string
}

func (e *APIError) Error() string {
	switch {
	case e.Code != "" && e.Message != "":
		return fmt.Sprintf("notion: HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	case e.Message != "":
		return fmt.Sprintf("notion: HTTP %d: %s", e.StatusCode, e.Message)
	default:
		return fmt.Sprintf("notion: HTTP %d", e.StatusCode)
	}
}

// NotFound reports whether Notion could not find the object. For an
// integration token this usually means the page is not shared with it.
func (e *APIError) NotFound() bool {
	return e.StatusCode == http.StatusNotFound || e.Code == "object_not_found"
}

// Permanent reports whether retrying is pointless.
func (e *APIError) Permanent() bool { return httpx.PermanentStatus(e.StatusCode) }

func parseAPIError(status int, raw []byte) error {
	apiErr := &APIError{StatusCode: status}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return apiErr
	}
	var body struct {
		Object  string `json:"object"`
		Status  int    `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		// Not JSON, e.g. a gateway's HTML error page.
		return apiErr
	}
	apiErr.Code = body.Code
	apiErr.Message = body.Message
	return apiErr
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.http.Get(ctx, path, query, out)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	return c.http.Post(ctx, path, body, out)
}

// patch is used for block appends and property updates.
func (c *Client) patch(ctx context.Context, path string, body, out any) error {
	return c.http.Do(ctx, httpx.Request{Method: http.MethodPatch, Path: path, Body: body}, out)
}
