// Package connections stores per-user source credentials (Jira, Notion,
// Gmail), encrypted like LLM keys, and builds each run's tool registry from
// them: either the demo workspace or only the user's sources, never a mix.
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

// ErrUnusableCredentials means stored credentials cannot be decrypted
// (rotated secret or corrupt blob). The user must reconnect.
var ErrUnusableCredentials = errors.New("connections: stored credentials are unusable")

// JiraCredentials is the plaintext shape encrypted for a jira connection.
// A pasted API token fills Email and APIToken; an OAuth connection fills
// CloudID and RefreshToken and goes through Atlassian's gateway. BaseURL is
// the site either way.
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
// Token is a pasted secret or an OAuth access token; RefreshToken is kept in
// case Notion starts expiring tokens.
type NotionCredentials struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// GmailCredentials is the plaintext shape encrypted for a gmail connection.
type GmailCredentials struct {
	RefreshToken string `json:"refresh_token"`
	// Scopes is the space-separated scope list Google granted. It is the only way
	// to tell whether a token can send mail; empty (older connections) means no.
	Scopes string `json:"scopes,omitempty"`
}

// Info is what the API may show about a connection: identity and status, never
// credentials. Identity holds display facts only.
type Info struct {
	Source    string
	Status    string // "active" | "error"
	LastError string // safe message, set only when Status == "error"
	Identity  json.RawMessage
	UpdatedAt time.Time
	// WritesEnabled reports whether this connection may propose writes. False by
	// default.
	WritesEnabled bool
}

// Service is the only path to the user_connections table and the only user of
// the cipher.
type Service struct {
	db          store.DBTX
	cipher      *keys.Cipher
	demoSources []string
}

// NewService builds a Service. demoSources names the demo sources this
// deployment offers, empty when it has none.
func NewService(db store.DBTX, cipher *keys.Cipher, demoSources ...string) *Service {
	return &Service{db: db, cipher: cipher, demoSources: demoSources}
}

// DemoAvailable reports whether this deployment has a demo workspace to offer.
func (s *Service) DemoAvailable() bool { return len(s.demoSources) > 0 }

// DemoSources names the demo sources on offer, empty without a demo workspace.
func (s *Service) DemoSources() []string { return s.demoSources }

// HasSources reports whether this user's runs would have anything to search.
// The chat handler calls it before creating a run row.
func (s *Service) HasSources(ctx context.Context, userID uuid.UUID) (bool, error) {
	infos, err := s.List(ctx, userID)
	if err != nil {
		return false, err
	}
	useDemo, err := s.UseDemo(ctx, userID)
	if err != nil {
		return false, err
	}
	// Mode already handles a toggle with no demo behind it.
	return Mode(len(infos), useDemo, s.DemoAvailable()) != ModeNone, nil
}

// Save encrypts and stores a user's credentials for one source, replacing any
// existing connection and clearing error state. The caller validates them first.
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
// (a pointer to the source's *Credentials struct). Plaintext lives only for one
// request or run.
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

// List reports every connection a user has, identity and status only.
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
// none was stored. DB-only: the handler checks the credential can write first.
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
// Granted scopes come in any order, so entries are compared individually.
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

// MarkError records that a stored credential stopped working. The row stays so
// the UI can offer "reconnect"; the source drops out of runs. msg must never
// contain credentials.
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

// RefuseInternalJiraHosts disables the loopback exemption; set when deployed
// (API_PUBLIC_URL set) to stop SSRF into localhost or private networks.
//
// ponytail: checks the URL as written; a public name resolving to a private
// address still passes. Add a dial-time check in httpx if it matters.
var RefuseInternalJiraHosts bool

// internalHost reports whether host is localhost or a loopback, private,
// link-local or unspecified IP literal (including IPv4-mapped IPv6).
func internalHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified())
}

// ValidateJiraBaseURL normalizes and vets a user-supplied Jira site URL, an
// SSRF surface. HTTPS is required (loopback exempt for dev and tests);
// userinfo, query and fragment are refused.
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

// ModeNone is an account with no connections and no demo requested: no run can
// start. An account state, never carried by agent.Sources.
const ModeNone = "none"

// Mode decides which workspace a user's runs see: agent.ModeUser once anything
// is connected (errored connections count), agent.ModeDemo when the demo is
// explicitly requested and available, ModeNone otherwise. A stale toggle with
// no demo behind it is ignored.
func Mode(connectionCount int, useDemo, demoAvailable bool) string {
	switch {
	case useDemo && demoAvailable:
		// The toggle wins over connections.
		return agent.ModeDemo
	case connectionCount > 0:
		return agent.ModeUser
	default:
		return ModeNone
	}
}

// RotateJiraRefreshToken stores the refresh token Atlassian issued in place of
// oldToken. If the row no longer holds oldToken (disconnected, reconnected, or
// rotated by another run) nothing is written and stored is false.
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
