package connections

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"cortex/internal/agent"
	"cortex/internal/auth"
	"cortex/internal/tools"
	"cortex/internal/tools/gmail"
	"cortex/internal/tools/jira"
	"cortex/internal/tools/notion"
)

// ErrNoSourcesConnected means the run owner has nothing to search: no
// connections and no demo workspace in use. Unlike agent.ErrNoUsableSources
// (sources exist but are broken), the run never starts; the chat handler
// returns 409. It wraps agent.ErrNoSources so a run that reaches the loop
// anyway fails permanently instead of retrying.
var ErrNoSourcesConnected = fmt.Errorf("connections: no sources connected: %w", agent.ErrNoSources)

// RegistryBuilderConfig configures a RegistryBuilder.
type RegistryBuilderConfig struct {
	// Service reads and marks the user's stored connections.
	Service *Service
	// Demo is the demo-workspace registry, returned as-is (shared pacing state)
	// in demo mode.
	Demo *tools.Registry

	// GoogleClientID and GoogleClientSecret are the sign-in Web OAuth client that
	// per-user Gmail refresh tokens refresh through.
	GoogleClientID     string
	GoogleClientSecret string

	// Atlassian is the OAuth app "Connect Jira" connections refresh through. Nil
	// means such connections are marked errored.
	Atlassian *AtlassianOAuth

	// GoogleTokenURL, NotionBaseURL and GmailBaseURL override provider endpoints
	// for tests.
	GoogleTokenURL string
	NotionBaseURL  string
	GmailBaseURL   string

	// GmailSendAllowedDomains restricts who a proposed email may be addressed to
	// (empty means any), enforced at proposal time.
	GmailSendAllowedDomains []string

	Logger *slog.Logger
}

// RegistryBuilder builds each run's tool registry from the owner's source
// connections: decrypt, construct clients, discard.
type RegistryBuilder struct {
	cfg RegistryBuilderConfig
}

// NewRegistryBuilder validates the configuration and builds a RegistryBuilder.
func NewRegistryBuilder(cfg RegistryBuilderConfig) (*RegistryBuilder, error) {
	if cfg.Service == nil {
		return nil, errors.New("connections: Service is required")
	}
	// A nil demo registry is legal: no demo workspace, so demo mode is unreachable.
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &RegistryBuilder{cfg: cfg}, nil
}

// ForUser resolves one run's tool registry. Demo mode is all-or-nothing: the
// demo registry, or ONLY the user's connected sources (no knowledge base).
//
// A permanently broken connection is marked status=error and dropped, never
// replaced with demo data. Transient failures return a plain error so River
// retries. If every connection is errored, the error wraps
// agent.ErrNoUsableSources and the empty registry is returned with it.
func (b *RegistryBuilder) ForUser(ctx context.Context, userID uuid.UUID) (*tools.Registry, agent.Sources, error) {
	infos, err := b.cfg.Service.List(ctx, userID)
	if err != nil {
		return nil, agent.Sources{}, err
	}
	useDemo, err := b.cfg.Service.UseDemo(ctx, userID)
	if err != nil {
		return nil, agent.Sources{}, err
	}
	// A nil demo registry means this deployment has no demo workspace.
	switch Mode(len(infos), useDemo, b.cfg.Demo != nil) {
	case agent.ModeDemo:
		return b.cfg.Demo, agent.Sources{Mode: agent.ModeDemo}, nil
	case ModeNone:
		// Not a failure: the caller returns 409 and creates no run row.
		return nil, agent.Sources{}, ErrNoSourcesConnected
	}

	var toolset []tools.Tool
	connected := make([]string, 0, len(infos))
	for _, info := range infos {
		if info.Status == "error" {
			// Already marked; stays out until reconnected.
			continue
		}
		clients, err := b.buildSource(ctx, userID, info)
		if err != nil {
			return nil, agent.Sources{}, err
		}
		if clients == nil {
			// Permanently broken: marked status=error and dropped.
			continue
		}
		toolset = append(toolset, clients.tools()...)
		connected = append(connected, info.Source)
	}

	// ListUserConnections orders by source, so connected is already sorted.
	sources := agent.Sources{Mode: agent.ModeUser, Connected: connected}
	registry, err := tools.NewRegistry(toolset...)
	if err != nil {
		return nil, agent.Sources{}, err
	}
	if len(connected) == 0 {
		return registry, sources, fmt.Errorf("%w: every connection for user %s is errored", agent.ErrNoUsableSources, userID)
	}
	return registry, sources, nil
}

