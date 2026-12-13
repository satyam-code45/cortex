package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	"cortex/internal/agent"
	"cortex/internal/connections"
)

// PUT /api/connections/{source}/writes enables or disables writes for one source.
// Connecting grants read only; writes are granted here, per source. Enabling is
// checked against the credential first; disabling is unconditional.

// putConnectionWritesRequest is the PUT body.
type putConnectionWritesRequest struct {
	Enabled bool `json:"enabled"`
}

// handlePutConnectionWrites enables or disables writes for one source.
func (s *Server) handlePutConnectionWrites(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	// Enabling writes is human-only, like approving a write.
	user, ok := s.requireHuman(w, r)
	if !ok {
		return
	}

	source := chi.URLParam(r, "source")
	if !connections.ValidSource(source) {
		writeError(w, logger, http.StatusBadRequest, "unknown source")
		return
	}

	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req putConnectionWritesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Demo mode has no write path (the demo registry has no write tools either);
	// the demo workspace is a real person's Jira and mailbox.
	if req.Enabled {
		infos, err := s.deps.Connections.List(r.Context(), user.ID)
		if err != nil {
			logger.Error("connections: list for writes toggle", "error", err)
			writeError(w, logger, http.StatusInternalServerError, "internal error")
			return
		}
		useDemo, err := s.deps.Connections.UseDemo(r.Context(), user.ID)
		if err != nil {
			logger.Error("connections: demo toggle for writes toggle", "error", err)
			writeError(w, logger, http.StatusInternalServerError, "internal error")
			return
		}
		if connections.Mode(len(infos), useDemo, s.deps.Connections.DemoAvailable()) == agent.ModeDemo {
			writeError(w, logger, http.StatusConflict,
				"writes are not available on the demo workspace — it belongs to somebody else. "+
					"Connect your own source and switch off the demo workspace first")
			return
		}

		// Refuse a source the user hasn't connected before asking the readiness check.
		if !slices.ContainsFunc(infos, func(info connections.Info) bool { return info.Source == source }) {
			writeError(w, logger, http.StatusNotFound, "no connection for that source")
			return
		}

		if s.deps.WriteReadiness == nil {
			writeError(w, logger, http.StatusServiceUnavailable, "writes are not available on this deployment")
			return
		}
		switch err := s.deps.WriteReadiness(r.Context(), user.ID, source); {
		case errors.Is(err, connections.ErrNoConnection):
			writeError(w, logger, http.StatusNotFound, "no connection for that source")
			return
		case errors.Is(err, connections.ErrWritesUnavailable):
			// The message tells the user what to do (Jira permission, reconnect Gmail).
			writeError(w, logger, http.StatusConflict, unwrapUnavailable(err))
			return
		case err != nil:
			// Unreachable right now, not unauthorized.
			logger.Error("connections: write readiness check failed", "error", err, "source", source)
			writeError(w, logger, http.StatusBadGateway,
				"could not confirm this connection can perform writes — try again in a moment")
			return
		}
	}

	if err := s.deps.Connections.SetWritesEnabled(r.Context(), user.ID, source, req.Enabled); err != nil {
		if errors.Is(err, connections.ErrNoConnection) {
			writeError(w, logger, http.StatusNotFound, "no connection for that source")
			return
		}
		logger.Error("connections: set writes enabled", "error", err, "source", source)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	logger.Info("connection writes toggled", "source", source, "enabled", req.Enabled, "user_id", user.ID)
	s.handleGetConnections(w, r)
}

// unwrapUnavailable strips the sentinel prefix, leaving the user-facing sentence.
func unwrapUnavailable(err error) string {
	msg := err.Error()
	const prefix = "connections: writes unavailable: "
	if len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		return msg[len(prefix):]
	}
	return msg
}
