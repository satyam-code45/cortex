package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"cortex/internal/agent"
	"cortex/internal/auth"
	"cortex/internal/store"
)

// SSE stream for GET /api/runs/{id}/events. Polls run_events instead of
// LISTEN/NOTIFY: rows are durable anyway, 400ms is invisible next to LLM calls,
// and it works for runs on another process's worker. Vars so tests can shorten them.
var (
	ssePollInterval = 400 * time.Millisecond
	// Heartbeat keeps proxies and EventSource from treating the stream as idle.
	sseHeartbeatInterval = 15 * time.Second
	// sseMaxStreamAge caps a stream that never reaches a terminal event.
	sseMaxStreamAge = 5 * time.Minute
)

// handleRunEvents streams a run's events as SSE. The id field is the run_events
// seq, so a reconnect's Last-Event-ID resumes from there. Closes after
// run_finished or run_failed.
func (s *Server) handleRunEvents(w http.ResponseWriter, r *http.Request) {
	logger := s.deps.Logger

	runID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, logger, http.StatusBadRequest, "run id must be a UUID")
		return
	}

	// Ownership before SSE headers, so a foreign run still gets a JSON 404.
	q := store.New(s.deps.DB)
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, logger, http.StatusInternalServerError, "failed to open event stream")
		return
	}
	run, err := q.GetAgentRunForUser(r.Context(), store.GetAgentRunForUserParams{
		ID:     runID,
		UserID: user.ID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, logger, http.StatusNotFound, "run not found")
			return
		}
		logger.Error("events: failed to load run", "run_id", runID, "error", err)
		writeError(w, logger, http.StatusInternalServerError, "failed to open event stream")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		// Without per-event flushes nothing would arrive until the run ended.
		logger.Error("events: response writer does not support flushing")
		writeError(w, logger, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	lastSeq := lastEventID(r)

	// A terminal run gains no more events, so drain and close. awaiting_approval is
	// treated the same: a decision can take hours, and the client reopens a stream
	// after posting one (replaying from seq 0, which it dedupes).
	runSettled := run.Status == "completed" || run.Status == "failed" ||
		run.Status == agent.RunStatusAwaitingApproval
	if run.Status == agent.RunStatusAwaitingApproval {
		// Unless an approved action is executing: its outcome is still to come.
		busy, err := actionsInFlight(r.Context(), q, runID)
		if err != nil {
			logger.Error("events: failed to count in-flight actions", "run_id", runID, "error", err)
			writeError(w, logger, http.StatusInternalServerError, "internal error")
			return
		}
		runSettled = !busy
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	// Stop nginx-style proxies from buffering.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Caps the stream, not the run; clients reconnect with Last-Event-ID.
	ctx, cancel := context.WithTimeout(r.Context(), sseMaxStreamAge)
	defer cancel()

	poll := time.NewTicker(ssePollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		events, err := q.ListRunEventsByRunAfterSeq(ctx, store.ListRunEventsByRunAfterSeqParams{
			AgentRunID: runID,
			Seq:        lastSeq,
		})
		if err != nil {
			// Headers already sent, so an error can only end the stream.
			if ctx.Err() == nil {
				logger.Error("events: failed to list run events", "run_id", runID, "error", err)
			}
			return
		}
		for _, event := range events {
			if err := writeSSEEvent(w, event); err != nil {
				logger.Warn("events: client write failed", "run_id", runID, "error", err)
				return
			}
			lastSeq = event.Seq
			if event.Type == agent.EventRunFinished || event.Type == agent.EventRunFailed {
				flusher.Flush()
				return
			}
			if event.Type == agent.EventRunPaused {
				// A pause ends the stream unless an approved action is still running.
				busy, err := actionsInFlight(ctx, q, runID)
				if err != nil || !busy {
					flusher.Flush()
					return
				}
			}
		}
		if len(events) > 0 {
			flusher.Flush()
		}
		if runSettled {
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-heartbeat.C:
			// Comment line: ignored by EventSource, but keeps traffic on the wire.
			if _, err := fmt.Fprint(w, ": hb\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func actionsInFlight(ctx context.Context, q store.Querier, runID uuid.UUID) (bool, error) {
	n, err := q.CountInFlightActionsByRun(ctx, runID)
	return n > 0, err
}

// lastEventID reads the Last-Event-ID header EventSource sends on reconnect;
// 0 if absent or invalid.
func lastEventID(r *http.Request) int32 {
	raw := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if raw == "" {
		return 0
	}
	seq, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || seq < 0 {
		return 0
	}
	return int32(seq)
}

// writeSSEEvent renders one run_events row in SSE wire format. Each line is
// prefixed separately so a stray newline can't desync the stream.
func writeSSEEvent(w http.ResponseWriter, event store.RunEvent) error {
	var b strings.Builder
	fmt.Fprintf(&b, "id: %d\n", event.Seq)
	fmt.Fprintf(&b, "event: %s\n", event.Type)
	for _, line := range strings.Split(string(event.Payload), "\n") {
		fmt.Fprintf(&b, "data: %s\n", line)
	}
	b.WriteString("\n")
	_, err := fmt.Fprint(w, b.String())
	return err
}
