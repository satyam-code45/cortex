package connections

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"cortex/internal/auth"
	"cortex/internal/tools/httpx"
)

// Atlassian's OAuth 2.0 (3LO) endpoints. "Connect Jira" goes through these
// instead of asking the user for a site URL, an email and an API token.
const (
	AtlassianAuthURL  = "https://auth.atlassian.com/authorize"
	AtlassianTokenURL = "https://auth.atlassian.com/oauth/token"
	AtlassianAPIURL   = "https://api.atlassian.com"
)

// AtlassianScopes is everything Cortex asks for in one consent.
//
// write:jira-work is asked for up front, unlike Gmail's send scope, because
// Atlassian's grant is per app rather than incremental: asking again later
// would mean a second consent for no benefit. The connection still starts with
// writes off, so the scope grants nothing until the user turns writes on.
// offline_access is what makes Atlassian return a refresh token at all.
var AtlassianScopes = []string{"read:jira-work", "read:jira-user", "write:jira-work", "offline_access"}

// AtlassianOAuth is the Atlassian OAuth app Cortex is registered as.
type AtlassianOAuth struct {
	ClientID     string
	ClientSecret string
	// TokenURL and APIURL override the endpoints; tests point them at
	// httptest servers. Empty means Atlassian's.
	TokenURL string
	APIURL   string
}

// Configured reports whether this deployment has an Atlassian app at all.
func (o *AtlassianOAuth) Configured() bool {
	return o != nil && o.ClientID != "" && o.ClientSecret != ""
}

func (o *AtlassianOAuth) apiURL() string {
	if o.APIURL != "" {
		return o.APIURL
	}
	return AtlassianAPIURL
}

// JiraAPIBase is the gateway root a connection's Jira requests go to.
func (o *AtlassianOAuth) JiraAPIBase(cloudID string) string {
	return o.apiURL() + "/ex/jira/" + url.PathEscape(cloudID)
}

// Exchange swaps an authorization code for tokens. A response without a
// refresh token is an error: an hour-long access token is not a connection.
func (o *AtlassianOAuth) Exchange(ctx context.Context, code, redirectURI string) (*auth.TokenResponse, error) {
	token, err := o.post(ctx, map[string]string{
		"grant_type":    "authorization_code",
		"client_id":     o.ClientID,
		"client_secret": o.ClientSecret,
		"code":          code,
		"redirect_uri":  redirectURI,
	})
	if err != nil {
		return nil, err
	}
	if token.RefreshToken == "" {
		return nil, auth.ErrNoRefreshToken
	}
	return token, nil
}

// Refresh trades a refresh token for a new access token. Atlassian rotates
// refresh tokens: the response carries a new one and the old one stops working
// (after a short grace period), so the caller must store it.
func (o *AtlassianOAuth) Refresh(ctx context.Context, refreshToken string) (*auth.TokenResponse, error) {
	return o.post(ctx, map[string]string{
		"grant_type":    "refresh_token",
		"client_id":     o.ClientID,
		"client_secret": o.ClientSecret,
		"refresh_token": refreshToken,
	})
}

func (o *AtlassianOAuth) post(ctx context.Context, body map[string]string) (*auth.TokenResponse, error) {
	endpoint := o.TokenURL
	if endpoint == "" {
		endpoint = AtlassianTokenURL
	}
	base, path, err := auth.SplitEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	client, err := httpx.New(httpx.Config{
		Name:          "atlassian-oauth",
		BaseURL:       base,
		MinInterval:   -1,
		MaxRetries:    2,
		MaxRetryDelay: 2 * time.Second,
		ParseError:    auth.ParseOAuthError,
	})
	if err != nil {
		return nil, err
	}
	var token auth.TokenResponse
	if err := client.Do(ctx, httpx.Request{Method: http.MethodPost, Path: path, Body: body}, &token); err != nil {
		return nil, err
	}
	if token.AccessToken == "" {
		return nil, errors.New("atlassian: token endpoint returned no access token")
	}
	return &token, nil
}

// JiraSite is one Jira site an access token was granted on.
type JiraSite struct {
	CloudID string
	URL     string
	Name    string
}

// ErrNoJiraSite means the consent finished but granted no Jira site, which
// happens when the account has no Jira, or the user picked a Confluence-only
// site on the consent screen.
var ErrNoJiraSite = errors.New("atlassian: the consent granted access to no Jira site")

// JiraSite finds the site the user granted on the consent screen.
//
// ponytail: takes the first site carrying Jira scopes. Atlassian's consent
// screen grants one site per consent, but accessible-resources also lists
// sites from earlier grants, so a user who connected site A and then site B
// may get A. Add a site picker when someone actually has two.
func (o *AtlassianOAuth) JiraSite(ctx context.Context, accessToken string) (JiraSite, error) {
	client, err := httpx.New(httpx.Config{
		Name:        "atlassian",
		BaseURL:     o.apiURL(),
		MinInterval: -1,
		MaxRetries:  2,
		Authorize: func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+accessToken)
			return nil
		},
	})
	if err != nil {
		return JiraSite{}, err
	}
	var resources []struct {
		ID     string   `json:"id"`
		URL    string   `json:"url"`
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := client.Do(ctx, httpx.Request{Path: "/oauth/token/accessible-resources"}, &resources); err != nil {
		return JiraSite{}, fmt.Errorf("atlassian: list accessible sites: %w", err)
	}
	for _, r := range resources {
		if r.ID != "" && slices.Contains(r.Scopes, "read:jira-work") {
			return JiraSite{CloudID: r.ID, URL: r.URL, Name: r.Name}, nil
		}
	}
	return JiraSite{}, ErrNoJiraSite
}

// atlassianTokens hands a run's Jira client a current access token, refreshing
// through the stored refresh token and saving each rotated one.
//
// Safe for concurrent use: the agent runs tool calls in parallel, and two
// refreshes racing on one refresh token would waste a rotation.
type atlassianTokens struct {
	oauth   *AtlassianOAuth
	service *Service
	userID  uuid.UUID
	logger  *slog.Logger

	mu      sync.Mutex
	refresh string
	access  string
	expiry  time.Time
}

// AccessToken returns a token good for at least another minute.
func (t *atlassianTokens) AccessToken(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.access != "" && time.Until(t.expiry) > time.Minute {
		return t.access, nil
	}
	token, err := t.oauth.Refresh(ctx, t.refresh)
	if err != nil {
		return "", err
	}
	t.access = token.AccessToken
	t.expiry = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	if token.RefreshToken != "" && token.RefreshToken != t.refresh {
		old := t.refresh
		t.refresh = token.RefreshToken
		// Not saving is not fatal to this run, which holds a working token, but
		// it is fatal to the connection once the old token's grace period runs
		// out — so it is logged loudly rather than swallowed.
		if _, err := t.service.RotateJiraRefreshToken(ctx, t.userID, old, token.RefreshToken); err != nil {
			t.logger.Error("connections: rotated jira refresh token was not saved; "+
				"the connection will need reconnecting if this keeps failing",
				"user_id", t.userID, "error", err)
		}
	}
	return t.access, nil
}
