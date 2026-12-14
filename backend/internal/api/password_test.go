package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/api"
)

// Email and password flow end to end, including link and session revocation.

type sentMail struct{ to, body string }

func newPasswordRouter(t *testing.T, pool *pgxpool.Pool, mail *[]sentMail, allowed []string) http.Handler {
	t.Helper()
	return api.NewRouter(withTestAuth(api.Deps{
		DB:             pool,
		Enqueuer:       &stubEnqueuer{},
		Model:          testModel,
		Logger:         discardLogger(),
		Keys:           newTestKeysService(t, pool),
		FrontendOrigin: testFrontendOrigin,
		AllowedEmails:  allowed,
		SendMail: func(to, _, body, html string) error {
			// the HTML copy carries the same link behind a button
			if link := strings.TrimSpace(body[strings.Index(body, "http"):strings.Index(body, "\r\n\r\nIt works")]); !strings.Contains(html, `href="`+link+`"`) || !strings.Contains(html, "Set password") {
				t.Errorf("html body lacks the button for %s", link)
			}
			*mail = append(*mail, sentMail{to, body})
			return nil
		},
	}))
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := anonymousRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// tokenFrom pulls the link token out of a mailed body.
func tokenFrom(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, "/login/reset?token=")
	if i < 0 {
		t.Fatalf("no link in mail: %q", body)
	}
	raw := strings.Fields(body[i+len("/login/reset?token="):])[0]
	tok, err := url.QueryUnescape(raw)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestPasswordSignUpLoginAndReset(t *testing.T) {
	pool := testPool(t)
	var mail []sentMail
	h := newPasswordRouter(t, pool, &mail, nil)
	email := "pw-" + uuid.NewString() + "@cortex.test"

	// No account yet: login refuses, in the same words as a wrong password.
	if rec := postJSON(h, "/api/auth/password/login", `{"email":"`+email+`","password":"whatever12345"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("login before sign-up = %d, want 401", rec.Code)
	}

	if rec := postJSON(h, "/api/auth/password/link", `{"email":"`+strings.ToUpper(email)+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("link = %d %s, want 204", rec.Code, rec.Body)
	}
	if len(mail) != 1 || mail[0].to != email {
		t.Fatalf("mail = %+v, want one to %s", mail, email)
	}
	// A second request inside the cooldown answers the same and sends nothing.
	if rec := postJSON(h, "/api/auth/password/link", `{"email":"`+email+`"}`); rec.Code != http.StatusNoContent || len(mail) != 1 {
		t.Fatalf("second link = %d with %d mails, want 204 and still 1", rec.Code, len(mail))
	}
	token := tokenFrom(t, mail[0].body)

	if rec := postJSON(h, "/api/auth/password/set", `{"token":"`+token+`","password":"short"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("short password = %d, want 400", rec.Code)
	}
	rec := postJSON(h, "/api/auth/password/set", `{"token":"`+token+`","password":"First password 1!"}`)
	if rec.Code != http.StatusNoContent || sessionCookieFrom(rec) == nil {
		t.Fatalf("set = %d %s, want 204 with a session", rec.Code, rec.Body)
	}
	firstSession := sessionCookieFrom(rec)
	if rec := postJSON(h, "/api/auth/password/set", `{"token":"`+token+`","password":"Another password 3!"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("reused link = %d, want 400", rec.Code)
	}

	tests := []struct {
		name, password string
		want           int
	}{
		{"wrong password", "first passwor", http.StatusUnauthorized},
		{"right password", "First password 1!", http.StatusNoContent},
	}
	for _, tc := range tests {
		rec := postJSON(h, "/api/auth/password/login", `{"email":"`+email+`","password":"`+tc.password+`"}`)
		if rec.Code != tc.want {
			t.Errorf("%s: login = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}

	// Forgot password: a reset signs out the session made before it.
	var reset []sentMail
	h2 := newPasswordRouter(t, pool, &reset, nil)
	// The cooldown is per address and the first link is under a minute old.
	if _, err := pool.Exec(t.Context(), `UPDATE password_links SET created_at = now() - interval '2 minutes' WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	postJSON(h2, "/api/auth/password/link", `{"email":"`+email+`"}`)
	if len(reset) != 1 {
		t.Fatalf("reset mails = %d, want 1", len(reset))
	}
	if rec := postJSON(h2, "/api/auth/password/set", `{"token":"`+tokenFrom(t, reset[0].body)+`","password":"Second password 2!"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("reset set = %d, want 204", rec.Code)
	}
	me := httptest.NewRecorder()
	h2.ServeHTTP(me, sessionRequest(http.MethodGet, "/api/auth/me", nil, firstSession))
	if me.Code != http.StatusUnauthorized {
		t.Errorf("session from before the reset: /me = %d, want 401", me.Code)
	}
	if rec := postJSON(h2, "/api/auth/password/login", `{"email":"`+email+`","password":"First password 1!"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("old password after reset = %d, want 401", rec.Code)
	}
}

func TestPasswordLinkRefusals(t *testing.T) {
	var mail []sentMail
	h := newPasswordRouter(t, testPool(t), &mail, []string{"allowed@cortex.test"})
	tests := []struct {
		name, body string
		want       int
	}{
		{"not an address", `{"email":"nope"}`, http.StatusBadRequest},
		{"display name smuggled in", `{"email":"Eve <eve@cortex.test>"}`, http.StatusBadRequest},
		{"not on the allowlist", `{"email":"other@cortex.test"}`, http.StatusForbidden},
	}
	for _, tc := range tests {
		if rec := postJSON(h, "/api/auth/password/link", tc.body); rec.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
	if len(mail) != 0 {
		t.Errorf("sent %d mails, want none", len(mail))
	}
}
