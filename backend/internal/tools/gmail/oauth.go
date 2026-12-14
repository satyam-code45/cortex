package gmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cortex/internal/auth"
	"cortex/internal/tools/httpx"
)

// Gmail OAuth specifics; generic PKCE/state/exchange code lives in internal/auth.
// PKCE matters because any local process can race for the loopback redirect port.
// The cached refresh token never expires: keep it 0600, gitignored, out of logs.

const (
	// ScopeReadonly lets the agent tools read mail.
	ScopeReadonly = "https://www.googleapis.com/auth/gmail.readonly"
	// ScopeInsert lets the seeder place fixture messages. Unused on the agent path.
	ScopeInsert = "https://www.googleapis.com/auth/gmail.insert"
	// ScopeSend lets Crossread send mail. Requested only when the user enables
	// writes, so a read-only connection holds no token that can send.
	// Google treats it as restricted: a published app needs review.
	ScopeSend = "https://www.googleapis.com/auth/gmail.send"
	// ScopeCompose lets Crossread save drafts. Requested alongside ScopeSend.
	ScopeCompose = "https://www.googleapis.com/auth/gmail.compose"
	// ScopeLabels lets the seeder create the fixture label (EnsureLabel 403s without it).
	ScopeLabels = "https://www.googleapis.com/auth/gmail.labels"

	// DefaultTokenPath is the token cache, relative to the repository root.
	DefaultTokenPath = ".gmail-token.json"

	// tokenFileMode keeps the cached refresh token owner-only.
	tokenFileMode = 0o600

	// refreshSkew treats a token as expired early, covering clock skew and the round trip.
	refreshSkew = 60 * time.Second
)

// Credentials is the OAuth client from the downloaded Google credential file.
type Credentials struct {
	ClientID     string
	ClientSecret string
	AuthURI      string
	TokenURI     string
}

// credentialsFile is the shape Google Cloud hands out. A Desktop client puts
// everything under "installed"; a Web client uses "web".
type credentialsFile struct {
	Installed *credentialsBody `json:"installed"`
	Web       *credentialsBody `json:"web"`
}

type credentialsBody struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURI      string `json:"auth_uri"`
	TokenURI     string `json:"token_uri"`
}

// LoadCredentials reads an OAuth client credential file from disk.
func LoadCredentials(path string) (*Credentials, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("gmail: read credentials %s: %w", path, err)
	}
	var file credentialsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("gmail: parse credentials %s: %w", path, err)
	}
	body := file.Installed
	if body == nil {
		body = file.Web
	}
	if body == nil {
		return nil, fmt.Errorf("gmail: %s has neither an \"installed\" nor a \"web\" client; "+
			"download the OAuth *Desktop* client JSON from Google Cloud", path)
	}
	if body.ClientID == "" || body.ClientSecret == "" {
		return nil, fmt.Errorf("gmail: %s is missing client_id or client_secret", path)
	}

	creds := &Credentials{
		ClientID:     body.ClientID,
		ClientSecret: body.ClientSecret,
		AuthURI:      body.AuthURI,
		TokenURI:     body.TokenURI,
	}
	if creds.AuthURI == "" {
		creds.AuthURI = "https://accounts.google.com/o/oauth2/auth"
	}
	if creds.TokenURI == "" {
		creds.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return creds, nil
}

