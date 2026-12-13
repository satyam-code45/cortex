package api

import "time"

// SetSSETimingsForTest overrides the SSE timings and returns a restore func.
// Callers must not run in parallel.
func SetSSETimingsForTest(poll, heartbeat, maxAge time.Duration) (restore func()) {
	prevPoll := ssePollInterval
	prevHeartbeat := sseHeartbeatInterval
	prevMaxAge := sseMaxStreamAge
	ssePollInterval, sseHeartbeatInterval, sseMaxStreamAge = poll, heartbeat, maxAge
	return func() {
		ssePollInterval, sseHeartbeatInterval, sseMaxStreamAge = prevPoll, prevHeartbeat, prevMaxAge
	}
}
