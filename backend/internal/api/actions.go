package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"cortex/internal/actions"
	"cortex/internal/agent"
	"cortex/internal/auth"
	"cortex/internal/store"
	"cortex/internal/tools"
)

// Approval endpoints: the only path by which a write happens.
// Ownership is enforced in the SQL predicate, never only in Go. Approving does not
// perform the write: it records the decision and queues a job in one transaction.

const maxActionListLimit = 200

const defaultActionListLimit = 50

// actionResponse is one action as the API reports it. Both payloads are sent in
// full so the UI can show proposed beside approved.
type actionResponse struct {
	ID              uuid.UUID       `json:"id"`
	AgentRunID      uuid.UUID       `json:"agent_run_id"`
	Source          string          `json:"source"`
	Action          string          `json:"action"`
	Status          string          `json:"status"`
	ProposedPayload json.RawMessage `json:"proposed_payload"`
	FinalPayload    json.RawMessage `json:"final_payload,omitempty"`
	RejectReason    string          `json:"reject_reason,omitempty"`
	Result          json.RawMessage `json:"result,omitempty"`
	Error           string          `json:"error,omitempty"`
	ProposedAt      time.Time       `json:"proposed_at"`
	DecidedAt       *time.Time      `json:"decided_at,omitempty"`
	ExecutedAt      *time.Time      `json:"executed_at,omitempty"`
	DecidedBy       *uuid.UUID      `json:"decided_by,omitempty"`
	// Edited is computed, so the UI never diffs two JSON documents.
	Edited bool `json:"edited"`
	// Editable uses the same TTL the approve query enforces.
	Editable bool `json:"editable"`
}