// buildSource decrypts one connection and constructs its clients. Runs and
// the write job share it so a write uses exactly the client its proposal was
// validated against. nil, nil means the connection was marked broken and dropped.
func (b *RegistryBuilder) buildSource(ctx context.Context, userID uuid.UUID, info Info) (*sourceClients, error) {
	source := info.Source
	built := &sourceClients{
		source:         source,
		writesEnabled:  info.WritesEnabled,
		allowedDomains: b.cfg.GmailSendAllowedDomains,
	}

	switch source {
	case SourceJira:
		var creds JiraCredentials
		if err := b.load(ctx, userID, source, &creds); err != nil {
			return b.handleLoadError(ctx, userID, source, err)
		}
		client, tokens, err := b.jiraClient(userID, creds)
		if err != nil {
			return b.drop(ctx, userID, source, err.Error())
		}
		if tokens != nil {
			// Eager refresh: find a revoked grant while the connection can be marked.
			if _, err := tokens.AccessToken(ctx); err != nil {
				var oauthErr *auth.OAuthError
				if errors.As(err, &oauthErr) && oauthErr.Permanent() {
					return b.drop(ctx, userID, source, "Jira access was revoked or expired — reconnect Jira ("+oauthErr.Error()+")")
				}
				return nil, err
			}
		}
		built.jira = client
		return built, nil

	case SourceNotion:
		var creds NotionCredentials
		if err := b.load(ctx, userID, source, &creds); err != nil {
			return b.handleLoadError(ctx, userID, source, err)
		}
		client, err := notion.NewClient(notion.Config{
			Token:   creds.Token,
			BaseURL: b.cfg.NotionBaseURL,
			Logger:  b.cfg.Logger,
		})
		if err != nil {
			return b.drop(ctx, userID, source, err.Error())
		}
		built.notion = client
		return built, nil

	case SourceGmail:
		var creds GmailCredentials
		if err := b.load(ctx, userID, source, &creds); err != nil {
			return b.handleLoadError(ctx, userID, source, err)
		}
		tokenSource, err := gmail.NewTokenSource(gmail.TokenSourceConfig{
			Credentials: b.googleCredentials(),
			Token:       &gmail.Token{RefreshToken: creds.RefreshToken},
			// No write-back: Google rotates refresh tokens only on re-consent.
			Logger: b.cfg.Logger,
		})
		if err != nil {
			return b.drop(ctx, userID, source, err.Error())
		}
		// Eager refresh: a revoked token surfaces here rather than mid-run, and the
		// access token is cached for the run.
		if _, err := tokenSource.AccessToken(ctx); err != nil {
			var oauthErr *auth.OAuthError
			if errors.As(err, &oauthErr) && oauthErr.Permanent() {
				// The OAuth error carries Google's code and description, never the token.
				return b.drop(ctx, userID, source, oauthErr.Error())
			}
			// Transient (network, 5xx): don't mark, so the user isn't told to reconnect.
			return nil, err
		}
		client, err := gmail.NewClient(gmail.Config{
			TokenSource: tokenSource,
			// The user's own mailbox: no scope pin.
			AllowUnscoped: true,
			BaseURL:       b.cfg.GmailBaseURL,
			Logger:        b.cfg.Logger,
		})
		if err != nil {
			return b.drop(ctx, userID, source, err.Error())
		}
		built.gmail = client
		// Display-only sender address, saved by the connect callback.
		built.gmailSender = identityEmail(info.Identity)
		built.gmailCanDraft = GmailCanDraft(creds)
		// Writes need the send scope on the token. Older readonly tokens keep writes
		// off until the user re-consents.
		if built.writesEnabled && !GmailCanSend(creds) {
			b.cfg.Logger.Warn("gmail writes are enabled but the stored token has no send scope; "+
				"the write tool is not registered", "user_id", userID)
			built.writesEnabled = false
		}
		return built, nil

	default:
		return b.drop(ctx, userID, source, fmt.Sprintf("unknown source %q", source))
	}
}

