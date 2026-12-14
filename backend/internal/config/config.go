// Package config loads and validates process configuration from the
// environment. It is the only package that reads os.Getenv.
package config

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Defaults applied when the corresponding environment variable is unset.
const (
	// DefaultHost binds to loopback only; set HOST=0.0.0.0 to expose it.
	DefaultHost            = "127.0.0.1"
	DefaultPort            = "8080"
	DefaultFrontendOrigin  = "http://localhost:3000"
	DefaultLLMModel        = "gpt-4o"
	DefaultLLMUtilityModel = "gpt-4o-mini"
	DefaultEmbeddingModel  = "text-embedding-3-small"

	// DefaultMaxIterations bounds one agent investigation, and so its cost.
	DefaultMaxIterations = 12
	// DefaultAgentRunWorkers is how many agent runs execute concurrently in the
	// server process.
	DefaultAgentRunWorkers = 4

	// DefaultContextTokenBudget caps an agent run's estimated transcript size:
	// about two-thirds of a 128k window. Past it, the oldest tool observations
	// are summarized.
	DefaultContextTokenBudget = 80000

	// DefaultIndexMaxDocuments caps documents read per source per crawl, bounding
	// crawl time and OpenAI spend.
	DefaultIndexMaxDocuments = 400
	// DefaultIndexWorkers is the indexing queue concurrency. Crawls are bound by
	// upstream rate limits, so parallelism mostly buys 429s.
	DefaultIndexWorkers = 1

	// DefaultGmailCredentialsPath is the OAuth Desktop client JSON, relative to
	// the repository root.
	DefaultGmailCredentialsPath = "./gmail-credentials.json"
	// DefaultGmailTokenPath is where cmd/gmail-auth caches the refresh token.
	DefaultGmailTokenPath = "./.gmail-token.json"

	// DefaultDevUserEmail identifies the operator: the user the bearer token acts
	// as, and the default admin.
	DefaultDevUserEmail = "dev@cortex.local"
	// DefaultRunsPerUserPerHour bounds run creation per user. LLM spend is the
	// user's own, but runs also consume the server's source API quotas.
	DefaultRunsPerUserPerHour = 30
	// DefaultIndexRefreshCooldown is the minimum interval between user-triggered
	// Sources refreshes.
	DefaultIndexRefreshCooldown = 15 * time.Minute
	// DefaultActionTTL is how long a proposed write waits for a decision: overnight,
	// but not long enough to approve stale context.
	DefaultActionTTL = 24 * time.Hour
	// DefaultWritesPerUserPerHour bounds executed writes per user. A backstop
	// against a runaway loop, not a throughput target.
	DefaultWritesPerUserPerHour = 20
	// DefaultWriteActionWorkers is the write queue concurrency. Two, so the expiry
	// sweep on the same queue never waits behind a slow send.
	DefaultWriteActionWorkers = 2
)

