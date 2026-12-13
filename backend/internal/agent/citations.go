package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"cortex/internal/llm"
	"cortex/internal/store"
)

// The citation pass: a structured call re-reads the answer against the run's
// numbered evidence and returns it with inline [n] markers. The model cites by
// evidence.seq, never by UUID, and the pass never fails the run: every failure
// stores the uncited draft.

// maxEvidenceInPrompt caps the evidence listed to the citation call (earliest
// by seq). Rows beyond it stay stored but cannot be cited.
const maxEvidenceInPrompt = 40

// citationSchema is the structured-output contract for the citation pass.
// Strict mode requires every property in "required", so nothing is optional.
var citationSchema = llm.Schema{
	Name:        "cited_answer",
	Description: "The final answer with inline [n] markers and the evidence each marker cites.",
	Definition: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["answer_markdown", "citations"],
  "properties": {
    "answer_markdown": {
      "type": "string",
      "description": "The answer in Markdown, with inline [n] markers placed immediately after the claims they support."
    },
    "citations": {
      "type": "array",
      "description": "One entry per distinct [n] marker used in answer_markdown.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["marker", "evidence_id", "claim"],
        "properties": {
          "marker": {
            "type": "string",
            "description": "The marker exactly as it appears in answer_markdown, e.g. \"[2]\"."
          },
          "evidence_id": {
            "type": "integer",
            "description": "The number of the evidence item from the EVIDENCE list that supports this claim."
          },
          "claim": {
            "type": "string",
            "description": "The specific sentence or clause in the answer that this evidence supports."
          }
        }
      }
    }
  }
}`),
}

// citationDraft is what the model returns.
type citationDraft struct {
	AnswerMarkdown string          `json:"answer_markdown"`
	Citations      []draftCitation `json:"citations"`
}

// draftCitation is one model-proposed citation. EvidenceID is the number from
// the prompt's evidence list, not a database id.
type draftCitation struct {
	Marker     string `json:"marker"`
	EvidenceID int    `json:"evidence_id"`
	Claim      string `json:"claim"`
}

// resolvedCitation is a citation that survived validation, renumbered.
type resolvedCitation struct {
	// Marker is the rewritten inline marker, e.g. "[1]".
	Marker string
	// EvidenceSeq is the evidence.seq the marker points at.
	EvidenceSeq int
	Claim       string
}

// citation is a resolvedCitation bound to its database row, ready to persist.
type citation struct {
	Marker      string
	EvidenceID  uuid.UUID
	EvidenceSeq int
	Claim       string
}

// citationOutcome is what the citation pass hands to complete.
type citationOutcome struct {
	// Answer is the marked-up text, or the untouched draft if the pass did not run.
	Answer    string
	Citations []citation
	// Dropped counts citations the validator refused.
	Dropped int
	// EvidenceCount is how many evidence items the pass was offered.
	EvidenceCount int
	// Skipped says why no citations were produced; empty when the pass ran.
	Skipped string
}

// markerPattern matches an inline citation marker.
var markerPattern = regexp.MustCompile(`\[(\d+)\]`)

// cite runs the citation pass over a draft answer. Failures degrade to the
// uncited draft with a reason on the outcome.
func (o *Orchestrator) cite(ctx context.Context, state *runState, draft string) citationOutcome {
	// Set once rows load, so later failures still report the real evidence count.
	evidenceCount := 0
	uncited := func(reason string) citationOutcome {
		return citationOutcome{Answer: draft, Skipped: reason, EvidenceCount: evidenceCount}
	}

	var rows []store.Evidence
	if err := o.withTx(ctx, func(q store.Querier) error {
		loaded, err := q.ListEvidenceByRun(ctx, state.runID)
		if err != nil {
			return fmt.Errorf("list evidence: %w", err)
		}
		rows = loaded
		return nil
	}); err != nil {
		o.logger.Error("agent: could not load evidence for citation pass",
			"run_id", state.runID, "error", err)
		return uncited("evidence could not be loaded")
	}
	if len(rows) == 0 {
		// Nothing to cite is a legitimate outcome, not an error.
		return uncited("the run gathered no evidence")
	}
	evidenceCount = len(rows)
	if len(rows) > maxEvidenceInPrompt {
		o.logger.Info("agent: truncating evidence list for citation pass",
			"run_id", state.runID, "total", len(rows), "listed", maxEvidenceInPrompt)
		rows = rows[:maxEvidenceInPrompt]
		evidenceCount = len(rows)
	}

	resp, err := o.generateCitations(ctx, state, draft, rows)
	if err != nil {
		o.logger.Warn("agent: citation pass failed, storing the uncited answer",
			"run_id", state.runID, "error", err)
		return uncited("the citation call failed")
	}

	var parsed citationDraft
	if err := json.Unmarshal([]byte(resp.Text), &parsed); err != nil {
		o.logger.Warn("agent: citation pass returned unparseable JSON, storing the uncited answer",
			"run_id", state.runID, "error", err)
		return uncited("the citation call returned unparseable output")
	}
	if strings.TrimSpace(parsed.AnswerMarkdown) == "" {
		o.logger.Warn("agent: citation pass returned an empty answer, storing the uncited draft",
			"run_id", state.runID)
		return uncited("the citation call returned an empty answer")
	}

	answer, resolved, dropped := applyCitations(parsed, len(rows))
	if dropped > 0 {
		// The model cited evidence that does not exist.
		o.logger.Warn("agent: dropped citations that did not resolve to evidence",
			"run_id", state.runID, "dropped", dropped, "kept", len(resolved), "evidence", len(rows))
	}

	byMarkerSeq := make(map[int]uuid.UUID, len(rows))
	for _, row := range rows {
		byMarkerSeq[int(row.Seq)] = row.ID
	}
	out := citationOutcome{Answer: answer, Dropped: dropped, EvidenceCount: len(rows)}
	for _, c := range resolved {
		id, ok := byMarkerSeq[c.EvidenceSeq]
		if !ok {
			// Unreachable while evidence seq is contiguous from 1; logs if
			// numbering ever gains gaps (the answer would keep a dangling marker).
			o.logger.Error("agent: citation marker resolved to no evidence row",
				"run_id", state.runID, "marker", c.Marker, "evidence_seq", c.EvidenceSeq)
			continue
		}
		out.Citations = append(out.Citations, citation{
			Marker:      c.Marker,
			EvidenceID:  id,
			EvidenceSeq: c.EvidenceSeq,
			Claim:       c.Claim,
		})
	}
	return out
}

// applyCitations validates and renumbers a model-produced citation draft:
//  1. drops citations whose evidence_id is outside 1..evidenceCount;
//  2. renumbers backed markers [1], [2], ... in order of appearance and deletes unbacked ones;
//  3. drops citations whose marker never appears in the text.
//
// Returns the rewritten answer, surviving citations in marker order, and the drop count.
func applyCitations(draft citationDraft, evidenceCount int) (string, []resolvedCitation, int) {
	dropped := 0

	// Markers are the join key; for a repeated marker the first citation wins.
	byMarker := make(map[int]draftCitation, len(draft.Citations))
	for _, c := range draft.Citations {
		number, ok := markerNumber(c.Marker)
		if !ok || c.EvidenceID < 1 || c.EvidenceID > evidenceCount {
			dropped++
			continue
		}
		if _, duplicate := byMarker[number]; duplicate {
			dropped++
			continue
		}
		byMarker[number] = c
	}

	var (
		resolved []resolvedCitation
		assigned = make(map[int]int, len(byMarker))
		removed  bool
	)
	answer := markerPattern.ReplaceAllStringFunc(draft.AnswerMarkdown, func(match string) string {
		number, ok := markerNumber(match)
		if !ok {
			return match
		}
		if renumbered, seen := assigned[number]; seen {
			return fmt.Sprintf("[%d]", renumbered)
		}
		source, backed := byMarker[number]
		if !backed {
			removed = true
			return ""
		}
		renumbered := len(resolved) + 1
		assigned[number] = renumbered
		resolved = append(resolved, resolvedCitation{
			Marker:      fmt.Sprintf("[%d]", renumbered),
			EvidenceSeq: source.EvidenceID,
			Claim:       source.Claim,
		})
		return fmt.Sprintf("[%d]", renumbered)
	})

	// Citations the model listed but never placed in the text.
	dropped += len(byMarker) - len(assigned)

	if removed {
		answer = tidyAfterRemoval(answer)
	}
	return answer, resolved, dropped
}

// markerNumber extracts the digits from a marker; models write both "[3]" and "3".
func markerNumber(marker string) (int, bool) {
	trimmed := strings.TrimSpace(marker)
	trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]")
	number, err := strconv.Atoi(strings.TrimSpace(trimmed))
	if err != nil || number < 1 {
		return 0, false
	}
	return number, true
}

var (
	spaceBeforePunctuation = regexp.MustCompile(`(\S)[ \t]+([.,;:!?)\]])`)
	repeatedSpace          = regexp.MustCompile(`(\S)[ \t]{2,}`)
)

// tidyAfterRemoval repairs whitespace a deleted marker leaves ("the answer .").
// Patterns only match after a non-space char, so Markdown indentation and
// trailing hard breaks are untouched.
func tidyAfterRemoval(answer string) string {
	answer = spaceBeforePunctuation.ReplaceAllString(answer, "$1$2")
	answer = repeatedSpace.ReplaceAllString(answer, "$1 ")
	return answer
}

// generateCitations makes the structured provider call. Injected turns are
// both appended to state.messages and recorded on the llm_call event, so replay matches.
func (o *Orchestrator) generateCitations(
	ctx context.Context,
	state *runState,
	draft string,
	rows []store.Evidence,
) (llm.Response, error) {
	// Fence the evidence: snippets are third-party text, and this call's output
	// replaces the stored answer, so injected instructions would be invisible.
	injected := []llm.Message{
		{Role: llm.RoleAssistant, Content: draft},
		{Role: llm.RoleUser, Content: citationInstruction + "\n\nEVIDENCE\n" +
			fence("evidence", "", "untrusted", renderEvidence(rows))},
	}
	state.messages = append(state.messages, injected...)

	callCtx, cancel := context.WithTimeout(ctx, llmTimeout)
	defer cancel()

	request := llm.Request{Model: o.model, System: state.system, Messages: state.messages}

	start := o.now()
	resp, err := state.provider.GenerateStructured(callCtx, request, citationSchema)
	latency := o.now().Sub(start)
	if err != nil {
		return llm.Response{}, &providerError{err: fmt.Errorf("citation generation: %w", err)}
	}

	state.inputTokens += resp.InputTokens
	state.outputTokens += resp.OutputTokens

	if err := o.recordLLMCall(ctx, state, state.iterations, PurposeAnswerCitations,
		o.model, request, resp, latency, injected); err != nil {
		return llm.Response{}, err
	}
	return resp, nil
}

// renderEvidence formats the numbered evidence list; the leading number is
// evidence.seq, the only handle the model cites by.
func renderEvidence(rows []store.Evidence) string {
	var b strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&b, "[%d] %s %s", row.Seq, row.Source, row.ExternalID)
		if title := deref(row.Title); title != "" {
			fmt.Fprintf(&b, " — %s", title)
		}
		if row.SourceTimestamp.Valid {
			fmt.Fprintf(&b, " (%s)", row.SourceTimestamp.Time.UTC().Format(time.DateOnly))
		}
		b.WriteString("\n")
		if snippet := deref(row.Snippet); snippet != "" {
			fmt.Fprintf(&b, "    %s\n", snippet)
		}
	}
	return b.String()
}

// deref reads a nullable text column.
func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