// jiraClient builds the client for a stored Jira credential: basic auth for a
// pasted API token, gateway plus refreshing bearer for OAuth (tokens nil for the
// former). Shared by runs and the write-readiness check.
func (b *RegistryBuilder) jiraClient(userID uuid.UUID, creds JiraCredentials) (*jira.Client, *atlassianTokens, error) {
	if !creds.OAuth() {
		// Re-vetted here too, so a stored URL can't reach an internal host.
		baseURL, err := ValidateJiraBaseURL(creds.BaseURL)
		if err != nil {
			return nil, nil, err
		}
		client, err := jira.NewClient(jira.Config{
			BaseURL:  baseURL,
			Email:    creds.Email,
			APIToken: creds.APIToken,
			// The user's own site: no project pin.
			AllowUnscoped: true,
			Logger:        b.cfg.Logger,
		})
		return client, nil, err
	}
	if !b.cfg.Atlassian.Configured() {
		return nil, nil, errors.New("this server no longer has its Atlassian app configured — connect Jira with an API token instead")
	}
	if creds.CloudID == "" {
		return nil, nil, errors.New("stored Jira connection has no site — reconnect Jira")
	}
	tokens := &atlassianTokens{
		oauth:   b.cfg.Atlassian,
		service: b.cfg.Service,
		userID:  userID,
		logger:  b.cfg.Logger,
		refresh: creds.RefreshToken,
	}
	// Fixed Atlassian gateway, nothing to vet; the site URL only feeds browse links.
	client, err := jira.NewClient(jira.Config{
		BaseURL:       b.cfg.Atlassian.JiraAPIBase(creds.CloudID),
		SiteURL:       creds.BaseURL,
		AccessToken:   tokens.AccessToken,
		AllowUnscoped: true,
		Logger:        b.cfg.Logger,
	})
	if err != nil {
		return nil, nil, err
	}
	return client, tokens, nil
}

func (b *RegistryBuilder) load(ctx context.Context, userID uuid.UUID, source string, creds any) error {
	return b.cfg.Service.Load(ctx, userID, source, creds)
}

// handleLoadError classifies a load failure: undecryptable is permanent (mark
// and drop), deleted meanwhile is a race (drop), anything else is transient.
func (b *RegistryBuilder) handleLoadError(ctx context.Context, userID uuid.UUID, source string, err error) (*sourceClients, error) {
	if errors.Is(err, ErrUnusableCredentials) {
		return b.drop(ctx, userID, source, "stored credentials could not be decrypted — reconnect the source")
	}
	if errors.Is(err, ErrNoConnection) {
		// Deleted between List and Load; nothing to mark.
		return nil, nil
	}
	return nil, err
}

// drop marks a connection permanently broken and removes it from this run.
// msg must be safe to store: never credentials.
func (b *RegistryBuilder) drop(ctx context.Context, userID uuid.UUID, source, msg string) (*sourceClients, error) {
	b.cfg.Logger.Warn("connections: dropping errored source from run",
		"user_id", userID, "source", source, "reason", msg)
	if err := b.cfg.Service.MarkError(ctx, userID, source, msg); err != nil {
		return nil, err
	}
	return nil, nil
}

// googleCredentials shapes the Web OAuth client for gmail.NewTokenSource.
func (b *RegistryBuilder) googleCredentials() *gmail.Credentials {
	tokenURL := b.cfg.GoogleTokenURL
	if tokenURL == "" {
		tokenURL = auth.GoogleTokenURL
	}
	return &gmail.Credentials{
		ClientID:     b.cfg.GoogleClientID,
		ClientSecret: b.cfg.GoogleClientSecret,
		AuthURI:      auth.GoogleAuthURL,
		TokenURI:     tokenURL,
	}
}

// ValidateGmail proves an exchanged token can read its mailbox and returns the
// mailbox address. baseURL overrides the Gmail API root for tests.
func ValidateGmail(ctx context.Context, creds *gmail.Credentials, token *gmail.Token, baseURL string, logger *slog.Logger) (string, error) {
	source, err := gmail.NewTokenSource(gmail.TokenSourceConfig{
		Credentials: creds,
		Token:       token,
		Logger:      logger,
	})
	if err != nil {
		return "", err
	}
	client, err := gmail.NewClient(gmail.Config{
		TokenSource:   source,
		AllowUnscoped: true,
		BaseURL:       baseURL,
		Logger:        logger,
	})
	if err != nil {
		return "", err
	}
	return client.UserEmail(ctx)
}
