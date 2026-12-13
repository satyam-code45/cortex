package eval

import (
	"fmt"
	"strings"

	"cortex/internal/store"
)

// Metric keys. Citation accuracy is split into mechanical source overlap and
// judged snippet support, so a regression names its half.
const (
	MetricCorrectness     = "correctness"
	MetricFaithfulness    = "faithfulness"
	MetricCitationSources = "citation_sources"
	MetricCitationSupport = "citation_support"
	MetricEfficiency      = "efficiency"
)

// MetricNames is the fixed reporting order.
var MetricNames = []string{
	MetricCorrectness,
	MetricFaithfulness,
	MetricCitationSources,
	MetricCitationSupport,
	MetricEfficiency,
}

// MetricResult is one graded metric for one case.
type MetricResult struct {
	Pass bool `json:"pass"`
	// Detail is the judge's reasoning or the unmatched sources.
	Detail string `json:"detail,omitempty"`
	// Err is set when grading itself failed, kept apart from a quality verdict.
	Err string `json:"error,omitempty"`
}

// MatchSources splits expected sources into found and missing. A match is a
// case-insensitive substring of an evidence row's external_id, title, or URL.
func MatchSources(expected []string, evidence []store.Evidence) (matched, missing []string) {
	for _, want := range expected {
		needle := strings.ToLower(strings.TrimSpace(want))
		found := false
		for _, e := range evidence {
			if evidenceMatches(needle, e) {
				found = true
				break
			}
		}
		if found {
			matched = append(matched, want)
		} else {
			missing = append(missing, want)
		}
	}
	return matched, missing
}

// evidenceMatches reports whether one evidence row carries the needle.
func evidenceMatches(needle string, e store.Evidence) bool {
	if needle == "" {
		return false
	}
	if strings.Contains(strings.ToLower(e.ExternalID), needle) {
		return true
	}
	if e.Title != nil && strings.Contains(strings.ToLower(*e.Title), needle) {
		return true
	}
	if e.Url != nil && strings.Contains(strings.ToLower(*e.Url), needle) {
		return true
	}
	return false
}

// GradeSourceOverlap passes when every expected source matched some evidence.
// Negative cases pass vacuously.
func GradeSourceOverlap(c Case, evidence []store.Evidence) MetricResult {
	if len(c.ExpectedSources) == 0 {
		return MetricResult{Pass: true, Detail: "no expected sources"}
	}
	matched, missing := MatchSources(c.ExpectedSources, evidence)
	if len(missing) > 0 {
		return MetricResult{
			Pass: false,
			Detail: fmt.Sprintf("matched %d/%d expected sources; missing: %s",
				len(matched), len(c.ExpectedSources), strings.Join(missing, "; ")),
		}
	}
	return MetricResult{
		Pass:   true,
		Detail: fmt.Sprintf("matched all %d expected sources", len(matched)),
	}
}

// GradeEfficiency passes when the run stayed within its tool-call budget.
func GradeEfficiency(c Case, toolCalls int) MetricResult {
	if toolCalls > c.MaxToolCalls {
		return MetricResult{
			Pass:   false,
			Detail: fmt.Sprintf("%d tool calls, budget %d", toolCalls, c.MaxToolCalls),
		}
	}
	return MetricResult{
		Pass:   true,
		Detail: fmt.Sprintf("%d tool calls, budget %d", toolCalls, c.MaxToolCalls),
	}
}
