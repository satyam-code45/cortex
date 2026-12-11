package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/tools/jira"
	"cortex/internal/tools/notion"
)

// One-click connect for Jira and Notion: the button sends the browser to the
// provider's consent screen, and the callback stores what comes back. It
// replaces the paste forms for everyone on a deployment that has registered
// the apps; the paste forms stay for self-hosters who have not.
//
// No PKCE: neither Atlassian nor Notion documents support for it, and both
// exchanges are confidential (the client secret never leaves the server). The
// state cookie is what binds the callback to the browser that started it.

// oauthStateCookie names the state cookie per source, so a Jira consent and a
// Gmail one started in two tabs cannot overwrite each other's state.
func oauthStateCookie(source string) string {
	return auth.ConnectStateCookieName + "_" + source
}

// startOAuthConnect parks a fresh state in a cookie and sends the browser to
// the consent URL that build returns for it.
func (s *Server) startOAuthConnect(w http.ResponseWriter, r *http.Request, source string, build func(state string) string) {
	state, err := auth.RandomState()
	if err != nil {
		s.deps.Logger.Error("connections: generate state", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	secure, sameSite := s.cookieAttrs(r)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie(source),
		Value:    state,
		Path:     connectStateCookiePath,
		MaxAge:   int(stateTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})
	http.Redirect(w, r, build(state), http.StatusFound)
}

// finishOAuthConnect checks a callback's state and returns its code. When ok
// is false it has already sent the browser back to Connections with a banner.
func (s *Server) finishOAuthConnect(w http.ResponseWriter, r *http.Request, source string) (code string, ok bool) {
	cookie, err := r.Cookie(oauthStateCookie(source))
	s.clearCookie(w, r, oauthStateCookie(source), connectStateCookiePath)
	if err != nil || cookie.Value == "" ||
		subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.URL.Query().Get("state"))) != 1 {
		s.redirectConnections(w, r, "error=connect_expired&source="+source)
		return "", false
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		// Declined on the consent screen, most often. Their choice; say so.
		s.redirectConnections(w, r, "error="+url.QueryEscape(errParam)+"&source="+source)
		return "", false
	}
	code = r.URL.Query().Get("code")
	if code == "" {
		s.redirectConnections(w, r, "error=connect_failed&source="+source)
		return "", false
	}
	return code, true
}

// handleNotionConnect starts "Connect Notion". Notion's consent screen is
// where the user picks which pages Cortex may read.
func (s *Server) handleNotionConnect(w http.ResponseWriter, r *http.Request) {
	if !s.deps.NotionOAuth.Configured() {
		writeError(w, s.deps.Logger, http.StatusNotFound, "this server has no Notion app — paste an integration token instead")
		return
	}
	s.startOAuthConnect(w, r, connections.SourceNotion, func(state string) string {
		q := url.Values{}
		q.Set("client_id", s.deps.NotionOAuth.ClientID)
		q.Set("redirect_uri", s.deps.NotionConnectRedirectURI)
		q.Set("response_type", "code")
		q.Set("owner", "user")
		q.Set("state", state)
		return connections.NotionAuthURL + "?" + q.Encode()
	})
}

