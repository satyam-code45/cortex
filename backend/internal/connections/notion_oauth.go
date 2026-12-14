package connections

import (
	"context"
	"errors"
	"net/http"
	"time"

	"cortex/internal/auth"
	"cortex/internal/tools/httpx"
	"cortex/internal/tools/notion"
)

// Notion OAuth endpoints for a public integration ("Connect Notion"); the
// consent screen lets the user pick pages to share.
const (
	NotionAuthURL  = "https://api.notion.com/v1/oauth/authorize"
	NotionTokenURL = "https://api.notion.com/v1/oauth/token"
)

// NotionOAuth is the public Notion integration Crossread is registered as.
type NotionOAuth struct {
	ClientID     string
	ClientSecret string
	// TokenURL overrides the endpoint; tests point it at an httptest server.
	TokenURL string
}

// Configured reports whether this deployment has a public integration at all.
func (o *NotionOAuth) Configured() bool {
	return o != nil && o.ClientID != "" && o.ClientSecret != ""
}

// NotionGrant is what a finished Notion consent returns.
type NotionGrant struct {
	AccessToken   string `json:"access_token"`
	RefreshToken  string `json:"refresh_token"`
	WorkspaceName string `json:"workspace_name"`
	BotID         string `json:"bot_id"`
}

// Exchange swaps an authorization code for the integration's token. Notion
// uses Basic auth for client credentials and a JSON body.
func (o *NotionOAuth) Exchange(ctx context.Context, code, redirectURI string) (*NotionGrant, error) {
	endpoint := o.TokenURL
	if endpoint == "" {
		endpoint = NotionTokenURL
	}
	base, path, err := auth.SplitEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	id, secret := o.ClientID, o.ClientSecret
	client, err := httpx.New(httpx.Config{
		Name:          "notion-oauth",
		BaseURL:       base,
		MinInterval:   -1,
		MaxRetries:    2,
		MaxRetryDelay: 2 * time.Second,
		Headers:       map[string]string{"Notion-Version": notion.APIVersion},
		Authorize: func(_ context.Context, req *http.Request) error {
			req.SetBasicAuth(id, secret)
			return nil
		},
		ParseError: auth.ParseOAuthError,
	})
	if err != nil {
		return nil, err
	}
	var grant NotionGrant
	err = client.Do(ctx, httpx.Request{Method: http.MethodPost, Path: path, Body: map[string]string{
		"grant_type":   "authorization_code",
		"code":         code,
		"redirect_uri": redirectURI,
	}}, &grant)
	if err != nil {
		return nil, err
	}
	if grant.AccessToken == "" {
		return nil, errors.New("notion: token endpoint returned no access token")
	}
	return &grant, nil
}
