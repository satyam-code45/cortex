package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/tools/jira"
	"cortex/internal/tools/notion"
)

// validateTimeout bounds the live provider check made before storing credentials.
const validateTimeout = 15 * time.Second

// sourceStatus is GET /api/connections' view of one source. Credentials never
// appear in a response.
type sourceStatus struct {
	Status    string          `json:"status"` // "connected" | "error" | "absent"
	Identity  json.RawMessage `json:"identity,omitempty"`
	UpdatedAt *time.Time      `json:"updated_at,omitempty"`
	LastError string          `json:"last_error,omitempty"`
	// WritesEnabled is false unless the user explicitly turned writes on.
	WritesEnabled bool `json:"writes_enabled"`
}

type connectionsResponse struct {
	Mode             string                  `json:"mode"` // "demo" | "user" | "none"
	UseDemoWorkspace bool                    `json:"use_demo_workspace"`
	Sources          map[string]sourceStatus `json:"sources"`
	// DemoAvailable gates the "Try the demo workspace" card.
	DemoAvailable bool `json:"demo_available"`
	// DemoSources names the sources the demo workspace covers.
	DemoSources []string `json:"demo_sources,omitempty"`
	// IndexingAvailable gates the Sources view. Not the same as DemoAvailable:
	// indexing also needs the server's OpenAI key, or every refresh would 503.
	IndexingAvailable bool `json:"indexing_available"`
	// OneClick names sources connectable by button: Gmail always, Jira and Notion
	// when their OAuth apps are configured.
	OneClick map[string]bool `json:"one_click"`
}

type jiraIdentity struct {
	SiteURL     string `json:"site_url"`
	AccountName string `json:"account_name"`
	Email       string `json:"email,omitempty"`
}

type notionIdentity struct {
	BotName       string `json:"bot_name"`
	WorkspaceName string `json:"workspace_name,omitempty"`
}