// Config holds every setting the server needs. Fields map 1:1 to the variables
// documented in .env.example.
type Config struct {
	// DatabaseURL is the Postgres connection string (required).
	DatabaseURL string
	// Host is the interface the HTTP server binds to.
	Host string
	// Port is the TCP port the HTTP server listens on.
	Port string
	// FrontendOrigin is the single browser origin allowed by CORS.
	FrontendOrigin string
	// APIPublicURL is the public origin of this API, e.g.
	// https://cortex-api.onrender.com. Empty for local development. It feeds both
	// the Host-header allowlist and the OAuth redirect URIs.
	APIPublicURL string
	// APIBrowserURL is the origin browsers reach this API at when a proxy fronts it,
	// e.g. the frontend's own /api rewrite, which keeps auth cookies first-party.
	// OAuth redirect URIs are built from it. Empty means APIPublicURL.
	APIBrowserURL string

	// OpenAIAPIKey funds the server's own OpenAI calls: indexing, knowledge-base
	// query embeddings and non-BYOK completions (cmd/eval). Optional.
	OpenAIAPIKey string
	// OpenAIBaseURL overrides the OpenAI endpoint. Empty means the SDK default;
	// tests point it at an httptest server.
	OpenAIBaseURL string

	// LLMModel is the main reasoning model used by the agent.
	LLMModel string
	// LLMUtilityModel is the cheaper model used for summarization and grading.
	LLMUtilityModel string
	// EmbeddingModel produces the vectors stored in pgvector.
	EmbeddingModel string

	// MaxIterations caps the agent loop.
	MaxIterations int
	// AgentRunWorkers is the River worker count on the agent_runs queue.
	AgentRunWorkers int
	// ContextTokenBudget caps the estimated transcript size of one agent run
	// before the oldest observations are compacted into summaries.
	ContextTokenBudget int

	// IndexMaxDocuments caps documents read per source per indexing run.
	IndexMaxDocuments int
	// IndexWorkers is the River worker count on the index_source queue.
	IndexWorkers int

	// Jira, Notion and Gmail credentials below configure the optional demo
	// workspace. Each source must be configured whole or not at all
	// (see requireWholeDemoSource).

	// JiraBaseURL is the Atlassian site root, e.g. https://site.atlassian.net.
	JiraBaseURL string
	// JiraEmail is the Atlassian account email used for API token auth.
	JiraEmail string
	// JiraAPIToken authenticates against the Jira REST API.
	JiraAPIToken string
	// JiraProjects restricts the agent and the indexing crawl to these project
	// keys, so signed-in users cannot reach outside them.
	JiraProjects []string

	// NotionToken is the internal integration secret.
	NotionToken string
	// NotionParentPageID is the page the seeder creates fixture pages under.
	// Empty means discover it (works when exactly one page is shared).
	NotionParentPageID string

	// GmailCredentialsPath points at the OAuth Desktop client JSON downloaded
	// from Google Cloud.
	GmailCredentialsPath string
	// GmailTokenPath is where cmd/gmail-auth cached the refresh token.
	GmailTokenPath string
	// GmailTokenJSON holds the token file's JSON, for hosts with an ephemeral
	// filesystem. The file wins when both are present.
	GmailTokenJSON string
	// GmailQueryScope is ANDed into every demo Gmail search (e.g.
	// `label:vantage-labs`), so signed-in users cannot search the whole mailbox.
	GmailQueryScope string

	// GoogleOAuthClientID is the OAuth Web client used for sign-in (required).
	// Separate from cmd/gmail-auth's Desktop client, which cannot take a server
	// redirect URI.
	GoogleOAuthClientID string
	// GoogleOAuthClientSecret authenticates the code exchange (required).
	GoogleOAuthClientSecret string
	// NotionOAuthClientID and NotionOAuthClientSecret are a public Notion
	// integration for one-click "Connect Notion". Optional.
	NotionOAuthClientID     string
	NotionOAuthClientSecret string
	// AtlassianOAuthClientID and AtlassianOAuthClientSecret are an Atlassian
	// OAuth 2.0 (3LO) app, for one-click "Connect Jira". Optional, like Notion's.
	AtlassianOAuthClientID     string
	AtlassianOAuthClientSecret string
	// AuthAllowedEmails, when set, restricts sign-in to these addresses.
	// Empty means any Google account may sign in.
	AuthAllowedEmails []string
	// SMTPAddr is host:port of the mail server that sends password links (587 with
	// STARTTLS). Empty disables mail: links are logged locally, refused in production.
	SMTPAddr string
	// SMTPUsername and SMTPPassword authenticate to it.
	SMTPUsername string
	SMTPPassword string
	// SMTPFrom is the sender address; defaults to SMTPUsername.
	SMTPFrom string
	// BrevoAPIKey sends password links over Brevo's HTTPS API instead of SMTP;
	// for hosts that block SMTP ports (Render's free plan). SMTPFrom is the sender.
	BrevoAPIKey string
	// AuthAPIToken is the static bearer token for non-browser callers (required).
	// It acts as DevUserEmail with admin rights.
	AuthAPIToken string
	// AdminEmails lists the session emails allowed to call admin endpoints.
	// Defaults to [DevUserEmail].
	AdminEmails []string
	// DevUserEmail is the operator identity: the user the bearer token acts as
	// and the default admin email.
	DevUserEmail string
	// LLMKeyEncryptionSecret is the AES-256 key (64 hex chars = 32 bytes) that
	// encrypts users' stored LLM API keys (required). Rotating it invalidates
	// every stored key; users re-add them.
	LLMKeyEncryptionSecret string
	// RunsPerUserPerHour caps run creation per user; beyond it POST /api/chat
	// returns 429.
	RunsPerUserPerHour int
	// IndexRefreshCooldown is the minimum interval between user-triggered
	// Sources refreshes.
	IndexRefreshCooldown time.Duration

	// ActionTTL is how long a proposed write stays decidable.
	ActionTTL time.Duration
	// WritesPerUserPerHour caps executed writes per user; a proposal beyond it
	// is refused at proposal time, so the agent can say so in its answer.
	WritesPerUserPerHour int
	// WriteActionWorkers is the concurrency on the write execution queue.
	WriteActionWorkers int
	// GmailSendAllowedDomains restricts the domains a proposed email may be
	// addressed to. Empty allows any.
	GmailSendAllowedDomains []string

	// DemoJira, DemoNotion and DemoGmail report whether each demo source is fully
	// configured. Derived during Load, not read from the environment.
	DemoJira   bool
	DemoNotion bool
	DemoGmail  bool
}

