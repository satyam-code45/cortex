package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"cortex/internal/api"
	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/keys"
)

// One-click "Connect Notion" and "Connect Jira", against a fake Notion and a
// fake Atlassian on one test server. The flows must refuse a forged state
// before any token exchange, store only what was proven to work, and never put
// a token in a response.

const (
	oauthNotionAccess    = "ntn_fake-oauth-access-token"
	oauthNotionRefresh   = "ntn_fake-oauth-refresh-token"
	oauthJiraAccess      = "atl-fake-access-token"
	oauthJiraRefresh     = "atl-fake-refresh-token"
	oauthJiraCloudID     = "11223344-a1b2-3b33-c444-def123456789"
	oauthJiraSite        = "https://acme.atlassian.net"
	oauthClientID        = "oauth-client-id"
	oauthClientSecret    = "oauth-client-secret"
	oauthNotionCallback  = "http://localhost:8080/api/connections/notion/callback"
	oauthJiraCallback    = "http://localhost:8080/api/connections/jira/callback"
	oauthNotionWorkspace = "Acme Workspace"
)

type fakeOAuthProviders struct {
	server *httptest.Server

	mu          sync.Mutex
	tokenCalls  int
	notionBody  map[string]string
	jiraBody    map[string]string
	noJiraSites bool
}