// handleGetConnections reports mode, demo toggle and per-source status.
func (s *Server) handleGetConnections(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	infos, err := s.deps.Connections.List(r.Context(), user.ID)
	if err != nil {
		s.deps.Logger.Error("connections: list", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	useDemo, err := s.deps.Connections.UseDemo(r.Context(), user.ID)
	if err != nil {
		s.deps.Logger.Error("connections: demo toggle", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}

	resp := connectionsResponse{
		Mode:              connections.Mode(len(infos), useDemo, s.deps.Connections.DemoAvailable()),
		UseDemoWorkspace:  useDemo,
		DemoAvailable:     s.deps.Connections.DemoAvailable(),
		DemoSources:       s.deps.Connections.DemoSources(),
		IndexingAvailable: len(s.deps.IndexSources) > 0,
		OneClick: map[string]bool{
			connections.SourceJira:   s.deps.AtlassianOAuth.Configured(),
			connections.SourceNotion: s.deps.NotionOAuth.Configured(),
			connections.SourceGmail:  true,
		},
		Sources: map[string]sourceStatus{
			connections.SourceJira:   {Status: "absent"},
			connections.SourceNotion: {Status: "absent"},
			connections.SourceGmail:  {Status: "absent"},
		},
	}
	for _, info := range infos {
		status := "connected"
		if info.Status == "error" {
			status = "error"
		}
		updatedAt := info.UpdatedAt
		resp.Sources[info.Source] = sourceStatus{
			Status:        status,
			Identity:      info.Identity,
			UpdatedAt:     &updatedAt,
			LastError:     info.LastError,
			WritesEnabled: info.WritesEnabled,
		}
	}
	writeJSON(w, s.deps.Logger, http.StatusOK, resp)
}

type putJiraConnectionRequest struct {
	BaseURL  string `json:"base_url"`
	Email    string `json:"email"`
	APIToken string `json:"api_token"`
}

// handlePutJiraConnection validates a pasted token via /rest/api/3/myself and
// stores it encrypted. 422 carries Atlassian's reason; the token is never logged.
func (s *Server) handlePutJiraConnection(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req putJiraConnectionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	req.APIToken = strings.TrimSpace(req.APIToken)

	baseURL, err := connections.ValidateJiraBaseURL(req.BaseURL)
	if err != nil {
		writeError(w, logger, http.StatusUnprocessableEntity, err.Error())
		return
	}
	req.BaseURL = baseURL
	if req.Email == "" || req.APIToken == "" {
		writeError(w, logger, http.StatusUnprocessableEntity, "email and api_token are required")
		return
	}

	client, err := jira.NewClient(jira.Config{
		BaseURL:       req.BaseURL,
		Email:         req.Email,
		APIToken:      req.APIToken,
		AllowUnscoped: true, // validating the user's own credential against their own site
		Logger:        logger,
	})
	if err != nil {
		writeError(w, logger, http.StatusUnprocessableEntity, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
	defer cancel()
	account, err := client.Myself(ctx)
	if err != nil {
		var apiErr *jira.APIError
		if errors.As(err, &apiErr) {
			// Safe to return to the token's owner; not logged.
			writeError(w, logger, http.StatusUnprocessableEntity, apiErr.Error())
			return
		}
		logger.Error("connections: jira validation call failed", "error", err)
		writeError(w, logger, http.StatusBadGateway, "could not reach your Jira site to validate the token — check the URL and try again")
		return
	}

	identity := jiraIdentity{SiteURL: req.BaseURL, AccountName: account.DisplayName, Email: account.Email}
	creds := connections.JiraCredentials{BaseURL: req.BaseURL, Email: req.Email, APIToken: req.APIToken}
	if err := s.deps.Connections.Save(r.Context(), user.ID, connections.SourceJira, creds, identity); err != nil {
		logger.Error("connections: save jira", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, logger, http.StatusOK, sourceStatus{Status: "connected", Identity: marshalOrNull(logger, identity)})
}

type putNotionConnectionRequest struct {
	Token string `json:"token"`
}

// handlePutNotionConnection validates a pasted token via /v1/users/me and stores
// it encrypted. Same contract as Jira.
func (s *Server) handlePutNotionConnection(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req putNotionConnectionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		writeError(w, logger, http.StatusUnprocessableEntity, "token is required")
		return
	}

	client, err := notion.NewClient(notion.Config{
		Token:   req.Token,
		BaseURL: s.deps.NotionBaseURL,
		Logger:  logger,
	})
	if err != nil {
		writeError(w, logger, http.StatusUnprocessableEntity, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
	defer cancel()
	bot, err := client.CurrentBot(ctx)
	if err != nil {
		var apiErr *notion.APIError
		if errors.As(err, &apiErr) {
			writeError(w, logger, http.StatusUnprocessableEntity, apiErr.Error())
			return
		}
		logger.Error("connections: notion validation call failed", "error", err)
		writeError(w, logger, http.StatusBadGateway, "could not reach Notion to validate the token — try again")
		return
	}

	identity := notionIdentity{BotName: bot.Name, WorkspaceName: bot.WorkspaceName}
	creds := connections.NotionCredentials{Token: req.Token}
	if err := s.deps.Connections.Save(r.Context(), user.ID, connections.SourceNotion, creds, identity); err != nil {
		logger.Error("connections: save notion", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, logger, http.StatusOK, sourceStatus{Status: "connected", Identity: marshalOrNull(logger, identity)})
}

// handleDeleteConnection removes one connection; 404 if none or unknown source.
func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	source := chi.URLParam(r, "source")
	if !connections.ValidSource(source) {
		writeError(w, s.deps.Logger, http.StatusNotFound, "unknown source")
		return
	}
	err := s.deps.Connections.Delete(r.Context(), user.ID, source)
	if errors.Is(err, connections.ErrNoConnection) {
		writeError(w, s.deps.Logger, http.StatusNotFound, "no connection on file")
		return
	}
	if err != nil {
		s.deps.Logger.Error("connections: delete", "error", err)
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type putConnectionsModeRequest struct {
	UseDemoWorkspace bool `json:"use_demo_workspace"`
}

func (s *Server) handlePutConnectionsMode(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req putConnectionsModeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}
	// Turning ON needs a demo to exist, or the user ends up unable to chat with no
	// control to undo it. Turning OFF is always allowed.
	if req.UseDemoWorkspace && !s.deps.Connections.DemoAvailable() {
		writeError(w, logger, http.StatusConflict,
			"this deployment has no demo workspace — connect your own source instead")
		return
	}
	if err := s.deps.Connections.SetUseDemo(r.Context(), user.ID, req.UseDemoWorkspace); err != nil {
		logger.Error("connections: set demo toggle", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	// Return the fresh overview so the page can re-render.
	s.handleGetConnections(w, r)
}

// marshalOrNull marshals a handler-built value; on failure it logs and returns
// null, since the connection is already stored.
func marshalOrNull(logger *slog.Logger, v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		logger.Error("connections: marshal identity", "error", err)
		return nil
	}
	return b
}
