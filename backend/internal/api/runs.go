package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"cortex/internal/auth"
	"cortex/internal/store"
)

// runResponse is the GET /api/runs/{id} body. Answer and Error are null until
// the run finishes.
type runResponse struct {
	RunID          uuid.UUID `json:"run_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	Status         string    `json:"status"`
	Answer         *string   `json:"answer"`
	Error          *string   `json:"error"`
	Model          *string   `json:"model,omitempty"`
	LatencyMS      *int32    `json:"latency_ms,omitempty"`
	InputTokens    *int32    `json:"input_tokens,omitempty"`
	OutputTokens   *int32    `json:"output_tokens,omitempty"`
}

// handleGetRun reports one agent run's state; clients poll it after POST
// /api/chat until completed or failed.
func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	ctx := r.Context()

	runID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, logger, http.StatusBadRequest, "run id must be a UUID")
		return
	}

	q := store.New(s.deps.DB)

	user, ok := auth.UserFrom(ctx)
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "failed to load run")
		return
	}

	// Ownership is part of the lookup (conversation join): run ids are caller-supplied.
	run, err := q.GetAgentRunForUser(ctx, store.GetAgentRunForUserParams{
		ID:     runID,
		UserID: user.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, logger, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		logger.Error("runs: failed to load run", "run_id", runID, "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to load run")
		return
	}

	writeJSON(w, logger, http.StatusOK, runResponse{
		RunID:          run.ID,
		ConversationID: run.ConversationID,
		Status:         run.Status,
		Answer:         run.Answer,
		Error:          run.Error,
		Model:          run.Model,
		LatencyMS:      run.LatencyMs,
		InputTokens:    run.InputTokens,
		OutputTokens:   run.OutputTokens,
	})
}
