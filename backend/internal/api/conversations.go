package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"cortex/internal/auth"
	"cortex/internal/store"
)

// conversationResponse is one row of the GET /api/conversations body.
type conversationResponse struct {
	ID        uuid.UUID `json:"id"`
	Title     *string   `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// ActiveRunID is the run still in progress (or awaiting approval), so a
	// reopened page can reattach.
	ActiveRunID *uuid.UUID `json:"active_run_id,omitempty"`
}

// messageResponse is one row of the GET /api/conversations/{id}/messages body.
// AgentRunID links an assistant message to its run trace (for citations).
type messageResponse struct {
	ID         uuid.UUID  `json:"id"`
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	AgentRunID *uuid.UUID `json:"agent_run_id"`
	CreatedAt  time.Time  `json:"created_at"`
}

// handleListConversations lists the user's conversations, newest-updated first.
func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	ctx := r.Context()

	q := store.New(s.deps.DB)
	user, ok := auth.UserFrom(ctx)
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "failed to list conversations")
		return
	}

	conversations, err := q.ListConversationsByUser(ctx, user.ID)
	if err != nil {
		logger.Error("conversations: failed to list conversations", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to list conversations")
		return
	}

	active, err := q.ListActiveRunsByUser(ctx, user.ID)
	if err != nil {
		logger.Error("conversations: failed to list active runs", "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to list conversations")
		return
	}
	// Newest run first, so the first one seen per conversation wins.
	activeRun := make(map[uuid.UUID]uuid.UUID, len(active))
	for _, r := range active {
		if _, seen := activeRun[r.ConversationID]; !seen {
			activeRun[r.ConversationID] = r.ID
		}
	}

	// Never null: return [] for no conversations.
	out := make([]conversationResponse, 0, len(conversations))
	for _, c := range conversations {
		resp := conversationResponse{
			ID:        c.ID,
			Title:     c.Title,
			CreatedAt: c.CreatedAt.Time.UTC(),
			UpdatedAt: c.UpdatedAt.Time.UTC(),
		}
		if id, ok := activeRun[c.ID]; ok {
			resp.ActiveRunID = &id
		}
		out = append(out, resp)
	}
	writeJSON(w, logger, http.StatusOK, out)
}

// handleListConversationMessages lists one conversation's messages in order.
// 404 for both unknown and not-owned ids, so existence isn't leaked.
func (s *Server) handleListConversationMessages(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger
	ctx := r.Context()

	conversationID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, logger, http.StatusBadRequest, "conversation id must be a UUID")
		return
	}

	q := store.New(s.deps.DB)
	user, ok := auth.UserFrom(ctx)
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "failed to list messages")
		return
	}

	// Ownership check before listing.
	if _, err := q.GetConversation(ctx, store.GetConversationParams{
		ID:     conversationID,
		UserID: user.ID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, logger, http.StatusNotFound, "conversation not found")
			return
		}
		logger.Error("messages: failed to load conversation",
			"conversation_id", conversationID, "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to list messages")
		return
	}

	messages, err := q.ListMessagesByConversation(ctx, conversationID)
	if err != nil {
		logger.Error("messages: failed to list messages",
			"conversation_id", conversationID, "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to list messages")
		return
	}

	out := make([]messageResponse, 0, len(messages))
	for _, m := range messages {
		out = append(out, messageResponse{
			ID:         m.ID,
			Role:       m.Role,
			Content:    m.Content,
			AgentRunID: m.AgentRunID,
			CreatedAt:  m.CreatedAt.Time.UTC(),
		})
	}
	writeJSON(w, logger, http.StatusOK, out)
}
