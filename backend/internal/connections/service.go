// Package connections stores and serves per-user source connections:
// a user's own Jira, Notion, and Gmail credentials, encrypted with the same
// AES-256-GCM envelope as LLM keys. It also builds the per-run tool registry
// from those connections — demo mode is all-or-nothing, so a run sees either
// the full demo workspace or ONLY the user's connected sources, never a mix.
package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"cortex/internal/agent"
	"cortex/internal/keys"
	"cortex/internal/store"
	"cortex/internal/tools/gmail"
)

// Source names, matching the user_connections.source CHECK constraint.
const (
	SourceJira   = "jira"
	SourceNotion = "notion"
	SourceGmail  = "gmail"
)

// ValidSource reports whether name is a connectable source.
func ValidSource(name string) bool {
	return name == SourceJira || name == SourceNotion || name == SourceGmail
}

// ErrNoConnection is returned when a user has no stored connection for a source.
var ErrNoConnection = errors.New("connections: no connection on file")

// ErrUnusableCredentials is returned when stored credentials exist but cannot
// be decrypted (the encryption secret rotated, or the blob is corrupt). Like
// ErrNoConnection it does not heal on retry — the user must reconnect.
var ErrUnusableCredentials = errors.New("connections: stored credentials are unusable")

// JiraCredentials is the plaintext shape encrypted for a jira connection.
//
// Two kinds share it. A pasted API token fills Email and APIToken. An OAuth
// connection ("Connect Jira") fills CloudID and RefreshToken instead, and its
// requests go through Atlassian's API gateway rather than the site itself.
// BaseURL is the site either way: it is what browse links and the
// Connections page show.
type JiraCredentials struct {
	BaseURL  string `json:"base_url"`
	Email    string `json:"email,omitempty"`
	APIToken string `json:"api_token,omitempty"`

	CloudID      string `json:"cloud_id,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// OAuth reports whether these credentials came from the OAuth connect flow.
func (c JiraCredentials) OAuth() bool { return c.RefreshToken != "" }

// NotionCredentials is the plaintext shape encrypted for a notion connection.
//
// Token is the bearer token either way: a pasted internal integration secret,
// or the access token the OAuth connect flow received. RefreshToken is kept
// from the OAuth flow so a token Notion one day expires can be renewed
// without sending the user through consent again.
type NotionCredentials struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// GmailCredentials is the plaintext shape encrypted for a gmail connection.
type GmailCredentials struct {
	RefreshToken string `json:"refresh_token"`
	// Scopes is the space-separated scope list Google actually granted, as
	// reported by the token response.
	//
	// Stored because it is the only way to answer "can this token send mail?"
	// without trying to send mail. A refresh token minted for gmail.readonly
	// looks identical to one minted for readonly plus send, and discovering the
	// difference at execution time would mean a person approving an email that
	// then cannot go out. Absent on connections made before writes existed,
	// which correctly reads as "no send scope" and requires re-consent.
	Scopes string `json:"scopes,omitempty"`
}

// Info is what the API may show about a connection: identity and status,
// never credentials. Identity holds display facts only (site URL, account
// name, mailbox address) — the paste/connect handlers construct it, and
// nothing secret ever goes in.
type Info struct {
	Source    string
	Status    string // "active" | "error"
	LastError string // safe message, set only when Status == "error"
	Identity  json.RawMessage
	UpdatedAt time.Time
	// WritesEnabled reports whether this connection may propose writes. False
	// by default and for every connection that predates writes: a read
	// connection never becomes a write connection by accident.
	WritesEnabled bool
}

// Service is the one path to the user_connections table. Everything above it
// handles either ciphertext or short-lived plaintext; nothing else touches
// the cipher.
type Service struct {
	db          store.DBTX
	cipher      *keys.Cipher
	demoSources []string
}

// NewService builds a Service.
//
// demoSources names the demo sources this deployment offers, empty when it has
// none. The service holds it because "can this user run anything?" and "should
// the demo card be offered?" are both questions about a user *and* the
// deployment, and answering them in one place keeps the API and the registry
// builder from drifting apart on what demo mode means.
func NewService(db store.DBTX, cipher *keys.Cipher, demoSources ...string) *Service {
	return &Service{db: db, cipher: cipher, demoSources: demoSources}
}

// DemoAvailable reports whether this deployment has a demo workspace to offer.
func (s *Service) DemoAvailable() bool { return len(s.demoSources) > 0 }

// DemoSources names the demo sources on offer, empty when there is no demo
// workspace.
func (s *Service) DemoSources() []string { return s.demoSources }

// HasSources reports whether this user's runs would have anything to search:
// any connection of their own, or the demo workspace when they have asked for
// it and this deployment has one.
//
// The chat handler calls it before creating anything, so a user with nothing
// connected gets a 409 that routes them to Connections rather than a run row
// that exists only to fail.
func (s *Service) HasSources(ctx context.Context, userID uuid.UUID) (bool, error) {
	infos, err := s.List(ctx, userID)
	if err != nil {
		return false, err
	}
	useDemo, err := s.UseDemo(ctx, userID)
	if err != nil {
		return false, err
	}
	// Mode already accounts for a toggle with no demo behind it, so there is
	// no special case here: anything other than "no sources" has something to
	// search.
	return Mode(len(infos), useDemo, s.DemoAvailable()) != ModeNone, nil
}

// Save encrypts and stores a user's credentials for one source, replacing any
// existing connection and clearing error state. The caller has already
// validated the credentials live against the provider; identity is the
// display facts that validation returned.
func (s *Service) Save(ctx context.Context, userID uuid.UUID, source string, credentials, identity any) error {
	if !ValidSource(source) {
		return fmt.Errorf("connections: unknown source %q", source)
	}
	plaintext, err := json.Marshal(credentials)
	if err != nil {
		return fmt.Errorf("connections: marshal credentials: %w", err)
	}
	ciphertext, err := s.cipher.Encrypt(string(plaintext))
	if err != nil {
		return fmt.Errorf("connections: encrypt credentials: %w", err)
	}
	identityJSON, err := json.Marshal(identity)
	if err != nil {
		return fmt.Errorf("connections: marshal identity: %w", err)
	}
	_, err = store.New(s.db).UpsertUserConnection(ctx, store.UpsertUserConnectionParams{
		UserID:                userID,
		Source:                source,
		CredentialsCiphertext: ciphertext,
		Identity:              identityJSON,
	})
	if err != nil {
		return fmt.Errorf("connections: store connection: %w", err)
	}
	return nil
}

// Load decrypts a user's stored credentials for one source into credentials
// (a pointer to the source's *Credentials struct). The plaintext exists only
// in the caller's memory for the duration of one request or run:
// decrypt → construct client → discard.
func (s *Service) Load(ctx context.Context, userID uuid.UUID, source string, credentials any) error {
	row, err := store.New(s.db).GetUserConnection(ctx, store.GetUserConnectionParams{
		UserID: userID,
		Source: source,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoConnection
	}
	if err != nil {
		return fmt.Errorf("connections: load connection: %w", err)
	}
	return s.decrypt(row.CredentialsCiphertext, credentials)
}

func (s *Service) decrypt(ciphertext []byte, credentials any) error {
	plaintext, err := s.cipher.Decrypt(ciphertext)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnusableCredentials, err)
	}
	if err := json.Unmarshal([]byte(plaintext), credentials); err != nil {
		return fmt.Errorf("%w: %w", ErrUnusableCredentials, err)
	}
	return nil
}

// List reports every connection a user has, identity and status only —
// credentials stay ciphertext.
func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]Info, error) {
	rows, err := store.New(s.db).ListUserConnections(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("connections: list connections: %w", err)
	}
	infos := make([]Info, 0, len(rows))
	for _, row := range rows {
		info := Info{
			Source:        row.Source,
			Status:        row.Status,
			Identity:      json.RawMessage(row.Identity),
			UpdatedAt:     row.UpdatedAt.Time,
			WritesEnabled: row.WritesEnabled,
		}
		if row.LastError != nil {
			info.LastError = *row.LastError
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// Delete removes a user's connection for one source. ErrNoConnection when
// none was stored.
func (s *Service) Delete(ctx context.Context, userID uuid.UUID, source string) error {
	rows, err := store.New(s.db).DeleteUserConnection(ctx, store.DeleteUserConnectionParams{
		UserID: userID,
		Source: source,
	})
	if err != nil {
		return fmt.Errorf("connections: delete connection: %w", err)
	}
	if rows == 0 {
		return ErrNoConnection
	}
	return nil
}

// SetWritesEnabled turns writes on or off for one source. ErrNoConnection when
// none was stored.
//
// A pure database flip: whether the credential can actually perform writes is
// checked before this is called, by the handler, which can build a client and
// ask. Splitting it that way keeps the one path to this table free of network
// calls, and means disabling writes — which needs no permission at all — never
// depends on an upstream system being reachable.
func (s *Service) SetWritesEnabled(ctx context.Context, userID uuid.UUID, source string, enabled bool) error {
	rows, err := store.New(s.db).SetUserConnectionWrites(ctx, store.SetUserConnectionWritesParams{
		UserID:        userID,
		Source:        source,
		WritesEnabled: enabled,
	})
	if err != nil {
		return fmt.Errorf("connections: set writes enabled: %w", err)
	}
	if rows == 0 {
		return ErrNoConnection
	}
	return nil
}

// GmailCanSend reports whether a stored Gmail credential carries the send scope.
//
// The scope list arrives as one space-separated string, so the check splits it
// and compares each entry exactly. Scanning the entries rather than testing the
// whole string is what matters here: Google returns granted scopes in an
// unpredictable order and may include others the sign-in flow asked for.
func GmailCanSend(creds GmailCredentials) bool {
	for _, scope := range strings.Fields(creds.Scopes) {
		if scope == gmail.ScopeSend {
			return true
		}
	}
	return false
}

// GmailCanDraft reports whether a stored Gmail credential can save drafts.
func GmailCanDraft(creds GmailCredentials) bool {
	for _, scope := range strings.Fields(creds.Scopes) {
		if scope == gmail.ScopeCompose {
			return true
		}
	}
	return false
}

// MarkError records that a stored credential stopped working (e.g. a revoked
// Gmail refresh token). The row is kept so the UI can offer "reconnect" and
// the user's runs stay in user mode — an errored source drops out of the
// run's tool registry, never silently replaced by demo data. msg must be a
// safe provider message, never credentials.
func (s *Service) MarkError(ctx context.Context, userID uuid.UUID, source, msg string) error {
	err := store.New(s.db).SetUserConnectionError(ctx, store.SetUserConnectionErrorParams{
		UserID:    userID,
		Source:    source,
		LastError: &msg,
	})
	if err != nil {
		return fmt.Errorf("connections: mark connection error: %w", err)
	}
	return nil
}

// UseDemo reports the user's "Use demo workspace" toggle.
func (s *Service) UseDemo(ctx context.Context, userID uuid.UUID) (bool, error) {
	useDemo, err := store.New(s.db).GetUserDemoWorkspace(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("connections: load demo toggle: %w", err)
	}
	return useDemo, nil
}

// SetUseDemo flips the user's "Use demo workspace" toggle.
func (s *Service) SetUseDemo(ctx context.Context, userID uuid.UUID, useDemo bool) error {
	err := store.New(s.db).SetUserDemoWorkspace(ctx, store.SetUserDemoWorkspaceParams{
		ID:               userID,
		UseDemoWorkspace: useDemo,
	})
	if err != nil {
		return fmt.Errorf("connections: set demo toggle: %w", err)
	}
	return nil
}

// RefuseInternalJiraHosts turns the loopback exemption below off. The server
// sets it at startup when deployed (API_PUBLIC_URL set): there, a loopback or
// private address would let any signed-in user point the server's own HTTP
// client at its localhost ports or private network and read back the status.
// Local dev and the httptest fakes keep the exemption.
//
// ponytail: checks the URL as written; a public hostname that resolves to a
// private address still passes. A dial-time check in httpx closes that if it
// ever matters.
var RefuseInternalJiraHosts bool

// internalHost reports whether host names this machine or a private network:
// localhost, or a loopback, private, link-local or unspecified IP literal
// (net.ParseIP also reads IPv4-mapped IPv6 such as ::ffff:127.0.0.1).
func internalHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified())
}

// ValidateJiraBaseURL normalizes and vets a user-supplied Jira site URL. The
// server fetches this URL (validation at paste time, tools on every run), so
// it is an SSRF surface: HTTPS is required — every Jira Cloud site is HTTPS,
// and plain HTTP would both hand the pasted token to a cleartext host and
// invite probing internal services. Loopback hosts are exempt (local dev and
// the httptest fakes); userinfo, query, and fragment have no place in a site
// URL and are refused rather than silently dropped.
func ValidateJiraBaseURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errors.New("base_url must be your Jira site URL, e.g. https://your-site.atlassian.net")
	}
	if RefuseInternalJiraHosts && internalHost(parsed.Hostname()) {
		return "", errors.New("base_url must be your public Jira site, e.g. https://your-site.atlassian.net")
	}
	loopback := parsed.Hostname() == "localhost" || parsed.Hostname() == "::1" ||
		strings.HasPrefix(parsed.Hostname(), "127.")
	switch parsed.Scheme {
	case "https":
	case "http":
		if !loopback {
			return "", errors.New("base_url must use https — Jira Cloud sites are always https")
		}
	default:
		return "", errors.New("base_url must be your Jira site URL, e.g. https://your-site.atlassian.net")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("base_url must be a plain site URL without credentials, query, or fragment")
	}
	return trimmed, nil
}

// ModeNone is the mode of an account that has connected nothing and has not
// asked for the demo workspace: there are no sources to search, so no run can
// start.
//
// It lives here rather than beside agent.ModeDemo/ModeUser because it is a
// state of an *account*, not of a run — a run in this state never reaches
// run_started, so agent.Sources never carries it and the SSE/trace contract is
// unchanged.
const ModeNone = "none"

// Mode decides which workspace a user's runs see: agent.ModeUser once anything
// is connected, agent.ModeDemo when the demo workspace is explicitly asked for,
// and ModeNone otherwise.
//
// Zero connections used to mean demo. That made someone else's data the default
// identity of every new account: signing in was enough to search the operator's
// real mailbox and Jira. The demo workspace is now somewhere a user chooses to
// go — useDemo is set by the "Use demo workspace" toggle — and an account that
// never chooses it never touches it.
//
// User mode stays all-or-nothing: an errored connection still counts as a
// connection, so a broken credential never silently swaps real sources for demo
// data.
// demoAvailable is a parameter rather than something each caller re-derives,
// because there are five callers and a disagreement between any two of them is
// a user who can see one answer in the UI and get another from the API. In
// particular the toggle is a stored row that outlives the configuration that
// justified it: an operator who removes the demo credentials leaves every user
// who had opted in with use_demo_workspace still true. Treating that stale
// flag as demo mode would route those users — including ones with their own
// Jira connected — to a workspace that no longer exists, and the UI hides the
// toggle when there is no demo, so they could not turn it off again. So a
// toggle with nothing behind it is inert, and their own sources decide.
func Mode(connectionCount int, useDemo, demoAvailable bool) string {
	switch {
	case useDemo && demoAvailable:
		// The toggle wins over connections, unchanged from when it was
		// introduced: a user with sources connected can still ask to see the
		// demo workspace.
		return agent.ModeDemo
	case connectionCount > 0:
		return agent.ModeUser
	default:
		return ModeNone
	}
}

// RotateJiraRefreshToken stores the refresh token Atlassian issued in place of
// oldToken, which that refresh invalidated.
//
// It only ever replaces the credential it is rotating: if the stored
// connection no longer holds oldToken — the user disconnected, reconnected to
// another site, or a concurrent run rotated first — nothing is written and
// stored reports false. Writing anyway would resurrect a deleted connection or
// clobber a newer one. Losing that race is harmless: the other writer's token
// is just as valid.
func (s *Service) RotateJiraRefreshToken(ctx context.Context, userID uuid.UUID, oldToken, newToken string) (stored bool, err error) {
	q := store.New(s.db)
	row, err := q.GetUserConnection(ctx, store.GetUserConnectionParams{UserID: userID, Source: SourceJira})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("connections: load jira connection: %w", err)
	}
	var creds JiraCredentials
	if err := s.decrypt(row.CredentialsCiphertext, &creds); err != nil {
		return false, err
	}
	if creds.RefreshToken != oldToken {
		return false, nil
	}
	creds.RefreshToken = newToken
	plaintext, err := json.Marshal(creds)
	if err != nil {
		return false, fmt.Errorf("connections: marshal credentials: %w", err)
	}
	ciphertext, err := s.cipher.Encrypt(string(plaintext))
	if err != nil {
		return false, fmt.Errorf("connections: encrypt credentials: %w", err)
	}
	rows, err := q.SwapUserConnectionCredentials(ctx, store.SwapUserConnectionCredentialsParams{
		UserID:        userID,
		Source:        SourceJira,
		OldCiphertext: row.CredentialsCiphertext,
		NewCiphertext: ciphertext,
	})
	if err != nil {
		return false, fmt.Errorf("connections: store rotated jira token: %w", err)
	}
	return rows == 1, nil
}
