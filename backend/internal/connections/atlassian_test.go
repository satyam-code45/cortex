package connections_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/agent"
	"cortex/internal/connections"
)

// A "Connect Jira" (OAuth) connection in a run: requests go through
// Atlassian's gateway with a bearer token, the rotated refresh token is saved,
// browse links still point at the user's site, and a revoked grant marks the
// connection instead of failing every run.

const (
	testCloudID  = "cloud-0001"
	testJiraSite = "https://acme.atlassian.net"
)

type fakeAtlassian struct {
	server *httptest.Server

	mu sync.Mutex
	// rotations maps a valid refresh token to the pair a refresh hands out.
	rotations map[string][2]string
	revoked   bool
	bearers   []string
}

func newFakeAtlassian(t *testing.T) *fakeAtlassian {
	t.Helper()
	f := &fakeAtlassian{rotations: map[string][2]string{
		"r0": {"a1", "r1"},
		"r1": {"a2", "r2"},
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		next, ok := f.rotations[body["refresh_token"]]
		revoked := f.revoked
		f.mu.Unlock()
		if revoked || !ok || body["grant_type"] != "refresh_token" || body["client_secret"] != "atl-secret" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Unknown or invalid refresh token."}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": next[0], "refresh_token": next[1], "expires_in": 3600})
	})
	mux.HandleFunc("GET /ex/jira/"+testCloudID+"/rest/api/3/project/search", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.bearers = append(f.bearers, r.Header.Get("Authorization"))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[{"id":"10001","key":"SATY","name":"Satyam Project"}],"isLast":true}`))
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func newOAuthBuilder(t *testing.T, pool *pgxpool.Pool, f *fakeAtlassian) (*connections.RegistryBuilder, *connections.Service) {
	t.Helper()
	svc := newTestService(t, pool)
	builder, err := connections.NewRegistryBuilder(connections.RegistryBuilderConfig{
		Service: svc,
		Demo:    newDemoRegistry(t),
		Atlassian: &connections.AtlassianOAuth{
			ClientID: "atl-id", ClientSecret: "atl-secret",
			TokenURL: f.server.URL + "/oauth/token", APIURL: f.server.URL,
		},
		Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("build registry builder: %v", err)
	}
	return builder, svc
}

func saveJiraOAuth(t *testing.T, svc *connections.Service, userID uuid.UUID, refresh string) {
	t.Helper()
	err := svc.Save(context.Background(), userID, connections.SourceJira,
		connections.JiraCredentials{BaseURL: testJiraSite, CloudID: testCloudID, RefreshToken: refresh},
		map[string]string{"site_url": testJiraSite})
	if err != nil {
		t.Fatalf("save jira oauth connection: %v", err)
	}
}

func storedJiraRefresh(t *testing.T, svc *connections.Service, userID uuid.UUID) string {
	t.Helper()
	var creds connections.JiraCredentials
	if err := svc.Load(context.Background(), userID, connections.SourceJira, &creds); err != nil {
		t.Fatalf("load jira credentials: %v", err)
	}
	return creds.RefreshToken
}

func TestJiraOAuthRunUsesTheGatewayAndSavesTheRotatedToken(t *testing.T) {
	pool := testPool(t)
	f := newFakeAtlassian(t)
	builder, svc := newOAuthBuilder(t, pool, f)
	userID := insertUser(t, pool)
	saveJiraOAuth(t, svc, userID, "r0")

	registry, sources, err := builder.ForUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}
	if !slices.Equal(sources.Connected, []string{"jira"}) {
		t.Errorf("sources.Connected = %v, want [jira]", sources.Connected)
	}
	// The eager refresh rotated r0 → r1, and r1 is what is stored now: the
	// next run must not try the token Atlassian just retired.
	if got := storedJiraRefresh(t, svc, userID); got != "r1" {
		t.Errorf("stored refresh token = %q, want the rotated r1", got)
	}

	tool, ok := registry.Get("jira_list_projects")
	if !ok {
		t.Fatal("jira_list_projects missing")
	}
	result, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(result.Content, "SATY") {
		t.Errorf("result %q lacks the user's project", result.Content)
	}
	if len(result.Evidence) == 0 || !strings.HasPrefix(result.Evidence[0].URL, testJiraSite+"/browse/") {
		t.Errorf("evidence = %+v, want browse links on the user's site, not the gateway", result.Evidence)
	}
	f.mu.Lock()
	bearers := slices.Clone(f.bearers)
	f.mu.Unlock()
	if !slices.Equal(bearers, []string{"Bearer a1"}) {
		t.Errorf("gateway saw %v, want one request with the refreshed access token", bearers)
	}
}

func TestJiraOAuthRevokedGrantMarksTheConnection(t *testing.T) {
	pool := testPool(t)
	f := newFakeAtlassian(t)
	f.revoked = true
	builder, svc := newOAuthBuilder(t, pool, f)
	userID := insertUser(t, pool)
	saveJiraOAuth(t, svc, userID, "r0")

	_, sources, err := builder.ForUser(context.Background(), userID)
	if !errors.Is(err, agent.ErrNoUsableSources) {
		t.Fatalf("ForUser err = %v, want ErrNoUsableSources (jira was the only source)", err)
	}
	if sources.Mode != agent.ModeUser {
		t.Errorf("mode = %q, want user — a revoked grant must not fall back to demo", sources.Mode)
	}
	var status, lastError string
	if err := pool.QueryRow(context.Background(),
		`SELECT status, coalesce(last_error, '') FROM user_connections WHERE user_id = $1 AND source = 'jira'`,
		userID).Scan(&status, &lastError); err != nil {
		t.Fatalf("read jira connection: %v", err)
	}
	if status != "error" || !strings.Contains(lastError, "reconnect Jira") {
		t.Errorf("status %q, last_error %q; want error with a reconnect hint", status, lastError)
	}
	if strings.Contains(lastError, "r0") {
		t.Error("last_error carries the refresh token")
	}
}

func TestRotateNeverOverwritesADifferentOrDeletedConnection(t *testing.T) {
	pool := testPool(t)
	svc := newTestService(t, pool)
	ctx := context.Background()
	userID := insertUser(t, pool)

	// Reconnected in the meantime: the stored token is no longer the one this
	// run rotated, so the run's copy must not replace it.
	saveJiraOAuth(t, svc, userID, "fresh-from-reconnect")
	stored, err := svc.RotateJiraRefreshToken(ctx, userID, "r0", "r1")
	if err != nil || stored {
		t.Errorf("rotate over a reconnected credential = %v, %v; want false, nil", stored, err)
	}
	if got := storedJiraRefresh(t, svc, userID); got != "fresh-from-reconnect" {
		t.Errorf("stored refresh token = %q, want the reconnect's", got)
	}

	// Disconnected in the meantime: nothing may bring the row back.
	if err := svc.Delete(ctx, userID, connections.SourceJira); err != nil {
		t.Fatal(err)
	}
	stored, err = svc.RotateJiraRefreshToken(ctx, userID, "fresh-from-reconnect", "r9")
	if err != nil || stored {
		t.Errorf("rotate after disconnect = %v, %v; want false, nil", stored, err)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM user_connections WHERE user_id = $1`, userID); n != 0 {
		t.Errorf("connections after disconnect + rotate = %d, want 0", n)
	}
}