// handleListActions serves GET /api/actions, the audit view.
func (s *Server) handleListActions(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	limit := defaultActionListLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeError(w, logger, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = min(parsed, maxActionListLimit)
	}

	rows, err := store.New(s.deps.DB).ListAgentActionsForUser(r.Context(), store.ListAgentActionsForUserParams{
		UserID: user.ID,
		Limit:  int32(limit),
	})
	if err != nil {
		logger.Error("actions: list", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	out := make([]actionResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.actionResponse(row))
	}
	writeJSON(w, logger, http.StatusOK, map[string]any{"actions": out})
}

type approveRequest struct {
	// FinalPayload replaces the proposal. Absent means approve as proposed.
	FinalPayload json.RawMessage `json:"final_payload"`
}

func (s *Server) handleApproveAction(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := s.requireHuman(w, r)
	if !ok {
		return
	}
	// An empty body means "approve as proposed", so the content type is only
	// checked when something was sent.
	if r.Header.Get("Content-Type") != "" && !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "expected application/json")
		return
	}
	actionID, ok := s.actionID(w, r)
	if !ok {
		return
	}

	// io.EOF is fine (empty body). Don't gate on ContentLength: it is -1 for
	// chunked requests and would drop an edited payload.
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req approveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Not racy: the approve UPDATE re-checks status in its own predicate.
	existing, err := store.New(s.deps.DB).GetAgentActionForUser(r.Context(), store.GetAgentActionForUserParams{
		ID:     actionID,
		UserID: user.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Same answer as someone else's row, so existence doesn't leak.
		writeError(w, logger, http.StatusNotFound, "no such action")
		return
	}
	if err != nil {
		logger.Error("actions: load for approve", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	final := existing.ProposedPayload
	if len(req.FinalPayload) > 0 {
		// Must be an object: anything else would only fail to decode after approval.
		if !isJSONObject(req.FinalPayload) {
			writeError(w, logger, http.StatusBadRequest, "final_payload must be a JSON object")
			return
		}
		final = req.FinalPayload
	}

	// Tx managed by hand because the job row must be enqueued inside it, so the
	// write becomes executable only when the approval commits.
	decided, err := s.approveInTx(r, actionID, user.ID, final)
	if errors.Is(err, pgx.ErrNoRows) {
		s.reportUndecidable(r, w, actionID, user.ID)
		return
	}
	if err != nil {
		logger.Error("actions: approve", "error", err, "action_id", actionID)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	logger.Info("action approved", "action_id", actionID, "run_id", decided.AgentRunID,
		"action", decided.Action, "edited", payloadEdited(decided))
	writeJSON(w, logger, http.StatusOK, s.actionResponse(decided))
}

// approveInTx records the approval and queues the write in one transaction.
func (s *Server) approveInTx(
	r *http.Request,
	actionID, userID uuid.UUID,
	final json.RawMessage,
) (store.AgentAction, error) {
	ctx := r.Context()

	tx, err := s.deps.DB.Begin(ctx)
	if err != nil {
		return store.AgentAction{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	q := store.New(tx)
	row, err := q.ApproveAgentAction(ctx, store.ApproveAgentActionParams{
		ID:           actionID,
		UserID:       userID,
		FinalPayload: final,
		DecidedBy:    &userID,
		// A cutoff, so age and status are checked in one predicate.
		ProposedAt: pgtype.Timestamptz{
			Time:  actions.Cutoff(s.deps.ActionTTL, time.Now().UTC()),
			Valid: true,
		},
	})
	if err != nil {
		return store.AgentAction{}, err
	}

	if err := agent.RecordActionDecided(ctx, q, row.AgentRunID, row.ID, row.Action,
		row.Status, "", &userID, row.DecidedAt.Time, payloadEdited(row)); err != nil {
		return store.AgentAction{}, err
	}
	if err := s.deps.Enqueuer.EnqueueExecuteWrite(ctx, tx, actionID); err != nil {
		return store.AgentAction{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.AgentAction{}, fmt.Errorf("commit transaction: %w", err)
	}
	return row, nil
}

type rejectRequest struct {
	Reason string `json:"reason"`
}

// handleRejectAction serves POST /api/actions/{id}/reject. The reason is
// required because it is what the agent is told.
func (s *Server) handleRejectAction(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	user, ok := s.requireHuman(w, r)
	if !ok {
		return
	}
	// A rejection always has a reason, so a JSON body is required.
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "expected application/json")
		return
	}
	actionID, ok := s.actionID(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req rejectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeError(w, logger, http.StatusBadRequest, "reason is required — the agent is told why, so it can answer without this action")
		return
	}

	// Ownership first, so reject can't probe for other users' actions.
	if _, err := store.New(s.deps.DB).GetAgentActionForUser(r.Context(), store.GetAgentActionForUserParams{
		ID:     actionID,
		UserID: user.ID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, logger, http.StatusNotFound, "no such action")
			return
		}
		logger.Error("actions: load for reject", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	decided, err := s.rejectInTx(r, actionID, user.ID, reason)
	if errors.Is(err, pgx.ErrNoRows) {
		s.reportUndecidable(r, w, actionID, user.ID)
		return
	}
	if err != nil {
		logger.Error("actions: reject", "error", err, "action_id", actionID)
		writeError(w, logger, http.StatusInternalServerError, "internal error")
		return
	}

	logger.Info("action rejected", "action_id", actionID, "run_id", decided.AgentRunID)
	writeJSON(w, logger, http.StatusOK, s.actionResponse(decided))
}

// rejectInTx records the rejection and, if nothing else on the run is
// outstanding, queues its continuation in the same transaction.
func (s *Server) rejectInTx(
	r *http.Request,
	actionID, userID uuid.UUID,
	reason string,
) (store.AgentAction, error) {
	ctx := r.Context()

	tx, err := s.deps.DB.Begin(ctx)
	if err != nil {
		return store.AgentAction{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	q := store.New(tx)
	row, err := q.RejectAgentAction(ctx, store.RejectAgentActionParams{
		ID:           actionID,
		UserID:       userID,
		RejectReason: &reason,
		DecidedBy:    &userID,
	})
	if err != nil {
		return store.AgentAction{}, err
	}
	if err := agent.RecordActionDecided(ctx, q, row.AgentRunID, row.ID, row.Action,
		row.Status, reason, &userID, row.DecidedAt.Time, false); err != nil {
		return store.AgentAction{}, err
	}

	// Count and enqueue inside this tx so the rejection is included and visible to
	// the resume job. The run lock stops two concurrent settlements from each
	// seeing the other as outstanding and neither resuming the run.
	if _, err := q.LockAgentRunForSettlement(ctx, row.AgentRunID); err != nil {
		return store.AgentAction{}, fmt.Errorf("lock run for settlement: %w", err)
	}
	unsettled, err := q.CountUnsettledActionsByRun(ctx, row.AgentRunID)
	if err != nil {
		return store.AgentAction{}, fmt.Errorf("count unsettled actions: %w", err)
	}
	if unsettled == 0 {
		if err := s.deps.Enqueuer.EnqueueResumeRun(ctx, tx, row.AgentRunID); err != nil {
			return store.AgentAction{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return store.AgentAction{}, fmt.Errorf("commit transaction: %w", err)
	}
	return row, nil
}

// reportUndecidable explains why a decision matched no row: already decided or
// expired.
func (s *Server) reportUndecidable(r *http.Request, w http.ResponseWriter, actionID, userID uuid.UUID) {
	logger := s.deps.Logger

	row, err := store.New(s.deps.DB).GetAgentActionForUser(r.Context(), store.GetAgentActionForUserParams{
		ID:     actionID,
		UserID: userID,
	})
	if err != nil {
		writeError(w, logger, http.StatusNotFound, "no such action")
		return
	}

	if row.Status == actions.StatusPending {
		// Still pending, so the age check refused it. Mark it expired so a later clock
		// skew or larger ACTION_TTL can't make it decidable again.
		if err := s.expireStale(r, actionID); err != nil {
			// The refusal stands and nothing was queued; only bookkeeping failed.
			logger.Error("actions: mark refused approval expired", "error", err, "action_id", actionID)
		}
		writeError(w, logger, http.StatusConflict,
			"this request expired before it was decided, so it can no longer be carried out")
		return
	}
	writeError(w, logger, http.StatusConflict,
		fmt.Sprintf("this request has already been decided (%s)", row.Status))
}

// expireStale marks an overdue proposal expired and releases its run, doing the
// same steps as the hourly sweep (which only scans pending rows), so the run
// isn't left stuck in awaiting_approval. ErrNoRows means someone else decided it.
func (s *Server) expireStale(r *http.Request, actionID uuid.UUID) error {
	ctx := r.Context()

	tx, err := s.deps.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once committed

	q := store.New(tx)
	row, err := q.ExpireAgentAction(ctx, actionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("expire proposal: %w", err)
	}
	if err := agent.RecordActionFailed(ctx, q, row.AgentRunID, row.ID, row.Action,
		actions.ExpiredObservation); err != nil {
		return err
	}

	// Serialized per run, same as the rejection path.
	if _, err := q.LockAgentRunForSettlement(ctx, row.AgentRunID); err != nil {
		return fmt.Errorf("lock run for settlement: %w", err)
	}
	unsettled, err := q.CountUnsettledActionsByRun(ctx, row.AgentRunID)
	if err != nil {
		return fmt.Errorf("count unsettled actions: %w", err)
	}
	if unsettled == 0 {
		if err := s.deps.Enqueuer.EnqueueResumeRun(ctx, tx, row.AgentRunID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// requireHuman refuses the static operator token on decision endpoints. A write
// must be approved by a person who saw the payload; the shared machine token
// would let a script approve its own proposals.
func (s *Server) requireHuman(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, s.deps.Logger, http.StatusInternalServerError, "internal error")
		return auth.User{}, false
	}
	if user.Machine {
		s.deps.Logger.Warn("refused a write decision made with the operator token",
			"path", r.URL.Path)
		writeError(w, s.deps.Logger, http.StatusForbidden,
			"a write can only be approved or declined by a signed-in person, "+
				"not with the operator API token")
		return auth.User{}, false
	}
	return user, true
}

func (s *Server) actionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, s.deps.Logger, http.StatusBadRequest, "action id must be a uuid")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) actionResponse(row store.AgentAction) actionResponse {
	out := actionResponse{
		ID:              row.ID,
		AgentRunID:      row.AgentRunID,
		Source:          row.Source,
		Action:          row.Action,
		Status:          row.Status,
		ProposedPayload: json.RawMessage(row.ProposedPayload),
		ProposedAt:      row.ProposedAt.Time,
		DecidedBy:       row.DecidedBy,
		Edited:          payloadEdited(row),
	}
	if len(row.FinalPayload) > 0 {
		out.FinalPayload = json.RawMessage(row.FinalPayload)
	}
	if len(row.Result) > 0 {
		out.Result = json.RawMessage(row.Result)
	}
	if row.RejectReason != nil {
		out.RejectReason = *row.RejectReason
	}
	if row.Error != nil {
		out.Error = *row.Error
	}
	if row.DecidedAt.Valid {
		decided := row.DecidedAt.Time
		out.DecidedAt = &decided
	}
	if row.ExecutedAt.Valid {
		executed := row.ExecutedAt.Time
		out.ExecutedAt = &executed
	}
	out.Editable = row.Status == actions.StatusPending &&
		!actions.Expired(row.ProposedAt.Time, s.deps.ActionTTL, time.Now().UTC())
	return out
}

// payloadEdited reports whether a human changed the payload before approving.
// Compared canonically, so key order and whitespace don't count as edits.
func payloadEdited(row store.AgentAction) bool {
	if len(row.FinalPayload) == 0 {
		return false
	}
	proposed, err := tools.CanonicalJSON(row.ProposedPayload)
	if err != nil {
		return false
	}
	final, err := tools.CanonicalJSON(row.FinalPayload)
	if err != nil {
		return false
	}
	return proposed != final
}

func isJSONObject(raw json.RawMessage) bool {
	var out map[string]any
	return json.Unmarshal(raw, &out) == nil
}
