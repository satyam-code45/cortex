package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/api"
	"cortex/internal/connections"
)

// PUT /api/connections/{source}/writes grants write access per source. Enabling is
// refused in demo mode or when the credential cannot write; disabling is unconditional.

// recordingReadiness is a stub WriteReadiness that records calls and returns a scripted error.
type recordingReadiness struct {
	mu      sync.Mutex
	err     error
	sources []string
}

func (r *recordingReadiness) check(_ context.Context, _ uuid.UUID, source string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources = append(r.sources, source)
	return r.err
}

func (r *recordingReadiness) asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sources...)
}

// newWritesRouter wires the stub readiness check; nil means writes cannot be enabled.
func newWritesRouter(t *testing.T, pool *pgxpool.Pool, readiness *recordingReadiness, demoSources ...string) http.Handler {
	t.Helper()
	deps := api.Deps{
		DB:          pool,
		Enqueuer:    &stubEnqueuer{},
		Model:       testModel,
		Logger:      discardLogger(),
		Keys:        newTestKeysService(t, pool),
		Connections: newConnectionsService(t, pool, demoSources...),
	}
	if readiness != nil {
		deps.WriteReadiness = readiness.check
	}
	return api.NewRouter(withTestAuth(deps))
}

// giveJiraConnection stores a Jira connection for the bearer user directly.
func giveJiraConnection(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	userID := insertActionUser(t, pool, devUserEmail)
	svc := newConnectionsService(t, pool)
	err := svc.Save(context.Background(), userID, connections.SourceJira,
		connections.JiraCredentials{
			BaseURL:  "https://example.atlassian.net",
			Email:    "satyam@example.com",
			APIToken: "their-jira-token-0042",
		},
		map[string]string{"site_url": "https://example.atlassian.net"})
	if err != nil {
		t.Fatalf("save jira connection: %v", err)
	}
	return userID
}

// writesEnabledInDB reads the flag straight from the table.
func writesEnabledInDB(t *testing.T, pool *pgxpool.Pool, source string) bool {
	t.Helper()
	var enabled bool
	if err := pool.QueryRow(context.Background(),
		`SELECT writes_enabled FROM user_connections WHERE source = $1`, source).Scan(&enabled); err != nil {
		t.Fatalf("read writes_enabled for %s: %v", source, err)
	}
	return enabled
}