// handleNotionCallback finishes "Connect Notion": exchange, one live call to
// prove the token works, encrypted store.
func (s *Server) handleNotionCallback(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok || !s.deps.NotionOAuth.Configured() {
		writeError(w, logger, http.StatusNotFound, "not found")
		return
	}
	code, ok := s.finishOAuthConnect(w, r, connections.SourceNotion)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
	defer cancel()

	grant, err := s.deps.NotionOAuth.Exchange(ctx, code, s.deps.NotionConnectRedirectURI)
	if err != nil {
		logger.Error("connections: notion code exchange failed", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=notion")
		return
	}
	client, err := notion.NewClient(notion.Config{Token: grant.AccessToken, BaseURL: s.deps.NotionBaseURL, Logger: logger})
	if err != nil {
		logger.Error("connections: notion client", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=notion")
		return
	}
	bot, err := client.CurrentBot(ctx)
	if err != nil {
		logger.Error("connections: notion validation failed", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=notion")
		return
	}

	identity := notionIdentity{BotName: bot.Name, WorkspaceName: bot.WorkspaceName}
	if identity.WorkspaceName == "" {
		identity.WorkspaceName = grant.WorkspaceName
	}
	creds := connections.NotionCredentials{Token: grant.AccessToken, RefreshToken: grant.RefreshToken}
	if err := s.deps.Connections.Save(r.Context(), user.ID, connections.SourceNotion, creds, identity); err != nil {
		logger.Error("connections: save notion", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	s.redirectConnections(w, r, "connected=notion")
}

// handleJiraConnect starts "Connect Jira". Atlassian's consent screen is where
// the user picks their site, so there is no URL, email or token to type.
func (s *Server) handleJiraConnect(w http.ResponseWriter, r *http.Request) {
	if !s.deps.AtlassianOAuth.Configured() {
		writeError(w, s.deps.Logger, http.StatusNotFound, "this server has no Atlassian app — paste an API token instead")
		return
	}
	s.startOAuthConnect(w, r, connections.SourceJira, func(state string) string {
		q := url.Values{}
		q.Set("audience", "api.atlassian.com")
		q.Set("client_id", s.deps.AtlassianOAuth.ClientID)
		q.Set("scope", strings.Join(connections.AtlassianScopes, " "))
		q.Set("redirect_uri", s.deps.JiraConnectRedirectURI)
		q.Set("state", state)
		q.Set("response_type", "code")
		q.Set("prompt", "consent")
		return connections.AtlassianAuthURL + "?" + q.Encode()
	})
}

// handleJiraCallback finishes "Connect Jira": exchange, find the granted site,
// one live call as the user, encrypted store.
func (s *Server) handleJiraCallback(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok || !s.deps.AtlassianOAuth.Configured() {
		writeError(w, logger, http.StatusNotFound, "not found")
		return
	}
	code, ok := s.finishOAuthConnect(w, r, connections.SourceJira)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
	defer cancel()
	oauth := s.deps.AtlassianOAuth

	token, err := oauth.Exchange(ctx, code, s.deps.JiraConnectRedirectURI)
	if err != nil {
		logger.Error("connections: jira code exchange failed", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=jira")
		return
	}
	site, err := oauth.JiraSite(ctx, token.AccessToken)
	if errors.Is(err, connections.ErrNoJiraSite) {
		s.redirectConnections(w, r, "error=jira_no_site&source=jira")
		return
	}
	if err != nil {
		logger.Error("connections: jira site lookup failed", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=jira")
		return
	}
	client, err := jira.NewClient(jira.Config{
		BaseURL:       oauth.JiraAPIBase(site.CloudID),
		SiteURL:       site.URL,
		AccessToken:   func(context.Context) (string, error) { return token.AccessToken, nil },
		AllowUnscoped: true,
		Logger:        logger,
	})
	if err != nil {
		logger.Error("connections: jira client", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=jira")
		return
	}
	if _, err := client.Myself(ctx); err != nil {
		logger.Error("connections: jira validation failed", "error", err)
		s.redirectConnections(w, r, "error=connect_failed&source=jira")
		return
	}

	// Only the site is kept, not the account's name or email. The Atlassian
	// app is declared as storing no personal data, which spares it the
	// Personal Data Reporting API; keeping a name or an email here would make
	// that declaration false. The live call above still proves the token works.
	identity := jiraIdentity{SiteURL: site.URL}
	creds := connections.JiraCredentials{BaseURL: site.URL, CloudID: site.CloudID, RefreshToken: token.RefreshToken}
	if err := s.deps.Connections.Save(r.Context(), user.ID, connections.SourceJira, creds, identity); err != nil {
		logger.Error("connections: save jira", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	s.redirectConnections(w, r, "connected=jira")
}