func newFakeOAuthProviders(t *testing.T) *fakeOAuthProviders {
	t.Helper()
	f := &fakeOAuthProviders{}
	mux := http.NewServeMux()
	writeJSONBody := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /notion/token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		if !ok || id != oauthClientID || secret != oauthClientSecret {
			t.Errorf("notion exchange auth = %q/%q, want the client credentials in Basic auth", id, secret)
		}
		if r.Header.Get("Notion-Version") == "" {
			t.Error("notion exchange sent no Notion-Version header")
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.tokenCalls++
		f.notionBody = body
		f.mu.Unlock()
		writeJSONBody(w, map[string]any{
			"access_token": oauthNotionAccess, "refresh_token": oauthNotionRefresh, "token_type": "bearer",
			"bot_id": "bot-1", "workspace_name": oauthNotionWorkspace, "workspace_id": "ws-1",
		})
	})
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+oauthNotionAccess {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"object":"user","name":"Cortex","type":"bot","bot":{"workspace_name":"` + oauthNotionWorkspace + `"}}`))
	})
	mux.HandleFunc("POST /atlassian/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.tokenCalls++
		f.jiraBody = body
		f.mu.Unlock()
		writeJSONBody(w, map[string]any{
			"access_token": oauthJiraAccess, "refresh_token": oauthJiraRefresh,
			"expires_in": 3600, "scope": strings.Join(connections.AtlassianScopes, " "),
		})
	})
	mux.HandleFunc("GET /oauth/token/accessible-resources", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+oauthJiraAccess {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		none := f.noJiraSites
		f.mu.Unlock()
		if none {
			writeJSONBody(w, []any{map[string]any{"id": "conf-only", "url": "https://wiki.example", "scopes": []string{"read:confluence-content.all"}}})
			return
		}
		writeJSONBody(w, []any{map[string]any{
			"id": oauthJiraCloudID, "url": oauthJiraSite, "name": "acme",
			"scopes": []string{"read:jira-work", "write:jira-work"},
		}})
	})
	mux.HandleFunc("GET /ex/jira/"+oauthJiraCloudID+"/rest/api/3/myself", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+oauthJiraAccess {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSONBody(w, map[string]any{"accountId": "acc-1", "displayName": "Asha Rao", "emailAddress": "asha@acme.example"})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func newOAuthConnectRouter(t *testing.T, db api.DB, f *fakeOAuthProviders, configured bool) http.Handler {
	t.Helper()
	deps := api.Deps{
		DB:                       db,
		Enqueuer:                 &stubEnqueuer{},
		Model:                    testModel,
		Logger:                   discardLogger(),
		Keys:                     newTestKeysService(t, db),
		Connections:              newConnectionsService(t, db),
		FrontendOrigin:           testFrontendOrigin,
		NotionBaseURL:            f.server.URL,
		NotionConnectRedirectURI: oauthNotionCallback,
		JiraConnectRedirectURI:   oauthJiraCallback,
	}
	if configured {
		deps.NotionOAuth = &connections.NotionOAuth{ClientID: oauthClientID, ClientSecret: oauthClientSecret, TokenURL: f.server.URL + "/notion/token"}
		deps.AtlassianOAuth = &connections.AtlassianOAuth{
			ClientID: oauthClientID, ClientSecret: oauthClientSecret,
			TokenURL: f.server.URL + "/atlassian/token", APIURL: f.server.URL,
		}
	}
	return api.NewRouter(withTestAuth(deps))
}

// startOAuthConnect drives the connect leg and returns the consent URL and the
// state cookie.
func startOAuthConnect(t *testing.T, h http.Handler, source string) (*url.URL, *http.Cookie) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/connections/"+source+"/connect", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("%s connect status = %d, want 302 (body %q)", source, rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse consent URL: %v", err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.ConnectStateCookieName+"_"+source {
			if !c.HttpOnly || c.Path != "/api/connections" {
				t.Errorf("state cookie HttpOnly=%v Path=%q, want HttpOnly on /api/connections", c.HttpOnly, c.Path)
			}
			if c.Value != loc.Query().Get("state") || c.Value == "" {
				t.Error("state cookie does not match the consent URL's state")
			}
			return loc, c
		}
	}
	t.Fatalf("%s connect set no state cookie", source)
	return nil, nil
}

func finishOAuthConnect(t *testing.T, h http.Handler, source, query string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := localRequest(http.MethodGet, "/api/connections/"+source+"/callback?"+query, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// storedCredentials decrypts the one stored connection for source into creds
// and returns its identity JSON.
func storedCredentials(t *testing.T, pool api.DB, source string, creds any) string {
	t.Helper()
	var ciphertext []byte
	var identity string
	if err := pool.QueryRow(context.Background(),
		`SELECT credentials_ciphertext, identity::text FROM user_connections WHERE source = $1`, source).
		Scan(&ciphertext, &identity); err != nil {
		t.Fatalf("read stored %s connection: %v", source, err)
	}
	cipher, err := keys.NewCipher(testKeyEncryptionSecret)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := cipher.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if err := json.Unmarshal([]byte(plain), creds); err != nil {
		t.Fatalf("unmarshal credentials: %v", err)
	}
	return identity
}

func TestNotionOneClickConnectStoresTheGrant(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	h := newOAuthConnectRouter(t, pool, f, true)

	loc, cookie := startOAuthConnect(t, h, "notion")
	q := loc.Query()
	if loc.Host != "api.notion.com" || q.Get("owner") != "user" || q.Get("response_type") != "code" ||
		q.Get("client_id") != oauthClientID || q.Get("redirect_uri") != oauthNotionCallback {
		t.Errorf("consent URL = %s, want Notion's authorize with owner=user, our client and callback", loc)
	}

	rec := finishOAuthConnect(t, h, "notion", "state="+url.QueryEscape(cookie.Value)+"&code=c1", cookie)
	if got := rec.Header().Get("Location"); got != testFrontendOrigin+"/connections?connected=notion" {
		t.Fatalf("callback → %d %q, want the success redirect (body %q)", rec.Code, got, rec.Body.String())
	}
	if f.notionBody["grant_type"] != "authorization_code" || f.notionBody["code"] != "c1" || f.notionBody["redirect_uri"] != oauthNotionCallback {
		t.Errorf("notion exchange body = %v", f.notionBody)
	}
	var creds connections.NotionCredentials
	identity := storedCredentials(t, pool, "notion", &creds)
	if creds.Token != oauthNotionAccess || creds.RefreshToken != oauthNotionRefresh {
		t.Errorf("stored notion credentials = %+v", creds)
	}
	if !strings.Contains(identity, oauthNotionWorkspace) {
		t.Errorf("identity = %s, want the workspace name", identity)
	}
}

func TestJiraOneClickConnectStoresSiteAndRefreshToken(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	h := newOAuthConnectRouter(t, pool, f, true)

	loc, cookie := startOAuthConnect(t, h, "jira")
	q := loc.Query()
	if loc.Host != "auth.atlassian.com" || q.Get("audience") != "api.atlassian.com" || q.Get("prompt") != "consent" ||
		!strings.Contains(q.Get("scope"), "offline_access") || q.Get("redirect_uri") != oauthJiraCallback {
		t.Errorf("consent URL = %s, want Atlassian's authorize with offline_access and our callback", loc)
	}

	rec := finishOAuthConnect(t, h, "jira", "state="+url.QueryEscape(cookie.Value)+"&code=c2", cookie)
	if got := rec.Header().Get("Location"); got != testFrontendOrigin+"/connections?connected=jira" {
		t.Fatalf("callback → %d %q, want the success redirect (body %q)", rec.Code, got, rec.Body.String())
	}
	if f.jiraBody["client_secret"] != oauthClientSecret || f.jiraBody["code"] != "c2" {
		t.Errorf("atlassian exchange body lacks the client secret or code: %v", f.jiraBody)
	}
	var creds connections.JiraCredentials
	identity := storedCredentials(t, pool, "jira", &creds)
	want := connections.JiraCredentials{BaseURL: oauthJiraSite, CloudID: oauthJiraCloudID, RefreshToken: oauthJiraRefresh}
	if creds != want {
		t.Errorf("stored jira credentials = %+v, want %+v", creds, want)
	}
	// The site only: the Atlassian app is declared as storing no personal
	// data, so neither the account's name nor its email may be kept.
	if !strings.Contains(identity, oauthJiraSite) || strings.Contains(identity, "Asha Rao") || strings.Contains(identity, "asha@") {
		t.Errorf("identity = %s, want the site and no name or email", identity)
	}
	for _, token := range []string{oauthJiraAccess, oauthJiraRefresh} {
		if strings.Contains(rec.Body.String()+rec.Header().Get("Location"), token) {
			t.Error("the callback response carries a token")
		}
	}
}

func TestOneClickCallbackRefusesAForgedStateBeforeExchanging(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	h := newOAuthConnectRouter(t, pool, f, true)

	for _, source := range []string{"notion", "jira"} {
		_, cookie := startOAuthConnect(t, h, source)
		rec := finishOAuthConnect(t, h, source, "state=forged&code=c", cookie)
		if got := rec.Header().Get("Location"); !strings.Contains(got, "error=connect_expired") {
			t.Errorf("%s forged state → %q, want the connect_expired banner", source, got)
		}
		rec = finishOAuthConnect(t, h, source, "state=whatever&code=c", nil)
		if got := rec.Header().Get("Location"); !strings.Contains(got, "error=connect_expired") {
			t.Errorf("%s missing cookie → %q, want the connect_expired banner", source, got)
		}
	}
	if f.tokenCalls != 0 {
		t.Errorf("forged states reached the token endpoint %d time(s)", f.tokenCalls)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM user_connections`); n != 0 {
		t.Errorf("stored connections = %d, want 0", n)
	}
}

