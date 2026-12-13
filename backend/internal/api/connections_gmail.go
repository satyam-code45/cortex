package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/tools/gmail"
)

// Own path so it never collides with the login flow's cookie (Path /api/auth).
const connectStateCookiePath = "/api/connections"

// intentRead and intentWrite label what a connect flow asks Google for. Kept in
// the state cookie so a crafted callback can't claim a broader grant.
const (
	intentRead  = "read"
	intentWrite = "write"
)

// handleGmailConnect starts the Gmail connect flow: state + PKCE in a short-lived
// cookie, then redirect to Google consent. Asks for gmail.send only when writes=1,
// so a user who never enables writes never holds a token that can send.
// gmail.send is a restricted scope (needs Google review for public apps).
// offline + prompt=consent yields a refresh token. No nonce: no ID token here.
func (s *Server) handleGmailConnect(w http.ResponseWriter, r *http.Request) {
	state, err := auth.RandomState()
	if err != nil {
		s.deps.Logger.Error("connections: generate state", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	pkce, err := auth.NewPKCE()
	if err != nil {
		s.deps.Logger.Error("connections: generate pkce", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}

	intent := intentRead
	scopes := []string{gmail.ScopeReadonly}
	if r.URL.Query().Get("writes") == "1" {
		intent = intentWrite
		// Both scopes: the new grant replaces the old one, so send alone would lose read.
		scopes = []string{gmail.ScopeReadonly, gmail.ScopeSend, gmail.ScopeCompose}
	}

	secure, sameSite := s.cookieAttrs(r)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.ConnectStateCookieName,
		Value:    state + "." + pkce.Verifier + "." + intent,
		Path:     connectStateCookiePath,
		MaxAge:   int(stateTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})

	extra := url.Values{
		"access_type": {"offline"},
		"prompt":      {"consent"},
	}
	// Login hint only; the user can still pick another account.
	if user, ok := auth.UserFrom(r.Context()); ok && user.Email != "" {
		extra.Set("login_hint", user.Email)
	}
	authURL := s.deps.OIDC.Client.AuthCodeURL(auth.AuthCodeParams{
		RedirectURI: s.deps.ConnectRedirectURI,
		State:       state,
		PKCE:        pkce,
		Scopes:      scopes,
		Extra:       extra,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleGmailCallback finishes the connect flow: state check, code exchange,
// live mailbox validation, encrypted store. Reconnect uses the same path.
func (s *Server) handleGmailCallback(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	cookie, err := r.Cookie(auth.ConnectStateCookieName)
	if err != nil {
		writeError(w, logger, http.StatusBadRequest, "connect state missing or expired — start again from the Connections page")
		return
	}
	s.clearCookie(w, r, auth.ConnectStateCookieName, connectStateCookiePath)

	parts := strings.Split(cookie.Value, ".")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" {
		writeError(w, logger, http.StatusBadRequest, "connect state malformed — start again")
		return
	}
	stateVal, verifier := parts[0], parts[1]
	// Two-part cookie means read-only; default to the narrower intent.
	intent := intentRead
	if len(parts) == 3 && parts[2] == intentWrite {
		intent = intentWrite
	}
	if subtle.ConstantTimeCompare([]byte(stateVal), []byte(r.URL.Query().Get("state"))) != 1 {
		writeError(w, logger, http.StatusBadRequest, "connect state mismatch — start again")
		return
	}
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		// The user declined consent, or Google refused.
		s.redirectConnections(w, r, "error="+url.QueryEscape(errParam))
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		writeError(w, logger, http.StatusBadRequest, "callback carried no code")
		return
	}

	token, err := s.deps.OIDC.Client.ExchangeCode(r.Context(), code, s.deps.ConnectRedirectURI,
		&auth.PKCE{Verifier: verifier}, auth.ExchangeOptions{RequireRefreshToken: true})
	if errors.Is(err, auth.ErrNoRefreshToken) {
		// Missing refresh token despite prompt=consent: a stale grant on the user's
		// Google account.
		logger.Error("connections: gmail exchange returned no refresh token")
		s.redirectConnections(w, r, "error=no_refresh_token")
		return
	}
	if err != nil {
		logger.Error("connections: gmail code exchange failed", "error", err)
		writeError(w, logger, http.StatusBadGateway, "could not complete the Gmail connection with Google")
		return
	}

	// Validate the token against the mailbox before storing anything.
	gmailToken := &gmail.Token{
		RefreshToken: token.RefreshToken,
		AccessToken:  token.AccessToken,
		TokenType:    token.TokenType,
		Expiry:       token.Expiry,
		Scope:        token.Scope,
	}
	email, err := connections.ValidateGmail(r.Context(), s.gmailWebCredentials(), gmailToken, s.deps.GmailBaseURL, logger)
	if err != nil {
		logger.Error("connections: gmail mailbox validation failed", "error", err)
		s.redirectConnections(w, r, "error=gmail_validation_failed")
		return
	}

	creds := connections.GmailCredentials{
		RefreshToken: token.RefreshToken,
		// Scopes actually granted; the user may untick some on the consent screen.
		Scopes: token.Scope,
	}
	identity := map[string]string{"email": email}
	if err := s.deps.Connections.Save(r.Context(), user.ID, connections.SourceGmail, creds, identity); err != nil {
		logger.Error("connections: save gmail", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	// Save only defaults writes_enabled for new rows, so set it explicitly from
	// what Google granted.
	if intent == intentWrite {
		if !connections.GmailCanSend(creds) {
			logger.Warn("connections: gmail write consent completed without the send scope")
			s.redirectConnections(w, r, "error=gmail_send_not_granted")
			return
		}
		if err := s.deps.Connections.SetWritesEnabled(r.Context(), user.ID, connections.SourceGmail, true); err != nil {
			logger.Error("connections: enable gmail writes", "error", err)
			writeError(w, logger, http.StatusInternalServerError, "internal error")
			return
		}
		s.redirectConnections(w, r, "writes_enabled=gmail")
		return
	}

	// A reconnect can drop send permission, so the flag must follow or the UI would
	// claim writes work while no send tool is registered.
	if !connections.GmailCanSend(creds) {
		if err := s.deps.Connections.SetWritesEnabled(r.Context(), user.ID, connections.SourceGmail, false); err != nil {
			logger.Error("connections: disable gmail writes after a read-only reconnect", "error", err)
			writeError(w, logger, http.StatusInternalServerError, "internal error")
			return
		}
	}
	s.redirectConnections(w, r, "connected=gmail")
}

// redirectConnections sends the browser to the Connections page with a banner query.
func (s *Server) redirectConnections(w http.ResponseWriter, r *http.Request, query string) {
	http.Redirect(w, r, s.deps.FrontendOrigin+"/connections?"+query, http.StatusFound)
}

// gmailWebCredentials adapts the sign-in Web OAuth client for the gmail package.
func (s *Server) gmailWebCredentials() *gmail.Credentials {
	return &gmail.Credentials{
		ClientID:     s.deps.OIDC.Client.ID,
		ClientSecret: s.deps.OIDC.Client.Secret,
		AuthURI:      s.deps.OIDC.Client.AuthURL,
		TokenURI:     s.deps.OIDC.Client.TokenURL,
	}
}
