package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cortex/internal/api"
)

// newPublicHostRouter is newChatRouter with a public hostname configured.
func newPublicHostRouter(db api.DB, enqueuer api.Enqueuer, public string) http.Handler {
	return api.NewRouter(withTestAuth(api.Deps{
		DB:             db,
		Enqueuer:       enqueuer,
		Model:          testModel,
		Logger:         discardLogger(),
		PublicHostname: public,
	}))
}

// The Host check blocks DNS rebinding: a page whose record flips to 127.0.0.1
// would otherwise be same-origin with the API.
func TestRejectsUnexpectedHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		host       string
		wantStatus int
	}{
		{name: "localhost with port", host: "localhost:8080", wantStatus: http.StatusOK},
		{name: "localhost without port", host: "localhost", wantStatus: http.StatusOK},
		{name: "loopback IPv4", host: "127.0.0.1:8080", wantStatus: http.StatusOK},
		{name: "loopback IPv6", host: "[::1]:8080", wantStatus: http.StatusOK},
		{
			name:       "rebinding host is refused",
			host:       "attacker.example.com",
			wantStatus: http.StatusMisdirectedRequest,
		},
		{
			name:       "rebinding host with the right port is still refused",
			host:       "attacker.example.com:8080",
			wantStatus: http.StatusMisdirectedRequest,
		},
		{
			// The classic bypass: a name that merely contains an allowed one.
			name:       "hostname containing localhost is refused",
			host:       "localhost.attacker.example.com",
			wantStatus: http.StatusMisdirectedRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newChatRouter(&stubDB{}, &stubEnqueuer{})

			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
		})
	}
}

// A hosted deployment answers to its configured public hostname and nothing else.
func TestAnswersToTheConfiguredPublicHostname(t *testing.T) {
	t.Parallel()

	const public = "cortex-api.onrender.com"

	tests := []struct {
		name       string
		host       string
		wantStatus int
	}{
		{name: "the configured public name", host: public, wantStatus: http.StatusOK},
		{name: "with a port", host: public + ":443", wantStatus: http.StatusOK},
		{name: "case-insensitive", host: "Cortex-API.OnRender.com", wantStatus: http.StatusOK},
		{name: "loopback still works", host: "localhost:8080", wantStatus: http.StatusOK},
		{
			name:       "another host on the same platform is refused",
			host:       "someone-else.onrender.com",
			wantStatus: http.StatusMisdirectedRequest,
		},
		{
			// The same bypass as above, against the configured name this time.
			name:       "a name merely containing the public one is refused",
			host:       public + ".attacker.example.com",
			wantStatus: http.StatusMisdirectedRequest,
		},
		{name: "an unrelated host is refused", host: "attacker.example.com", wantStatus: http.StatusMisdirectedRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPublicHostRouter(&stubDB{}, &stubEnqueuer{}, public)

			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
		})
	}
}

// A local run must answer to loopback only, whatever a deployment would allow.
func TestWithNoPublicHostnameOnlyLoopbackIsAnswered(t *testing.T) {
	t.Parallel()

	h := newPublicHostRouter(&stubDB{}, &stubEnqueuer{}, "")
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Host = "cortex-api.onrender.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("status = %d, want 421 — an unconfigured deployment name is not allowed",
			rec.Code)
	}
}

// A rejected Host is turned away before the handler runs.
func TestUnexpectedHostReachesNoHandler(t *testing.T) {
	t.Parallel()

	enqueuer := &stubEnqueuer{}
	db := &stubDB{}
	h := newChatRouter(db, enqueuer)

	req := httptest.NewRequest(http.MethodPost, "/api/chat",
		strings.NewReader(`{"message":"spend my money"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "attacker.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMisdirectedRequest)
	}
	if enqueuer.callCount() != 0 {
		t.Errorf("enqueued %d runs, want 0", enqueuer.callCount())
	}
	if db.begins != 0 {
		t.Errorf("database transactions started = %d, want 0", db.begins)
	}
}

// Split deployments need SameSite=None cookies or the session is never sent.
// Browsers only honour None with Secure, so both are asserted.
func TestAuthCookieIsSendableFromTheConfiguredFrontend(t *testing.T) {
	tests := []struct {
		name         string
		crossSite    bool
		secure       bool
		wantSameSite string
		wantSecure   bool
	}{
		{
			name:         "split deployment",
			crossSite:    true,
			secure:       true,
			wantSameSite: "None",
			wantSecure:   true,
		},
		{
			name:         "local run, one site",
			crossSite:    false,
			secure:       false,
			wantSameSite: "Lax",
			wantSecure:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := api.NewRouter(withTestAuth(api.Deps{
				DB:              &stubDB{},
				Enqueuer:        &stubEnqueuer{},
				Model:           testModel,
				Logger:          discardLogger(),
				CookieSecure:    tt.secure,
				CookieCrossSite: tt.crossSite,
			}))

			// The login state cookie needs the same attributes as the session cookie.
			req := localRequest(http.MethodGet, "/api/auth/google/login", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			cookies := rec.Result().Cookies()
			if len(cookies) == 0 {
				t.Fatalf("no cookie set (status %d, body %q)", rec.Code, rec.Body.String())
			}
			raw := rec.Header().Get("Set-Cookie")
			if !strings.Contains(raw, "SameSite="+tt.wantSameSite) {
				t.Errorf("Set-Cookie = %q, want it to carry SameSite=%s", raw, tt.wantSameSite)
			}
			if cookies[0].Secure != tt.wantSecure {
				t.Errorf("Secure = %v, want %v (raw %q)", cookies[0].Secure, tt.wantSecure, raw)
			}
			// Browsers reject None without Secure, which would silently break login.
			if strings.Contains(raw, "SameSite=None") && !cookies[0].Secure {
				t.Error("SameSite=None without Secure: browsers will discard this cookie")
			}
		})
	}
}
