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

// Atlassian OAuth 2.0 (3LO) endpoints for "Connect Jira".
const (
	AtlassianAuthURL  = "https://auth.atlassian.com/authorize"
	AtlassianTokenURL = "https://auth.atlassian.com/oauth/token"
	AtlassianAPIURL   = "https://api.atlassian.com"
)

// AtlassianScopes is everything Crossread asks for in one consent. Atlassian
// grants are per app, not incremental, so write:jira-work is requested up
// front; writes still start off. offline_access yields the refresh token.
var AtlassianScopes = []string{"read:jira-work", "read:jira-user", "write:jira-work", "offline_access"}

// AtlassianOAuth is the Atlassian OAuth app Crossread is registered as.
type AtlassianOAuth struct {
	ClientID     string
	ClientSecret string
	// TokenURL and APIURL override the endpoints for tests. Empty means Atlassian's.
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
// refresh tokens, so the caller must store the new one.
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

// ErrNoJiraSite means the consent granted no Jira site (no Jira on the account,
// or a Confluence-only site was picked).
var ErrNoJiraSite = errors.New("atlassian: the consent granted access to no Jira site")

// JiraSite finds the site the user granted on the consent screen.
//
// ponytail: takes the first Jira site; accessible-resources also lists earlier
// grants, so a user with two sites may get the wrong one. Add a site picker then.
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
// and saving each rotated refresh token. Safe for concurrent use, so parallel
// tool calls don't race on one rotation.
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
		// Not fatal for this run, but the connection dies once the old token's
		// grace period ends, so log loudly.
		if _, err := t.service.RotateJiraRefreshToken(ctx, t.userID, old, token.RefreshToken); err != nil {
			t.logger.Error("connections: rotated jira refresh token was not saved; "+
				"the connection will need reconnecting if this keeps failing",
				"user_id", t.userID, "error", err)
		}
	}
	return t.access, nil
}
