package api_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"cortex/internal/api"
)

// CORS admits exactly the configured frontend origin, on /api/* only, including
// plain GETs (EventSource never preflights).

const testFrontendOrigin = "http://localhost:3000"

// newCORSRouter builds a router with CORS for testFrontendOrigin; the stub DB is never queried.
func newCORSRouter() http.Handler {
	return api.NewRouter(withTestAuth(api.Deps{
		DB:             &stubDB{},
		Enqueuer:       &stubEnqueuer{},
		Model:          testModel,
		FrontendOrigin: testFrontendOrigin,
		Logger:         discardLogger(),
	}))
}

func TestCORSAdmitsOnlyTheConfiguredOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		path       string
		origin     string
		wantStatus int
		wantAllow  bool // Access-Control-Allow-* headers present
		wantVary   bool // Vary: Origin present
	}{
		{
			name:       "preflight from the configured origin is answered 204 with allow headers",
			method:     http.MethodOptions,
			path:       "/api/chat",
			origin:     testFrontendOrigin,
			wantStatus: http.StatusNoContent,
			wantAllow:  true,
			wantVary:   true,
		},
		{
			name:       "preflight from another origin is answered 204 without allow headers",
			method:     http.MethodOptions,
			path:       "/api/chat",
			origin:     "https://evil.example.com",
			wantStatus: http.StatusNoContent,
			wantAllow:  false,
			wantVary:   true,
		},
		{
			// EventSource does not preflight, so the plain GET must carry the header.
			name:      "plain GET from the configured origin carries the allow header",
			method:    http.MethodGet,
			path:      "/api/runs/not-a-uuid/events",
			origin:    testFrontendOrigin,
			wantAllow: true,
			wantVary:  true,
		},
		{
			name:      "plain GET from another origin carries no allow header",
			method:    http.MethodGet,
			path:      "/api/runs/not-a-uuid",
			origin:    "http://localhost:3001",
			wantAllow: false,
			wantVary:  true,
		},
		{
			// A same-origin or non-browser request sends no Origin at all.
			name:      "request without an Origin header gets no allow header",
			method:    http.MethodGet,
			path:      "/api/runs/not-a-uuid",
			origin:    "",
			wantAllow: false,
			wantVary:  true,
		},
		{
			name:      "the middleware is scoped to /api: healthz gets no CORS headers",
			method:    http.MethodGet,
			path:      "/healthz",
			origin:    testFrontendOrigin,
			wantAllow: false,
			wantVary:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newCORSRouter()

			req := localRequest(tt.method, tt.path, nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.method == http.MethodOptions {
				// What a real browser preflight carries.
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				req.Header.Set("Access-Control-Request-Headers", "Content-Type")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if tt.wantStatus != 0 && rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}

			allowOrigin := rec.Header().Get("Access-Control-Allow-Origin")
			if tt.wantAllow {
				if allowOrigin != testFrontendOrigin {
					t.Errorf("Access-Control-Allow-Origin = %q, want %q", allowOrigin, testFrontendOrigin)
				}
				// PUT and DELETE are for /api/settings/llm-key.
				const wantAllowMethods = "GET, POST, PUT, DELETE, OPTIONS"
				if got := rec.Header().Get("Access-Control-Allow-Methods"); got != wantAllowMethods {
					t.Errorf("Access-Control-Allow-Methods = %q, want %q", got, wantAllowMethods)
				}
				// Sessions are cookies, so credentials must be allowed. Safe only with exact-match origins.
				if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
					t.Errorf("Access-Control-Allow-Credentials = %q, want %q", got, "true")
				}
				// EventSource reconnects preflight Last-Event-ID.
				const wantAllowHeaders = "Content-Type, Last-Event-ID"
				if got := rec.Header().Get("Access-Control-Allow-Headers"); got != wantAllowHeaders {
					t.Errorf("Access-Control-Allow-Headers = %q, want %q", got, wantAllowHeaders)
				}
			} else if allowOrigin != "" {
				t.Errorf("Access-Control-Allow-Origin = %q, want none", allowOrigin)
			}

			// Vary: Origin whenever CORS applies, so caches never mix origins.
			hasVary := slices.Contains(rec.Header().Values("Vary"), "Origin")
			if hasVary != tt.wantVary {
				t.Errorf("Vary contains Origin = %v, want %v (Vary = %q)",
					hasVary, tt.wantVary, rec.Header().Values("Vary"))
			}
		})
	}
}

// The allow header is the configured origin, never a wildcard or a reflection.
func TestCORSNeverReflectsTheRequestOrigin(t *testing.T) {
	t.Parallel()
	h := newCORSRouter()

	req := localRequest(http.MethodGet, "/api/runs/not-a-uuid", nil)
	req.Header.Set("Origin", "http://localhost:3000.evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q for a prefix-spoofed origin, want none", got)
	}
}

// Cross-origin state changes are refused before auth. With SameSite=None cookies, a
// no-preflight POST from another site would otherwise carry the session.
func TestCrossOriginStateChangesAreRefused(t *testing.T) {
	t.Parallel()
	h := newCORSRouter()

	tests := []struct {
		name    string
		method  string
		origin  string
		refused bool
	}{
		{"POST from another site", http.MethodPost, "https://evil.example", true},
		{"DELETE from another site", http.MethodDelete, "https://evil.example", true},
		{"POST from a sandboxed page (Origin: null)", http.MethodPost, "null", true},
		{"POST from a prefix-spoofed origin", http.MethodPost, testFrontendOrigin + ".evil.example", true},
		{"POST from the frontend", http.MethodPost, testFrontendOrigin, false},
		{"POST with no Origin (curl, make index)", http.MethodPost, "", false},
		{"GET from another site (CORS hides the response)", http.MethodGet, "https://evil.example", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := localRequest(tt.method, "/api/auth/logout", nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got := rec.Code == http.StatusForbidden; got != tt.refused {
				t.Errorf("status %d, refused = %v, want refused = %v", rec.Code, got, tt.refused)
			}
		})
	}
}