// HasDemoWorkspace reports whether any demo source is configured. False is a
// supported deployment.
func (c *Config) HasDemoWorkspace() bool {
	return c.DemoJira || c.DemoNotion || c.DemoGmail
}

// DemoSources names the configured demo sources, in the order the tool registry
// lists them. Empty when there is no demo workspace.
func (c *Config) DemoSources() []string {
	var sources []string
	if c.DemoJira {
		sources = append(sources, "jira")
	}
	if c.DemoNotion {
		sources = append(sources, "notion")
	}
	if c.DemoGmail {
		sources = append(sources, "gmail")
	}
	return sources
}

// String renders the configuration with secrets redacted, so %v and %+v can
// never leak a credential.
func (c Config) String() string {
	return fmt.Sprintf("Config{DatabaseURL:%s Host:%s Port:%s FrontendOrigin:%s APIPublicURL:%s APIBrowserURL:%s "+
		"OpenAIAPIKey:%s OpenAIBaseURL:%s LLMModel:%s LLMUtilityModel:%s EmbeddingModel:%s "+
		"MaxIterations:%d AgentRunWorkers:%d ContextTokenBudget:%d IndexMaxDocuments:%d IndexWorkers:%d "+
		"JiraBaseURL:%s JiraEmail:%s JiraAPIToken:%s "+
		"JiraProjects:%s NotionToken:%s NotionParentPageID:%s "+
		"GmailCredentialsPath:%s GmailTokenPath:%s GmailTokenJSON:%s GmailQueryScope:%s "+
		"GoogleOAuthClientID:%s GoogleOAuthClientSecret:%s AuthAllowedEmails:%s "+
		"NotionOAuthClientID:%s NotionOAuthClientSecret:%s AtlassianOAuthClientID:%s AtlassianOAuthClientSecret:%s "+
		"SMTPAddr:%s SMTPUsername:%s SMTPPassword:%s SMTPFrom:%s BrevoAPIKey:%s "+
		"AuthAPIToken:%s AdminEmails:%s DevUserEmail:%s LLMKeyEncryptionSecret:%s "+
		"RunsPerUserPerHour:%d IndexRefreshCooldown:%s "+
		"ActionTTL:%s WritesPerUserPerHour:%d WriteActionWorkers:%d GmailSendAllowedDomains:%s "+
		"DemoJira:%t DemoNotion:%t DemoGmail:%t}",
		redactDSN(c.DatabaseURL), c.Host, c.Port, c.FrontendOrigin, c.APIPublicURL, c.APIBrowserURL,
		redact(c.OpenAIAPIKey), c.OpenAIBaseURL, c.LLMModel, c.LLMUtilityModel, c.EmbeddingModel,
		c.MaxIterations, c.AgentRunWorkers, c.ContextTokenBudget, c.IndexMaxDocuments, c.IndexWorkers,
		c.JiraBaseURL, c.JiraEmail, redact(c.JiraAPIToken),
		strings.Join(c.JiraProjects, ","), redact(c.NotionToken), c.NotionParentPageID,
		c.GmailCredentialsPath, c.GmailTokenPath, redact(c.GmailTokenJSON), c.GmailQueryScope,
		c.GoogleOAuthClientID, redact(c.GoogleOAuthClientSecret), strings.Join(c.AuthAllowedEmails, ","),
		c.NotionOAuthClientID, redact(c.NotionOAuthClientSecret), c.AtlassianOAuthClientID, redact(c.AtlassianOAuthClientSecret),
		c.SMTPAddr, c.SMTPUsername, redact(c.SMTPPassword), c.SMTPFrom, redact(c.BrevoAPIKey),
		redact(c.AuthAPIToken), strings.Join(c.AdminEmails, ","), c.DevUserEmail, redact(c.LLMKeyEncryptionSecret),
		c.RunsPerUserPerHour, c.IndexRefreshCooldown,
		c.ActionTTL, c.WritesPerUserPerHour, c.WriteActionWorkers,
		strings.Join(c.GmailSendAllowedDomains, ","),
		c.DemoJira, c.DemoNotion, c.DemoGmail)
}