// Token is the cached OAuth token. RefreshToken is the durable part; the
// access token is cached only to save a refresh after restart.
type Token struct {
	RefreshToken string    `json:"refresh_token"`
	AccessToken  string    `json:"access_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scope        string    `json:"scope,omitempty"`
}

func (t *Token) valid() bool {
	return t.AccessToken != "" && time.Now().Add(refreshSkew).Before(t.Expiry)
}

// LoadToken reads the cached token file, falling back to fallbackJSON when the
// file is missing, unreadable or invalid. The fallback serves hosts with an
// ephemeral filesystem, where the token comes from the environment.
func LoadToken(path string, fallbackJSON string) (*Token, error) {
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		token, parseErr := parseToken(raw, path)
		if parseErr == nil || fallbackJSON == "" {
			return token, parseErr
		}
		// A corrupt file (e.g. a truncated secret upload) falls back too.
		slog.Warn("gmail: cached token unusable, using GMAIL_TOKEN_JSON instead",
			"path", path, "error", parseErr)
		return parseToken([]byte(fallbackJSON), "GMAIL_TOKEN_JSON")

	case fallbackJSON != "":
		// Any read failure falls back. A missing file is normal on those hosts;
		// anything else means a misconfigured path, so warn.
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("gmail: cached token unreadable, using GMAIL_TOKEN_JSON instead",
				"path", path, "error", err)
		}
		return parseToken([]byte(fallbackJSON), "GMAIL_TOKEN_JSON")

	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("gmail: no cached token at %s and GMAIL_TOKEN_JSON is unset — "+
			"run `make gmail-auth` once to authorize, or set GMAIL_TOKEN_JSON on a host without a "+
			"persistent filesystem: %w", path, err)
	default:
		return nil, fmt.Errorf("gmail: read token %s and GMAIL_TOKEN_JSON is unset: %w", path, err)
	}
}

// parseToken decodes token JSON; source names the file or env var for errors.
func parseToken(raw []byte, source string) (*Token, error) {
	var token Token
	if err := json.Unmarshal(raw, &token); err != nil {
		return nil, fmt.Errorf("gmail: parse token %s: %w", source, err)
	}
	if token.RefreshToken == "" {
		return nil, fmt.Errorf("gmail: %s holds no refresh token — re-run `make gmail-auth` and use the token it writes", source)
	}
	return &token, nil
}

// SaveToken writes the token owner-only via a temp file and rename: the mode
// is never inherited from a looser existing file, and a crash mid-write
// cannot truncate the only copy.
func SaveToken(path string, token *Token) error {
	encoded, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return fmt.Errorf("gmail: encode token: %w", err)
	}
	encoded = append(encoded, '\n')

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("gmail: create token directory: %w", err)
		}
	}

	temp, err := os.CreateTemp(dir, ".gmail-token-*.tmp")
	if err != nil {
		return fmt.Errorf("gmail: create temporary token file: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName) //nolint:errcheck // no-op once the rename succeeds

	// Chmod ignores umask, so this guarantees 0600.
	if err := temp.Chmod(tokenFileMode); err != nil {
		temp.Close() //nolint:errcheck // already failing
		return fmt.Errorf("gmail: secure temporary token file: %w", err)
	}
	if _, err := temp.Write(encoded); err != nil {
		temp.Close() //nolint:errcheck // already failing
		return fmt.Errorf("gmail: write token: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("gmail: close temporary token file: %w", err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return fmt.Errorf("gmail: install token %s: %w", path, err)
	}
	return nil
}

// PKCE is one authorization attempt's proof key.
type PKCE = auth.PKCE

// NewPKCE generates a code verifier and its S256 challenge.
func NewPKCE() (*PKCE, error) { return auth.NewPKCE() }

// RandomState generates an anti-forgery state value.
func RandomState() (string, error) { return auth.RandomState() }

// AuthCodeURL builds the consent URL the operator opens in a browser.
func (c *Credentials) AuthCodeURL(redirectURI, state string, pkce *PKCE, scopes []string) string {
	client := auth.Client{ID: c.ClientID, Secret: c.ClientSecret, AuthURL: c.AuthURI, TokenURL: c.TokenURI}
	return client.AuthCodeURL(auth.AuthCodeParams{
		RedirectURI: redirectURI,
		State:       state,
		PKCE:        pkce,
		Scopes:      scopes,
		// offline makes Google return a refresh token; consent forces it to be
		// re-issued on repeat authorizations. Sign-in passes neither.
		Extra: url.Values{"access_type": {"offline"}, "prompt": {"consent"}},
	})
}

// TokenSource hands out access tokens, refreshing and re-persisting as needed.
// Safe for concurrent use; the lock stops parallel tool calls each refreshing.
type TokenSource struct {
	creds     *Credentials
	tokenPath string
	http      *httpx.Client
	logger    *slog.Logger
	// tokenEndpointPath is the token endpoint's path, e.g. "/token".
	tokenEndpointPath string

	mu    sync.Mutex
	token *Token
}

// TokenSourceConfig configures a TokenSource.
type TokenSourceConfig struct {
	Credentials *Credentials
	// Token is the currently cached token.
	Token *Token
	// TokenPath is where refreshed tokens are written. Empty disables persistence.
	TokenPath string
	// HTTPClient is optional.
	HTTPClient *http.Client
	// TokenURL overrides the credentials' token endpoint, for tests.
	TokenURL string
	// Logger receives token-persistence warnings.
	Logger *slog.Logger
}

// NewTokenSource builds a TokenSource.
func NewTokenSource(cfg TokenSourceConfig) (*TokenSource, error) {
	if cfg.Credentials == nil {
		return nil, errors.New("gmail: Credentials are required")
	}
	if cfg.Token == nil || cfg.Token.RefreshToken == "" {
		return nil, errors.New("gmail: a token with a refresh token is required")
	}

	endpoint := cfg.TokenURL
	if endpoint == "" {
		endpoint = cfg.Credentials.TokenURI
	}
	base, path, err := splitEndpoint(endpoint)
	if err != nil {
		return nil, err
	}

	transport, err := httpx.New(httpx.Config{
		Name:       "gmail-oauth",
		BaseURL:    base,
		HTTPClient: cfg.HTTPClient,
		// The token endpoint is not rate-limited.
		MinInterval: -1,
		// Tighter than defaults: a refresh runs inside a Gmail request inside a
		// per-tool deadline, so long backoff here would eat the whole budget.
		MaxRetries:    2,
		MaxRetryDelay: 2 * time.Second,
		ParseError:    parseOAuthError,
	})
	if err != nil {
		return nil, err
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &TokenSource{
		creds:             cfg.Credentials,
		tokenPath:         cfg.TokenPath,
		http:              transport,
		logger:            logger,
		tokenEndpointPath: path,
		token:             cfg.Token,
	}, nil
}

// AccessToken returns a currently-valid access token, refreshing if needed.
func (s *TokenSource) AccessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.token.valid() {
		return s.token.AccessToken, nil
	}
	if err := s.refreshLocked(ctx); err != nil {
		return "", err
	}
	return s.token.AccessToken, nil
}

// refreshLocked exchanges the refresh token for a new access token. The caller
// holds s.mu.
func (s *TokenSource) refreshLocked(ctx context.Context) error {
	form := url.Values{}
	form.Set("client_id", s.creds.ClientID)
	form.Set("client_secret", s.creds.ClientSecret)
	form.Set("refresh_token", s.token.RefreshToken)
	form.Set("grant_type", "refresh_token")

	response, err := auth.PostTokenForm(ctx, s.http, s.tokenEndpointPath, form)
	if err != nil {
		return err
	}

	s.token.AccessToken = response.AccessToken
	s.token.TokenType = response.TokenType
	s.token.Expiry = time.Now().Add(time.Duration(response.ExpiresIn) * time.Second)
	if response.Scope != "" {
		s.token.Scope = response.Scope
	}
	// Google usually omits the refresh token on refresh; keep the stored one.
	if response.RefreshToken != "" {
		s.token.RefreshToken = response.RefreshToken
	}

	if s.tokenPath != "" {
		if err := SaveToken(s.tokenPath, s.token); err != nil {
			// Persisting is only a cache; the in-memory token works, so warn, don't fail.
			s.logger.Warn("gmail: refreshed token could not be persisted; "+
				"it is valid in memory but will be re-fetched after a restart",
				"path", s.tokenPath, "error", err)
		}
	}
	return nil
}

// ExchangeCode swaps an authorization code for a token. Used once, by
// cmd/gmail-auth.
func ExchangeCode(
	ctx context.Context,
	creds *Credentials,
	code, redirectURI string,
	pkce *PKCE,
	httpClient *http.Client,
) (*Token, error) {
	client := auth.Client{ID: creds.ClientID, Secret: creds.ClientSecret, AuthURL: creds.AuthURI, TokenURL: creds.TokenURI}
	token, err := client.ExchangeCode(ctx, code, redirectURI, pkce, auth.ExchangeOptions{
		HTTPClient: httpClient,
		// The whole point of this flow is the refresh token.
		RequireRefreshToken: true,
	})
	if errors.Is(err, auth.ErrNoRefreshToken) {
		return nil, errors.New("gmail: Google returned no refresh token; " +
			"revoke Crossread's access at https://myaccount.google.com/permissions and authorize again")
	}
	if err != nil {
		return nil, err
	}
	return &Token{
		RefreshToken: token.RefreshToken,
		AccessToken:  token.AccessToken,
		TokenType:    token.TokenType,
		Expiry:       token.Expiry,
		Scope:        token.Scope,
	}, nil
}

// OAuthError is a failure from Google's token endpoint.
type OAuthError = auth.OAuthError

// parseOAuthError extracts Google's OAuth error shape.
func parseOAuthError(status int, raw []byte) error { return auth.ParseOAuthError(status, raw) }

// splitEndpoint splits a URL into the origin and path httpx.Client wants.
func splitEndpoint(endpoint string) (base, path string, err error) {
	return auth.SplitEndpoint(endpoint)
}
