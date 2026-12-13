package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"cortex/internal/auth"
	"cortex/internal/connections"
	"cortex/internal/llm"
	"cortex/internal/store"
)

// errLLMKeyRequired maps to 409 {"error":"llm_key_required"}; the frontend routes it to settings.
var errLLMKeyRequired = errors.New("llm key required")

// errRunLimitExceeded means the user hit RUNS_PER_USER_PER_HOUR; mapped to 429.
var errRunLimitExceeded = errors.New("run limit exceeded")

// errNoSourcesConnected means no connections and no demo workspace; maps to
// 409 {"error":"no_sources_connected"}, routed to Connections.
var errNoSourcesConnected = errors.New("no sources connected")

const (
	// maxTitleRunes caps the conversation title derived from the first message.
	maxTitleRunes = 80

	// maxRequestBytes caps the body before it is read into memory.
	maxRequestBytes = 64 << 10

	// maxMessageRunes caps a message. It is replayed to the model on every later
	// turn and loop iteration, so size is a recurring cost.
	maxMessageRunes = 8000

	statusPending = "pending"
)

type chatRequest struct {
	ConversationID string `json:"conversation_id"`
	Message        string `json:"message"`
	// Sources limits the question to some of jira, notion, gmail. Absent means all.
	Sources []string `json:"sources"`
}

// chatResponse has no answer field: runs are long, so the client polls the run.
type chatResponse struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	RunID          uuid.UUID `json:"run_id"`
}

// handleChat records a question and queues an agent run for it.
// POST /api/chat {"conversation_id"?, "message"} -> 202 {"conversation_id","run_id"}
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	ctx := r.Context()

	// JSON content type forces a CORS preflight, so other sites can't POST here
	// and spend LLM money.
	if !hasJSONContentType(r) {
		writeError(w, logger, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, logger, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, logger, http.StatusBadRequest, "invalid JSON body")
		return
	}
	message := strings.TrimSpace(req.Message)
	if message == "" {
		writeError(w, logger, http.StatusBadRequest, "message is required")
		return
	}
	if utf8.RuneCountInString(message) > maxMessageRunes {
		writeError(w, logger, http.StatusBadRequest,
			fmt.Sprintf("message must be at most %d characters", maxMessageRunes))
		return
	}

	// A pointer, so an explicit all-zero UUID 404s instead of starting a new conversation.
	var conversationID *uuid.UUID
	if req.ConversationID != "" {
		id, err := uuid.Parse(req.ConversationID)
		if err != nil {
			writeError(w, logger, http.StatusBadRequest, "conversation_id must be a UUID")
			return
		}
		if id == uuid.Nil {
			writeError(w, logger, http.StatusBadRequest, "conversation_id must not be the zero UUID")
			return
		}
		conversationID = &id
	}

	sources, err := normalizeSources(req.Sources)
	if err != nil {
		writeError(w, logger, http.StatusBadRequest, err.Error())
		return
	}

	queued, err := s.enqueueRun(ctx, conversationID, message, sources)
	if err != nil {
		var notFound *conversationNotFoundError
		switch {
		case errors.As(err, &notFound):
			writeError(w, logger, http.StatusNotFound, "conversation not found")
		case errors.Is(err, errLLMKeyRequired):
			// The frontend routes this exact body to settings.
			writeError(w, logger, http.StatusConflict, "llm_key_required")
		case errors.Is(err, errNoSourcesConnected):
			// The frontend routes this exact body to Connections.
			writeError(w, logger, http.StatusConflict, "no_sources_connected")
		case errors.Is(err, errRunLimitExceeded):
			writeError(w, logger, http.StatusTooManyRequests,
				fmt.Sprintf("run limit reached (%d per hour) — try again later", s.deps.RunsPerUserPerHour))
		default:
			logger.Error("chat: failed to enqueue run", "error", err)
			writeError(w, logger, http.StatusInternalServerError, "failed to enqueue run")
		}
		return
	}

	logger.Info("chat: run enqueued",
		"run_id", queued.runID, "conversation_id", queued.conversationID)
	writeJSON(w, logger, http.StatusAccepted, chatResponse{
		ConversationID: queued.conversationID,
		RunID:          queued.runID,
	})
}

type queuedRun struct {
	conversationID uuid.UUID
	runID          uuid.UUID
}

// conversationNotFoundError reports a conversation_id that does not exist or
// does not belong to the current user.
type conversationNotFoundError struct {
	id uuid.UUID
}

