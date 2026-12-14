// Package api holds the HTTP surface: the Chi router, its middleware, and the
// request handlers.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/keys"
	"cortex/internal/store"
)

// DB is the subset of *pgxpool.Pool the API needs, so tests can swap it.
type DB interface {
	store.DBTX

	Begin(ctx context.Context) (pgx.Tx, error)
	Ping(ctx context.Context) error
}

// Enqueuer submits work to the job queue. Methods that take a tx commit the job
// with the caller's writes; an interface keeps River out of the HTTP layer.
type Enqueuer interface {
	EnqueueAgentRun(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error

	// EnqueueIndexSource queues a reindex of one source.
	EnqueueIndexSource(ctx context.Context, source string) error

	// NewestFinalizedIndexJob reports when the latest index job finished; it drives
	// the Sources refresh cooldown.
	NewestFinalizedIndexJob(ctx context.Context) (finishedAt time.Time, ok bool, err error)

	// EnqueueExecuteWrite queues an approved write. The job must only become
	// visible once the approval commits, or a rolled-back approval could still send.
	EnqueueExecuteWrite(ctx context.Context, tx pgx.Tx, actionID uuid.UUID) error

	// EnqueueResumeRun continues a paused run. Enqueued in the caller's tx so the
	// job sees the decision that triggered it, not the pre-decision state.
	EnqueueResumeRun(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error
}

// Deps are the collaborators the handlers need.
type Deps struct {
	// DB is the connection pool used for queries and transactions.
	DB DB
	// Enqueuer queues agent runs.
	Enqueuer Enqueuer
	// Model is the model name recorded on runs.
	Model string
	// IndexSources are the sources POST /api/admin/index accepts; empty disables it.
	IndexSources []string
	// FrontendOrigin is the one origin CORS admits; empty sends no CORS headers.
	FrontendOrigin string
	// Logger receives request and handler logs.
	Logger *slog.Logger

	// OIDC drives Google sign-in.
	OIDC *auth.OIDC
	// SendMail delivers password links. Nil: the link is logged locally, refused publicly.
	// html may be empty; text is always sent.
	SendMail func(to, subject, text, html string) error
	// Keys stores and reports users' LLM keys.
	Keys *keys.Service
	// APIToken is the static bearer token for non-browser callers; empty disables it.
	APIToken string
	// BearerEmail is the user the bearer token acts as (DEV_USER_EMAIL).
	BearerEmail string
	// AllowedEmails, when non-empty, restricts sign-in to these (lowercase) addresses.
	AllowedEmails []string
	// AdminEmails are the session emails admitted to admin endpoints.
	AdminEmails []string
	// RunsPerUserPerHour caps run creation per user; 0 disables the limit.
	RunsPerUserPerHour int
	// ActionTTL is how long a proposed write stays decidable; zero disables expiry.
	ActionTTL time.Duration
	// IndexRefreshCooldown is the minimum gap between user-triggered refreshes.
	IndexRefreshCooldown time.Duration
	// OpenAIBaseURL overrides the key validation endpoint (tests).
	OpenAIBaseURL string

	// Connections stores users' source connections.
	Connections *connections.Service
	// NotionBaseURL overrides the Notion token validation endpoint (tests).
	NotionBaseURL string
	// ConnectRedirectURI is Google's Gmail consent return URL; must be registered on
	// the Web OAuth client.
	ConnectRedirectURI string
	// NotionOAuth and AtlassianOAuth back one-click connect. Nil leaves only the
	// paste forms.
	NotionOAuth    *connections.NotionOAuth
	AtlassianOAuth *connections.AtlassianOAuth
	// NotionConnectRedirectURI and JiraConnectRedirectURI are where those
	// consents return; each must be registered on its app.
	NotionConnectRedirectURI string
	JiraConnectRedirectURI   string
	// PublicHostname is the external hostname, e.g. cortex-api.onrender.com. Empty
	// in local development, where only loopback names are answered.
	PublicHostname string
	// CookieSecure forces Secure auth cookies. Must be configured: behind a proxy
	// TLS ends at the edge, so r.TLS is nil even on https.
	CookieSecure bool
	// CookieCrossSite sends auth cookies with SameSite=None, needed when frontend and
	// API are on different sites. CSRF stays covered by single-origin CORS plus the
	// JSON content type requirement, which forces a preflight.
	CookieCrossSite bool
	// GmailBaseURL overrides the Gmail API root (tests).
	GmailBaseURL string
	// WriteReadiness checks whether a source's stored credential can perform writes
	// before the flag is flipped. Nil means this deployment cannot enable writes.
	WriteReadiness func(ctx context.Context, userID uuid.UUID, source string) error
}

// Server holds the handler dependencies.
type Server struct {
	deps Deps
}

// NewRouter builds the application router.
func NewRouter(deps Deps) http.Handler {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	s := &Server{deps: deps}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestLogger(deps.Logger))
	r.Use(hostCheck(deps.Logger, deps.PublicHostname))
	r.Use(middleware.Recoverer)

	r.Get("/healthz", s.handleHealthz)
	r.Route("/api", func(r chi.Router) {
		// Subrouter middleware, not a group: preflight OPTIONS match no route, so only
		// r.Use sees them. /admin/index gets no CORS grant: there is no admin UI, and a
		// grant would let any dev server on the allowed origin queue paid crawls.
		r.Use(corsMiddleware(deps.FrontendOrigin, "/api/admin/index"))
		// Auth after CORS: preflights carry no cookies.
		r.Use(s.requireAuth)
		r.Get("/auth/google/login", s.handleGoogleLogin)
		r.Get("/auth/google/callback", s.handleGoogleCallback)
		r.Post("/auth/password/login", s.handlePasswordLogin)
		r.Post("/auth/password/link", s.handlePasswordLink)
		r.Post("/auth/password/set", s.handlePasswordSet)
		r.Post("/auth/logout", s.handleLogout)
		r.Get("/auth/me", s.handleMe)
		r.Post("/chat", s.handleChat)
		r.Get("/runs/{id}", s.handleGetRun)
		r.Get("/runs/{id}/events", s.handleRunEvents)
		r.Get("/runs/{id}/trace", s.handleGetRunTrace)
		r.Get("/conversations", s.handleListConversations)
		r.Get("/conversations/{id}/messages", s.handleListConversationMessages)
		r.Get("/settings/llm-key", s.handleGetLLMKey)
		r.Put("/settings/llm-key", s.handlePutLLMKey)
		r.Delete("/settings/llm-key", s.handleDeleteLLMKey)
		r.Get("/connections", s.handleGetConnections)
		r.Put("/connections/jira", s.handlePutJiraConnection)
		r.Put("/connections/notion", s.handlePutNotionConnection)
		r.Put("/connections/mode", s.handlePutConnectionsMode)
		r.Delete("/connections/{source}", s.handleDeleteConnection)
		r.Get("/connections/gmail/connect", s.handleGmailConnect)
		r.Get("/connections/gmail/callback", s.handleGmailCallback)
		r.Get("/connections/notion/connect", s.handleNotionConnect)
		r.Get("/connections/notion/callback", s.handleNotionCallback)
		r.Get("/connections/jira/connect", s.handleJiraConnect)
		r.Get("/connections/jira/callback", s.handleJiraCallback)
		r.Get("/actions", s.handleListActions)
		r.Post("/actions/{id}/approve", s.handleApproveAction)
		r.Post("/actions/{id}/reject", s.handleRejectAction)
		r.Put("/connections/{source}/writes", s.handlePutConnectionWrites)
		r.Get("/documents", s.handleListDocuments)
		r.Get("/documents/{id}", s.handleGetDocument)
		r.Post("/documents/refresh", s.handleRefreshDocuments)
		r.Post("/admin/index", s.handleAdminIndex)
	})
	return r
}

// hasJSONContentType reports whether the request declares a JSON body,
// ignoring media type parameters.
func hasJSONContentType(r *http.Request) bool {
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Headers are already sent; all we can do is log.
		logger.Error("failed to write JSON response", "error", err)
	}
}

func writeError(w http.ResponseWriter, logger *slog.Logger, status int, message string) {
	writeJSON(w, logger, status, errorResponse{Error: message})
}
