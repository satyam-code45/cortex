package jobs

import (
	"testing"
	"time"
)

// River's default JobTimeout (1 minute) is shorter than a multi-hop run; keep
// it explicit.
func TestJobTimeoutIsNotRiverDefault(t *testing.T) {
	const riverDefault = time.Minute
	if jobTimeout <= riverDefault {
		t.Fatalf("jobTimeout = %s, must exceed River's %s default", jobTimeout, riverDefault)
	}
	// A dozen 90s LLM calls must fit.
	if want := 10 * time.Minute; jobTimeout < want {
		t.Errorf("jobTimeout = %s, want at least %s to fit a full-length run", jobTimeout, want)
	}
}
