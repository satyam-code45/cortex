package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"cortex/internal/auth"
	"cortex/internal/store"
)

// Email and password sign-in.
//
// There is no separate sign-up: a new account and a forgotten password are the
// same request, "mail me a link to set my password". The link is what proves
// the person owns the address, so a password is never attached to an address
// nobody has opened mail for.

const (
	// passwordLinkTTL is how long a mailed link works.
	passwordLinkTTL = time.Hour
	// passwordLinkCooldown is the least time between two links to one address,
	// so the endpoint cannot be used to flood someone's inbox.
	passwordLinkCooldown = time.Minute
)

type passwordLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type passwordLinkRequest struct {
	Email string `json:"email"`
}

type passwordSetRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// decodeAuthJSON reads a small JSON body, answering the error itself.
func (s *Server) decodeAuthJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// The JSON requirement forces a CORS preflight, the CSRF guard here as on
	// every mutating endpoint.
	if !hasJSONContentType(r) {
		writeError(w, s.deps.Logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, s.deps.Logger, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// normalizeEmail lowercases a bare address and rejects anything else
// ("Name <a@b>", two addresses, header tricks).
func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(email)
	return email, err == nil && addr.Address == email && addr.Name == ""
}

func (s *Server) emailAllowed(email string) bool {
	return len(s.deps.AllowedEmails) == 0 || slices.Contains(s.deps.AllowedEmails, email)
}

// handlePasswordLogin signs in with an email and password.
//
// ponytail: guessing is slowed only by the hash cost (~0.2s a try); add a
// per-address failure counter if this sees real abuse.
func (s *Server) handlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	var req passwordLoginRequest
	if !s.decodeAuthJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || req.Password == "" || len(req.Password) > auth.MaxPasswordLen {
		writeError(w, logger, http.StatusBadRequest, "an email address and a password are required")
		return
	}
	if !s.emailAllowed(email) {
		writeError(w, logger, http.StatusForbidden, "not_allowed")
		return
	}

	q := store.New(s.deps.DB)
	row, err := q.GetUserPasswordByEmail(r.Context(), email)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || (err == nil && row.PasswordHash == nil):
		// One answer for "no such account", "no password yet" and "wrong
		// password", in the same time, so the form does not reveal who has
		// an account.
		auth.CheckNoPassword(req.Password)
		writeError(w, logger, http.StatusUnauthorized, "wrong email or password")
		return
	case err != nil:
		logger.Error("auth: load password", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !auth.CheckPassword(*row.PasswordHash, req.Password) {
		writeError(w, logger, http.StatusUnauthorized, "wrong email or password")
		return
	}
	if err := s.startSession(w, r, q, row.ID); err != nil {
		logger.Error("auth: start session", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePasswordLink mails a single-use link to set a password: for a new
// account and for a forgotten password alike. The answer is the same whether
// or not the address has an account.
func (s *Server) handlePasswordLink(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	var req passwordLinkRequest
	if !s.decodeAuthJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeError(w, logger, http.StatusBadRequest, "enter a valid email address")
		return
	}
	if !s.emailAllowed(email) {
		writeError(w, logger, http.StatusForbidden, "not_allowed")
		return
	}
	// Without a mail server the link can only be logged, which is fine on a
	// laptop and a leak anywhere else.
	if s.deps.SendMail == nil && s.deps.PublicHostname != "" {
		writeError(w, logger, http.StatusServiceUnavailable, "email sign-in is not set up on this server — sign in with Google")
		return
	}

	q := store.New(s.deps.DB)
	recent, err := q.PasswordLinkSentSince(r.Context(), store.PasswordLinkSentSinceParams{
		Email:     email,
		CreatedAt: pgtype.Timestamptz{Time: time.Now().Add(-passwordLinkCooldown), Valid: true},
	})
	if err != nil {
		logger.Error("auth: check link cooldown", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if recent {
		// The earlier email is on its way; answering as if sent keeps the
		// cooldown from revealing anything.
		w.WriteHeader(http.StatusNoContent)
		return
	}

	token, hash, err := auth.NewSessionToken()
	if err != nil {
		logger.Error("auth: mint link token", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if err := q.CreatePasswordLink(r.Context(), store.CreatePasswordLinkParams{
		TokenHash: hash,
		Email:     email,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(passwordLinkTTL).UTC(), Valid: true},
	}); err != nil {
		logger.Error("auth: store link", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if _, err := q.DeleteExpiredPasswordLinks(r.Context()); err != nil {
		logger.Warn("auth: sweep expired links", "error", err)
	}

	link := s.deps.FrontendOrigin + "/login/reset?token=" + url.QueryEscape(token)
	if s.deps.SendMail == nil {
		logger.Warn("auth: no mail server configured; password link logged for local use", "email", email, "link", link)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body := "Open this link to set your Cortex password and sign in:\r\n\r\n" + link +
		"\r\n\r\nIt works once, for an hour. If you did not ask for it, ignore this email; nothing changes.\r\n"
	if err := s.deps.SendMail(email, "Set your Cortex password", body); err != nil {
		logger.Error("auth: send password link", "error", err)
		writeError(w, logger, http.StatusBadGateway, "could not send the email — try again in a minute")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePasswordSet spends a mailed link: it sets the password, creating the
// account on first use, signs out every other session and signs this one in.
func (s *Server) handlePasswordSet(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	var req passwordSetRequest
	if !s.decodeAuthJSON(w, r, &req) {
		return
	}
	if n := len([]rune(req.Password)); n < auth.MinPasswordLen || len(req.Password) > auth.MaxPasswordLen {
		writeError(w, logger, http.StatusBadRequest, "use at least 10 characters")
		return
	}
	if req.Token == "" {
		writeError(w, logger, http.StatusBadRequest, "this link is incomplete — ask for a new one")
		return
	}
	// Hashed before the link is spent, so a failure here does not cost the
	// person their link.
	hashed, err := auth.HashPassword(req.Password)
	if err != nil {
		logger.Error("auth: hash password", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	q := store.New(s.deps.DB)
	email, err := q.ConsumePasswordLink(r.Context(), auth.HashSessionToken(req.Token))
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, logger, http.StatusBadRequest, "this link has expired or was already used — ask for a new one")
		return
	}
	if err != nil {
		logger.Error("auth: consume link", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !s.emailAllowed(email) {
		writeError(w, logger, http.StatusForbidden, "not_allowed")
		return
	}

	// ponytail: three statements without a transaction; a failure between them
	// leaves the link spent, and the person asks for another.
	user, err := q.UpsertUser(r.Context(), email)
	if err == nil {
		err = q.SetUserPassword(r.Context(), store.SetUserPasswordParams{UserID: user.ID, Hash: hashed})
	}
	if err == nil {
		_, err = q.DeleteUserSessions(r.Context(), user.ID)
	}
	if err == nil {
		err = s.startSession(w, r, q, user.ID)
	}
	if err != nil {
		logger.Error("auth: set password", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
