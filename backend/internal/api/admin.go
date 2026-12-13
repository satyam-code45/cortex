package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"cortex/internal/auth"
)

const maxAdminBodyBytes = 1 << 12

// indexRequest is the optional POST /api/admin/index body.
type indexRequest struct {
	// Source names one source to reindex. Empty means all of them.
	Source string `json:"source"`
}

type indexResponse struct {
	Queued []string `json:"queued"`
}

// handleAdminIndex queues a reindex of the vector store (all sources, or the
// one named in the body) for the River workers. Admin only: bearer token or
// ADMIN_EMAILS session.
func (s *Server) handleAdminIndex(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger

	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}
	if !user.IsAdmin {
		writeError(w, logger, http.StatusForbidden, "admin access required")
		return
	}

	if s.deps.Enqueuer == nil || len(s.deps.IndexSources) == 0 {
		writeError(w, logger, http.StatusServiceUnavailable, "indexing is not configured on this server")
		return
	}

	// Require a JSON content type even with no body: it forces a CORS preflight,
	// so a page can't CSRF a bodyless form at localhost and queue crawls.
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}

	requested, ok := decodeIndexRequest(w, r, logger)
	if !ok {
		return
	}

	sources := s.deps.IndexSources
	if requested != "" {
		if !slices.Contains(sources, requested) {
			writeError(w, logger, http.StatusBadRequest,
				"unknown source "+requested+"; expected one of "+strings.Join(s.deps.IndexSources, ", "))
			return
		}
		sources = []string{requested}
	}

	queued := make([]string, 0, len(sources))
	for _, source := range sources {
		if err := s.deps.Enqueuer.EnqueueIndexSource(r.Context(), source); err != nil {
			logger.Error("admin: failed to queue indexing", "source", source, "error", err)
			// Partial success is a failure: a 202 listing two of three sources reads as done.
			writeError(w, logger, http.StatusInternalServerError, "failed to queue indexing")
			return
		}
		queued = append(queued, source)
	}

	logger.Info("admin: queued indexing", "sources", strings.Join(queued, ", "))
	writeJSON(w, logger, http.StatusAccepted, indexResponse{Queued: queued})
}

// decodeIndexRequest reads the optional body, writing the error response itself.
// The bool reports whether the caller should continue.
func decodeIndexRequest(w http.ResponseWriter, r *http.Request, logger *slog.Logger) (string, bool) {
	if r.Body == nil || r.ContentLength == 0 {
		return "", true
	}

	var body indexRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxAdminBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(body.Source)), true
}
