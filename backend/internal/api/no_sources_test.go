package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/api"
	"cortex/internal/connections"
	"cortex/internal/keys"
)

// An account with nothing connected: POST /api/chat is 409 no_sources_connected and
// creates nothing, and GET /api/connections reports demo_available truthfully.

// newSourcesRouter wires a router offering exactly demoSources (none means no demo workspace).
func newSourcesRouter(t *testing.T, db api.DB, enqueuer api.Enqueuer, demoSources ...string) http.Handler {
	t.Helper()
	cipher, err := keys.NewCipher(testKeyEncryptionSecret)
	if err != nil {
		t.Fatalf("build cipher: %v", err)
	}
	return api.NewRouter(withTestAuth(api.Deps{
		DB:          db,
		Enqueuer:    enqueuer,
		Model:       testModel,
		Logger:      discardLogger(),
		Keys:        newTestKeysService(t, db),
		Connections: connections.NewService(db, cipher, demoSources...),
	}))
}

// connectNotion stores a notion connection directly, bypassing the paste endpoint.
func connectNotion(t *testing.T, pool *pgxpool.Pool, email string) {
	t.Helper()
	cipher, err := keys.NewCipher(testKeyEncryptionSecret)
	if err != nil {
		t.Fatalf("build cipher: %v", err)
	}
	svc := connections.NewService(pool, cipher)
	var userID uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`SELECT id FROM users WHERE email = $1`, email).Scan(&userID); err != nil {
		t.Fatalf("look up %s: %v", email, err)
	}
	if err := svc.Save(context.Background(), userID, connections.SourceNotion,
		connections.NotionCredentials{Token: "ntn-users-own-token"},
		map[string]string{"bot_name": "Crossread Bot"}); err != nil {
		t.Fatalf("save notion connection: %v", err)
	}
}

// forceUseDemo sets the demo toggle on the row directly. The API refuses this when
// there is no demo, but a deployment that dropped its demo leaves stale true flags.
func forceUseDemo(t *testing.T, pool *pgxpool.Pool, email string) {
	t.Helper()
	cipher, err := keys.NewCipher(testKeyEncryptionSecret)
	if err != nil {
		t.Fatalf("build cipher: %v", err)
	}
	var userID uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`SELECT id FROM users WHERE email = $1`, email).Scan(&userID); err != nil {
		t.Fatalf("look up %s: %v", email, err)
	}
	if err := connections.NewService(pool, cipher).SetUseDemo(context.Background(), userID, true); err != nil {
		t.Fatalf("force the demo toggle on: %v", err)
	}
}

func TestChatWithNoSourcesIs409NoSourcesConnected(t *testing.T) {
	tests := []struct {
		name string
		// demoSources is what the deployment offers; empty means no demo.
		demoSources []string
		// useDemo is set through the API.
		useDemo bool
		// staleDemoToggle sets the flag directly: opted in, then the demo went away.
		staleDemoToggle bool
		// connect is whether the user has a source of their own.
		connect bool

		want409 bool
	}{
		{
			// A fresh account on a bring-your-own-sources deployment.
			name:    "fresh account on a deployment with no demo workspace",
			want409: true,
		},
		{
			// The demo exists but was never asked for.
			name:        "fresh account on a deployment that has a demo it did not ask for",
			demoSources: []string{"jira", "notion", "gmail"},
			want409:     true,
		},
		{
			// A stale toggle with nothing behind it is the fresh-account case.
			name:            "a stale demo toggle on a deployment that has none",
			staleDemoToggle: true,
			want409:         true,
		},
		{
			// A stale toggle must not lock out a user's own source; the UI hides the toggle
			// where there is no demo, so they could not clear it.
			name:            "a stale demo toggle does not strand a user who has their own source",
			staleDemoToggle: true,
			connect:         true,
		},
		{
			name:        "demo asked for where one exists",
			demoSources: []string{"jira"},
			useDemo:     true,
		},
		{
			name:    "a connected source of their own, no demo workspace",
			connect: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testPool(t)
			enqueuer := &stubEnqueuer{}
			h := newSourcesRouter(t, pool, enqueuer, tt.demoSources...)
			giveLLMKey(t, pool, devUserEmail)

			if tt.connect {
				connectNotion(t, pool, devUserEmail)
			}
			if tt.useDemo {
				rec := putJSON(t, h, "/api/connections/mode", `{"use_demo_workspace":true}`)
				if rec.Code != http.StatusOK {
					t.Fatalf("PUT mode = %d (body %q)", rec.Code, rec.Body.String())
				}
			}
			if tt.staleDemoToggle {
				forceUseDemo(t, pool, devUserEmail)
			}

			rec := postChat(t, h, `{"message":"who blocked ATLAS-1?"}`)

			if !tt.want409 {
				if rec.Code != http.StatusAccepted {
					t.Fatalf("POST /api/chat = %d, want 202 (body %q)", rec.Code, rec.Body.String())
				}
				return
			}

			if rec.Code != http.StatusConflict {
				t.Fatalf("POST /api/chat = %d, want 409 (body %q)", rec.Code, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode 409 body %q: %v", rec.Body.String(), err)
			}
			if body.Error != "no_sources_connected" {
				t.Errorf(`error = %q, want "no_sources_connected" (the frontend routes on this exact string)`, body.Error)
			}

			// Nothing was created: a 409 is an onboarding state, not a failed run.
			if n := queryInt(t, pool, `SELECT count(*) FROM agent_runs`); n != 0 {
				t.Errorf("agent_runs = %d after the 409, want 0", n)
			}
			if n := queryInt(t, pool, `SELECT count(*) FROM conversations`); n != 0 {
				t.Errorf("conversations = %d after the 409, want 0", n)
			}
			if n := queryInt(t, pool, `SELECT count(*) FROM messages`); n != 0 {
				t.Errorf("messages = %d after the 409, want 0", n)
			}
			if enqueuer.callCount() != 0 {
				t.Errorf("runs enqueued = %d after the 409, want 0", enqueuer.callCount())
			}
		})
	}
}