// Enabling writes goes through the readiness check and shows in the overview.
func TestEnablingWritesChecksReadinessAndRecordsTheFlag(t *testing.T) {
	pool := testPool(t)
	readiness := &recordingReadiness{}
	h := newWritesRouter(t, pool, readiness)
	giveJiraConnection(t, pool)

	if writesEnabledInDB(t, pool, "jira") {
		t.Fatal("a fresh connection has writes enabled; reading must never imply writing")
	}

	rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := readiness.asked(); len(got) != 1 || got[0] != "jira" {
		t.Errorf("readiness asked about %v, want exactly [jira]", got)
	}
	if !writesEnabledInDB(t, pool, "jira") {
		t.Error("writes_enabled is still false after a successful enable")
	}

	// The response is the connections overview.
	var overview struct {
		Sources map[string]struct {
			WritesEnabled bool `json:"writes_enabled"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatalf("decode overview %q: %v", rec.Body.String(), err)
	}
	if !overview.Sources["jira"].WritesEnabled {
		t.Errorf("overview reports jira writes_enabled=false after enabling (body %q)", rec.Body.String())
	}
}

// A credential that cannot write is refused with a readable reason.
func TestEnablingWritesIsRefusedWhenTheCredentialCannot(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantPart string
	}{
		{
			name: "missing jira permissions",
			err: fmt.Errorf("%w: this Jira account is missing the permissions Crossread would need "+
				"(EDIT_ISSUES). Ask a site admin to grant them, then try again",
				connections.ErrWritesUnavailable),
			wantCode: http.StatusConflict,
			wantPart: "EDIT_ISSUES",
		},
		{
			name:     "no connection",
			err:      connections.ErrNoConnection,
			wantCode: http.StatusNotFound,
			wantPart: "no connection",
		},
		{
			name:     "upstream unreachable",
			err:      errors.New("check jira write permissions: dial tcp: connection refused"),
			wantCode: http.StatusBadGateway,
			wantPart: "try again",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testPool(t)
			readiness := &recordingReadiness{err: tt.err}
			h := newWritesRouter(t, pool, readiness)
			giveJiraConnection(t, pool)

			rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.wantCode, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.wantPart) {
				t.Errorf("body %q does not mention %q", rec.Body.String(), tt.wantPart)
			}
			if writesEnabledInDB(t, pool, "jira") {
				t.Error("writes were enabled despite the readiness check refusing")
			}
			// The refusal must not leak the credential.
			if strings.Contains(rec.Body.String(), "their-jira-token-0042") {
				t.Error("the refusal echoes the API token")
			}
		})
	}
}

// Writes are never available in demo mode, and readiness is never consulted.
func TestWritesCannotBeEnabledInDemoMode(t *testing.T) {
	// Nothing connected is not demo mode, so the refusal is "no jira connection".
	// Readiness is still never consulted.
	t.Run("nothing connected", func(t *testing.T) {
		pool := testPool(t)
		readiness := &recordingReadiness{}
		h := newWritesRouter(t, pool, readiness)
		insertActionUser(t, pool, devUserEmail)

		rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "no connection") {
			t.Errorf("body %q does not say there is no connection to enable writes on",
				rec.Body.String())
		}
		if got := readiness.asked(); len(got) != 0 {
			t.Errorf("readiness was consulted %v with nothing connected", got)
		}
	})

	t.Run("demo toggle on with a connection of their own", func(t *testing.T) {
		pool := testPool(t)
		readiness := &recordingReadiness{}
		// The demo workspace has to exist for a user to be in demo mode.
		h := newWritesRouter(t, pool, readiness, "jira", "notion")
		giveJiraConnection(t, pool)

		if rec := putJSONAsHuman(t, pool, h, "/api/connections/mode", `{"use_demo_workspace":true}`); rec.Code != http.StatusOK {
			t.Fatalf("switch to the demo workspace = %d (body %q)", rec.Code, rec.Body.String())
		}

		rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (body %q)", rec.Code, rec.Body.String())
		}
		if writesEnabledInDB(t, pool, "jira") {
			t.Error("writes were enabled while the run would target the demo workspace")
		}
		if got := readiness.asked(); len(got) != 0 {
			t.Errorf("readiness was consulted %v in demo mode", got)
		}
	})
}

// Without a readiness check, enabling writes is refused.
func TestWritesCannotBeEnabledWithoutAReadinessCheck(t *testing.T) {
	pool := testPool(t)
	h := newWritesRouter(t, pool, nil)
	giveJiraConnection(t, pool)

	rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %q)", rec.Code, rec.Body.String())
	}
	if writesEnabledInDB(t, pool, "jira") {
		t.Error("writes were enabled on a deployment that cannot check them")
	}
}

// Disabling never depends on upstream, the demo toggle, or a failing readiness check.
func TestDisablingWritesNeverConsultsAnything(t *testing.T) {
	pool := testPool(t)
	readiness := &recordingReadiness{}
	h := newWritesRouter(t, pool, readiness)
	giveJiraConnection(t, pool)

	if rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("enable = %d (body %q)", rec.Code, rec.Body.String())
	}
	// The site has since gone down, and the account lost its permissions.
	readiness.mu.Lock()
	readiness.err = errors.New("check jira write permissions: dial tcp: connection refused")
	readiness.sources = nil
	readiness.mu.Unlock()

	rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if writesEnabledInDB(t, pool, "jira") {
		t.Error("writes are still enabled after being switched off")
	}
	if got := readiness.asked(); len(got) != 0 {
		t.Errorf("readiness was consulted %v while switching writes OFF", got)
	}
}

// Unknown source, missing content type or malformed body is refused before anything else.
func TestWritesToggleRejectsMalformedRequests(t *testing.T) {
	pool := testPool(t)
	readiness := &recordingReadiness{}
	h := newWritesRouter(t, pool, readiness)
	giveJiraConnection(t, pool)

	t.Run("unknown source", func(t *testing.T) {
		rec := putJSONAsHuman(t, pool, h, "/api/connections/slack/writes", `{"enabled":true}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 (body %q)", rec.Code, rec.Body.String())
		}
	})
	t.Run("no content type", func(t *testing.T) {
		req := humanRequest(t, pool, http.MethodPut, "/api/connections/jira/writes", strings.NewReader(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("status = %d, want 415 (body %q)", rec.Code, rec.Body.String())
		}
	})
	t.Run("malformed body", func(t *testing.T) {
		rec := putJSONAsHuman(t, pool, h, "/api/connections/jira/writes", `{"enabled":`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 (body %q)", rec.Code, rec.Body.String())
		}
	})
	t.Run("anonymous", func(t *testing.T) {
		req := anonymousRequest(http.MethodPut, "/api/connections/jira/writes",
			strings.NewReader(`{"enabled":true}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401 (body %q)", rec.Code, rec.Body.String())
		}
	})

	if writesEnabledInDB(t, pool, "jira") {
		t.Error("a malformed request enabled writes")
	}
}

// Enabling writes on an unconnected source is 404.
func TestEnablingWritesOnAnUnconnectedSource(t *testing.T) {
	pool := testPool(t)
	readiness := &recordingReadiness{}
	h := newWritesRouter(t, pool, readiness)
	// Jira is connected (so the user is not in demo mode); Notion is not.
	giveJiraConnection(t, pool)

	rec := putJSONAsHuman(t, pool, h, "/api/connections/notion/writes", `{"enabled":true}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}
}

// The operator token cannot enable writes; only a person can.
func TestTheOperatorTokenCannotEnableWrites(t *testing.T) {
	pool := testPool(t)
	readiness := &recordingReadiness{}
	h := newWritesRouter(t, pool, readiness)
	giveJiraConnection(t, pool)

	// localRequest carries the bearer token, which is the point here.
	req := localRequest(http.MethodPut, "/api/connections/jira/writes",
		strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %q)", rec.Code, rec.Body.String())
	}
	if writesEnabledInDB(t, pool, "jira") {
		t.Error("writes_enabled is true after a refused request")
	}
	if got := readiness.asked(); len(got) != 0 {
		t.Errorf("readiness asked about %v, want nothing — the refusal comes first", got)
	}
}