func (e *conversationNotFoundError) Error() string {
	return fmt.Sprintf("conversation %s not found", e.id)
}

// enqueueRun stores the question and queues its job in one transaction, so there
// is never a run without a job or a job pointing at a rolled-back run.
func (s *Server) enqueueRun(ctx context.Context, conversationID *uuid.UUID, message string, sources []string) (queuedRun, error) {
	tx, err := s.deps.DB.Begin(ctx)
	if err != nil {
		return queuedRun{}, fmt.Errorf("begin transaction: %w", err)
	}
	// WithoutCancel: if pgx can't send ROLLBACK it kills the connection.
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op once the tx is committed

	q := store.New(tx)

	user, ok := auth.UserFrom(ctx)
	if !ok {
		return queuedRun{}, errors.New("no authenticated user in context")
	}

	// Fail fast on a missing key so nothing is created; the worker still decrypts
	// at execution time.
	if _, err := q.GetUserLLMKey(ctx, user.ID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return queuedRun{}, errLLMKeyRequired
		}
		return queuedRun{}, fmt.Errorf("check llm key: %w", err)
	}

	// Same fail-fast when there is nothing to search.
	if s.deps.Connections != nil {
		hasSources, err := s.deps.Connections.HasSources(ctx, user.ID)
		if err != nil {
			return queuedRun{}, fmt.Errorf("check connected sources: %w", err)
		}
		if !hasSources {
			return queuedRun{}, errNoSourcesConnected
		}
	}

	// Per-user limit: runs also spend our Jira/Notion/Gmail quotas. Not serializable,
	// so concurrent requests can both pass at N-1; fine for a courtesy limit.
	if s.deps.RunsPerUserPerHour > 0 {
		count, err := q.CountUserRunsSince(ctx, store.CountUserRunsSinceParams{
			UserID:    user.ID,
			CreatedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour).UTC(), Valid: true},
		})
		if err != nil {
			return queuedRun{}, fmt.Errorf("count user runs: %w", err)
		}
		if count >= int64(s.deps.RunsPerUserPerHour) {
			return queuedRun{}, errRunLimitExceeded
		}
	}

	var conversation store.Conversation
	if conversationID == nil {
		title := truncateRunes(message, maxTitleRunes)
		conversation, err = q.CreateConversation(ctx, store.CreateConversationParams{
			UserID: user.ID,
			Title:  &title,
		})
		if err != nil {
			return queuedRun{}, fmt.Errorf("create conversation: %w", err)
		}
	} else {
		conversation, err = q.GetConversation(ctx, store.GetConversationParams{
			ID:     *conversationID,
			UserID: user.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return queuedRun{}, &conversationNotFoundError{id: *conversationID}
		}
		if err != nil {
			return queuedRun{}, fmt.Errorf("get conversation: %w", err)
		}
	}

	if _, err := q.InsertMessage(ctx, store.InsertMessageParams{
		ConversationID: conversation.ID,
		Role:           string(llm.RoleUser),
		Content:        message,
	}); err != nil {
		return queuedRun{}, fmt.Errorf("insert user message: %w", err)
	}

	model := s.deps.Model
	run, err := q.InsertAgentRun(ctx, store.InsertAgentRunParams{
		ConversationID: conversation.ID,
		Query:          message,
		Status:         statusPending,
		Model:          &model,
		Sources:        sources,
	})
	if err != nil {
		return queuedRun{}, fmt.Errorf("insert agent run: %w", err)
	}

	if err := s.deps.Enqueuer.EnqueueAgentRun(ctx, tx, run.ID); err != nil {
		return queuedRun{}, fmt.Errorf("enqueue agent run: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return queuedRun{}, fmt.Errorf("commit transaction: %w", err)
	}
	return queuedRun{conversationID: conversation.ID, runID: run.ID}, nil
}

// normalizeSources validates and sorts/dedupes the chosen sources. nil means
// every source; an empty list is refused.
func normalizeSources(in []string) ([]string, error) {
	if in == nil {
		return nil, nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if !connections.ValidSource(s) {
			return nil, fmt.Errorf("unknown source %q: use jira, notion or gmail", s)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("sources must name at least one of jira, notion or gmail")
	}
	slices.Sort(out)
	return out, nil
}

// truncateRunes shortens s to at most max runes, adding an ellipsis if cut.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max])) + "…"
}