func TestOneClickDeclinedConsentStoresNothing(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	h := newOAuthConnectRouter(t, pool, f, true)

	_, cookie := startOAuthConnect(t, h, "jira")
	rec := finishOAuthConnect(t, h, "jira", "state="+url.QueryEscape(cookie.Value)+"&error=access_denied", cookie)
	if got := rec.Header().Get("Location"); got != testFrontendOrigin+"/connections?error=access_denied&source=jira" {
		t.Errorf("declined consent → %q", got)
	}
	if f.tokenCalls != 0 || queryInt(t, pool, `SELECT count(*) FROM user_connections`) != 0 {
		t.Error("a declined consent exchanged a code or stored a connection")
	}
}

func TestJiraConnectWithNoJiraSiteStoresNothing(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	f.noJiraSites = true
	h := newOAuthConnectRouter(t, pool, f, true)

	_, cookie := startOAuthConnect(t, h, "jira")
	rec := finishOAuthConnect(t, h, "jira", "state="+url.QueryEscape(cookie.Value)+"&code=c", cookie)
	if got := rec.Header().Get("Location"); !strings.Contains(got, "error=jira_no_site") {
		t.Errorf("no-site consent → %q, want the jira_no_site banner", got)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM user_connections`); n != 0 {
		t.Errorf("stored connections = %d, want 0", n)
	}
}

func TestOneClickIsOffWithoutTheApps(t *testing.T) {
	pool := testPool(t)
	f := newFakeOAuthProviders(t)
	h := newOAuthConnectRouter(t, pool, f, false)

	for _, source := range []string{"notion", "jira"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/connections/"+source+"/connect", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s connect without an app = %d, want 404", source, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/connections", nil))
	var body struct {
		OneClick map[string]bool `json:"one_click"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode connections: %v (%s)", err, rec.Body.String())
	}
	if body.OneClick["jira"] || body.OneClick["notion"] || !body.OneClick["gmail"] {
		t.Errorf("one_click = %v, want only gmail without the apps", body.OneClick)
	}
}