// redactDSN strips the password from a Postgres connection string.
func redactDSN(dsn string) string {
	if dsn == "" {
		return "<unset>"
	}
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		// Unparseable: say nothing about the contents rather than guess.
		return "<set>"
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	return u.Redacted()
}

// redact reports whether a secret is present without revealing it. The length
// helps debug truncated pastes.
func redact(secret string) string {
	if secret == "" {
		return "<unset>"
	}
	return fmt.Sprintf("<set:%d chars>", len(secret))
}

// Load reads the configuration from the environment. All missing required
// variables are reported in a single error so they can be fixed in one pass.
func Load() (*Config, error) {
	cfg := &Config{
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		Host:            envOr("HOST", DefaultHost),
		Port:            envOr("PORT", DefaultPort),
		FrontendOrigin:  strings.TrimRight(envOr("FRONTEND_ORIGIN", DefaultFrontendOrigin), "/"),
		APIPublicURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("API_PUBLIC_URL")), "/"),
		APIBrowserURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("API_BROWSER_URL")), "/"),
		OpenAIAPIKey:    os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:   os.Getenv("OPENAI_BASE_URL"),
		LLMModel:        envOr("LLM_MODEL", DefaultLLMModel),
		LLMUtilityModel: envOr("LLM_UTILITY_MODEL", DefaultLLMUtilityModel),
		EmbeddingModel:  envOr("EMBEDDING_MODEL", DefaultEmbeddingModel),

		MaxIterations:      envInt("MAX_ITERATIONS", DefaultMaxIterations),
		AgentRunWorkers:    envInt("AGENT_RUN_WORKERS", DefaultAgentRunWorkers),
		ContextTokenBudget: envInt("CONTEXT_TOKEN_BUDGET", DefaultContextTokenBudget),

		IndexMaxDocuments: envInt("INDEX_MAX_DOCUMENTS", DefaultIndexMaxDocuments),
		IndexWorkers:      envInt("INDEX_WORKERS", DefaultIndexWorkers),

		JiraBaseURL:  strings.TrimRight(os.Getenv("JIRA_BASE_URL"), "/"),
		JiraEmail:    os.Getenv("JIRA_EMAIL"),
		JiraAPIToken: os.Getenv("JIRA_API_TOKEN"),
		JiraProjects: envList("JIRA_PROJECTS"),

		NotionToken:        os.Getenv("NOTION_TOKEN"),
		NotionParentPageID: strings.TrimSpace(os.Getenv("NOTION_PARENT_PAGE_ID")),

		GmailCredentialsPath: RepoPath(envOr("GMAIL_CREDENTIALS_JSON", DefaultGmailCredentialsPath)),
		GmailTokenPath:       RepoPath(envOr("GMAIL_TOKEN_PATH", DefaultGmailTokenPath)),
		GmailTokenJSON:       strings.TrimSpace(os.Getenv("GMAIL_TOKEN_JSON")),
		GmailQueryScope:      strings.TrimSpace(os.Getenv("GMAIL_QUERY_SCOPE")),

		GoogleOAuthClientID:        strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID")),
		GoogleOAuthClientSecret:    strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET")),
		NotionOAuthClientID:        strings.TrimSpace(os.Getenv("NOTION_OAUTH_CLIENT_ID")),
		NotionOAuthClientSecret:    strings.TrimSpace(os.Getenv("NOTION_OAUTH_CLIENT_SECRET")),
		AtlassianOAuthClientID:     strings.TrimSpace(os.Getenv("ATLASSIAN_OAUTH_CLIENT_ID")),
		AtlassianOAuthClientSecret: strings.TrimSpace(os.Getenv("ATLASSIAN_OAUTH_CLIENT_SECRET")),
		AuthAllowedEmails:          envList("AUTH_ALLOWED_EMAILS"),
		AuthAPIToken:               strings.TrimSpace(os.Getenv("AUTH_API_TOKEN")),
		SMTPAddr:                   strings.TrimSpace(os.Getenv("SMTP_ADDR")),
		SMTPUsername:               strings.TrimSpace(os.Getenv("SMTP_USERNAME")),
		SMTPPassword:               strings.TrimSpace(os.Getenv("SMTP_PASSWORD")),
		SMTPFrom:                   strings.TrimSpace(os.Getenv("SMTP_FROM")),
		BrevoAPIKey:                strings.TrimSpace(os.Getenv("BREVO_API_KEY")),
		AdminEmails:                envList("ADMIN_EMAILS"),
		DevUserEmail:               envOr("DEV_USER_EMAIL", DefaultDevUserEmail),
		LLMKeyEncryptionSecret:     strings.TrimSpace(os.Getenv("LLM_KEY_ENCRYPTION_SECRET")),
		RunsPerUserPerHour:         envInt("RUNS_PER_USER_PER_HOUR", DefaultRunsPerUserPerHour),
		IndexRefreshCooldown:       envDuration("INDEX_REFRESH_COOLDOWN", DefaultIndexRefreshCooldown),

		ActionTTL:               envDuration("ACTION_TTL", DefaultActionTTL),
		WritesPerUserPerHour:    envInt("WRITES_PER_USER_PER_HOUR", DefaultWritesPerUserPerHour),
		WriteActionWorkers:      envInt("WRITE_ACTION_WORKERS", DefaultWriteActionWorkers),
		GmailSendAllowedDomains: envList("GMAIL_SEND_ALLOWED_DOMAINS"),
	}
	if len(cfg.AdminEmails) == 0 {
		cfg.AdminEmails = []string{cfg.DevUserEmail}
	}

	// Resolve which demo sources exist first; later checks depend on it. Gmail is
	// keyed on the refresh token, since the credentials path has a default.
	var missing []string
	missing = append(missing, requireWholeDemoSource("Jira", []demoField{
		{name: "JIRA_BASE_URL", value: cfg.JiraBaseURL},
		{name: "JIRA_EMAIL", value: cfg.JiraEmail},
		{name: "JIRA_API_TOKEN", value: cfg.JiraAPIToken},
	})...)
	cfg.DemoJira = cfg.JiraBaseURL != "" && cfg.JiraEmail != "" && cfg.JiraAPIToken != ""
	cfg.DemoNotion = cfg.NotionToken != ""
	cfg.DemoGmail = cfg.GmailTokenJSON != "" || fileExists(cfg.GmailTokenPath)

	// Refreshing a token needs the OAuth client file too.
	if cfg.DemoGmail && !fileExists(cfg.GmailCredentialsPath) {
		missing = append(missing, fmt.Sprintf(
			"GMAIL_CREDENTIALS_JSON (demo Gmail is partly configured: a cached token is present but "+
				"no OAuth client JSON is readable at %s — download the Desktop client there, or leave "+
				"demo Gmail out entirely)", cfg.GmailCredentialsPath))
	}

	if cfg.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	// OPENAI_API_KEY is never required: it only funds embeddings, and app.Build
	// drops the indexer and knowledge-base tool without it.

	if cfg.GoogleOAuthClientID == "" {
		missing = append(missing, "GOOGLE_OAUTH_CLIENT_ID")
	}
	if cfg.GoogleOAuthClientSecret == "" {
		missing = append(missing, "GOOGLE_OAUTH_CLIENT_SECRET")
	}
	if cfg.AuthAPIToken == "" {
		missing = append(missing, "AUTH_API_TOKEN")
	}
	if cfg.LLMKeyEncryptionSecret == "" {
		missing = append(missing, "LLM_KEY_ENCRYPTION_SECRET")
	}
	// Pins are required per configured demo source so signed-in users cannot
	// reach outside the demo workspace. User-connected sources are not pinned.
	if cfg.DemoGmail && cfg.GmailQueryScope == "" {
		missing = append(missing, "GMAIL_QUERY_SCOPE (required with demo Gmail: pins every demo Gmail search to a slice of a real mailbox)")
	}
	if cfg.DemoJira && len(cfg.JiraProjects) == 0 {
		missing = append(missing, "JIRA_PROJECTS (required with demo Jira: pins the agent to the demo Jira projects)")
	}
	if len(missing) > 0 {
		// "; " because individual entries may contain commas.
		return nil, fmt.Errorf("config: missing required environment variables: %s", strings.Join(missing, "; "))
	}
	// Fail at startup, not on the first key save.
	if raw, err := hex.DecodeString(cfg.LLMKeyEncryptionSecret); err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("config: LLM_KEY_ENCRYPTION_SECRET must be 64 hex characters (32 bytes, e.g. from `openssl rand -hex 32`)")
	}

	return cfg, nil
}