// Switching the demo toggle on needs a demo to exist. Switching off is always allowed.
func TestPutConnectionsModeRefusesADemoThatDoesNotExist(t *testing.T) {
	t.Run("on is refused where there is no demo workspace", func(t *testing.T) {
		pool := testPool(t)
		h := newSourcesRouter(t, pool, &stubEnqueuer{})

		rec := putJSON(t, h, "/api/connections/mode", `{"use_demo_workspace":true}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("PUT mode = %d, want 409 (body %q)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "no demo workspace") {
			t.Errorf("body %q does not explain that there is no demo workspace", rec.Body.String())
		}
	})

	t.Run("on is accepted where there is one", func(t *testing.T) {
		pool := testPool(t)
		h := newSourcesRouter(t, pool, &stubEnqueuer{}, "jira")

		if rec := putJSON(t, h, "/api/connections/mode", `{"use_demo_workspace":true}`); rec.Code != http.StatusOK {
			t.Fatalf("PUT mode = %d, want 200 (body %q)", rec.Code, rec.Body.String())
		}
	})

	t.Run("off is always accepted, even with no demo workspace", func(t *testing.T) {
		pool := testPool(t)
		h := newSourcesRouter(t, pool, &stubEnqueuer{})
		giveLLMKey(t, pool, devUserEmail)
		forceUseDemo(t, pool, devUserEmail)

		if rec := putJSON(t, h, "/api/connections/mode", `{"use_demo_workspace":false}`); rec.Code != http.StatusOK {
			t.Fatalf("PUT mode off = %d, want 200 (body %q)", rec.Code, rec.Body.String())
		}
	})
}

// indexing_available needs a demo and the server's OpenAI key; demo without the key
// reports demo_available true and indexing_available false.
func TestGetConnectionsReportsIndexingSeparatelyFromTheDemo(t *testing.T) {
	newRouter := func(t *testing.T, pool *pgxpool.Pool, indexSources []string, demoSources ...string) http.Handler {
		t.Helper()
		cipher, err := keys.NewCipher(testKeyEncryptionSecret)
		if err != nil {
			t.Fatalf("build cipher: %v", err)
		}
		return api.NewRouter(withTestAuth(api.Deps{
			DB:           pool,
			Enqueuer:     &stubEnqueuer{},
			Model:        testModel,
			Logger:       discardLogger(),
			Keys:         newTestKeysService(t, pool),
			Connections:  connections.NewService(pool, cipher, demoSources...),
			IndexSources: indexSources,
		}))
	}

	read := func(t *testing.T, h http.Handler) (demo, indexing bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/connections", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/connections = %d (body %q)", rec.Code, rec.Body.String())
		}
		var body struct {
			DemoAvailable     bool `json:"demo_available"`
			IndexingAvailable bool `json:"indexing_available"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), err)
		}
		return body.DemoAvailable, body.IndexingAvailable
	}

	t.Run("a demo with an index reports both", func(t *testing.T) {
		pool := testPool(t)
		demo, indexing := read(t, newRouter(t, pool, []string{"jira"}, "jira"))
		if !demo || !indexing {
			t.Errorf("demo_available = %v, indexing_available = %v, want both true", demo, indexing)
		}
	})

	t.Run("a demo with no server key has no index", func(t *testing.T) {
		pool := testPool(t)
		demo, indexing := read(t, newRouter(t, pool, nil, "jira"))
		if !demo {
			t.Error("demo_available = false, want true — the demo sources are configured")
		}
		if indexing {
			t.Error("indexing_available = true, want false — there is no corpus to browse")
		}
	})

	t.Run("no demo workspace has neither", func(t *testing.T) {
		pool := testPool(t)
		demo, indexing := read(t, newRouter(t, pool, nil))
		if demo || indexing {
			t.Errorf("demo_available = %v, indexing_available = %v, want both false", demo, indexing)
		}
	})
}

func TestGetConnectionsReportsDemoAvailabilityTruthfully(t *testing.T) {
	tests := []struct {
		name        string
		demoSources []string

		wantAvailable bool
		wantSources   []string
	}{
		{
			name:          "no demo workspace configured",
			wantAvailable: false,
		},
		{
			name:          "a partial demo workspace names only what it covers",
			demoSources:   []string{"jira", "notion"},
			wantAvailable: true,
			wantSources:   []string{"jira", "notion"},
		},
		{
			name:          "a full demo workspace",
			demoSources:   []string{"jira", "notion", "gmail"},
			wantAvailable: true,
			wantSources:   []string{"jira", "notion", "gmail"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testPool(t)
			h := newSourcesRouter(t, pool, &stubEnqueuer{}, tt.demoSources...)

			_, overview := getConnections(t, h)

			if overview.DemoAvailable != tt.wantAvailable {
				t.Errorf("demo_available = %t, want %t", overview.DemoAvailable, tt.wantAvailable)
			}
			if !slices.Equal(overview.DemoSources, tt.wantSources) {
				t.Errorf("demo_sources = %v, want %v", overview.DemoSources, tt.wantSources)
			}
			// A fresh account is in neither demo nor user mode.
			if overview.Mode != "none" {
				t.Errorf("mode for a fresh account = %q, want none", overview.Mode)
			}
			if overview.UseDemoWorkspace {
				t.Error("use_demo_workspace is on for a fresh account; the demo is entered on purpose, never inherited")
			}
		})
	}
}