// RepoPath resolves a relative path against the repository root (found by
// walking up to .git) rather than the working directory, since make runs Go
// from backend/. Absolute paths, or a missing root, return the path unchanged.
func RepoPath(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	dir, err := os.Getwd()
	if err != nil {
		return path
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return filepath.Join(dir, filepath.Clean(path))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return path
		}
		dir = parent
	}
}

// envList reads a comma-separated setting into a slice, dropping empty entries.
// Unset or all-empty yields nil.
func envList(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// envDuration reads a Go duration setting (e.g. "15m"), falling back to def
// when unset, unparseable or not positive.
func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		return def
	}
	return parsed
}

// demoField is one environment variable belonging to a demo source.
type demoField struct {
	name  string
	value string
}

// requireWholeDemoSource reports the fields missing from a partially configured
// demo source, and nothing when it is fully configured or fully absent.
func requireWholeDemoSource(source string, fields []demoField) []string {
	var set, unset []string
	for _, f := range fields {
		if f.value == "" {
			unset = append(unset, f.name)
			continue
		}
		set = append(set, f.name)
	}
	if len(set) == 0 || len(unset) == 0 {
		return nil
	}
	return []string{fmt.Sprintf(
		"%s (demo %s is partly configured: %s set, %s missing — configure the source fully or leave it out entirely)",
		strings.Join(unset, ", "), source, strings.Join(set, ", "), strings.Join(unset, ", "))}
}

// fileExists reports whether path names a readable file. An unstattable path
// counts as absent.
func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt reads a positive integer setting, falling back to def when unset,
// unparseable or not positive: a bad tuning knob should not block boot.
func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return def
	}
	return parsed
}
