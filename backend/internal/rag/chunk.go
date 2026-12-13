// Package rag holds the indexed half of retrieval: embedding source documents
// into pgvector and the tool that searches them. Live tools answer current
// state; semantic search answers what was written or decided.
package rag

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	// DefaultChunkTokens is the target size of one chunk: small enough to be about
	// one thing, large enough to carry a whole argument.
	DefaultChunkTokens = 500

	// DefaultOverlapTokens is how much of the previous chunk each chunk repeats
	// (10%), so facts split across a boundary stay retrievable.
	DefaultOverlapTokens = 50

	// charsPerToken is the estimator's ratio; see EstimateTokens.
	charsPerToken = 4
)

// Chunk is one embeddable slice of a document.
type Chunk struct {
	Index   int
	Content string
}

// EstimateTokens approximates the token count of a string at four characters
// per token (no tokenizer dependency). It is the single definition the chunker
// enforces its caps against.
func EstimateTokens(text string) int {
	runes := len([]rune(text))
	if runes == 0 {
		return 0
	}
	return (runes + charsPerToken - 1) / charsPerToken
}

// ChunkText splits text into overlapping chunks of at most maxTokens, packing
// whole paragraphs and splitting oversized ones at word boundaries.
//
// Every chunk, overlap included, satisfies EstimateTokens <= maxTokens: the
// overlap is reserved from the budget up front, since an oversized chunk fails
// the whole indexing run. overlapTokens is clamped below maxTokens.
func ChunkText(text string, maxTokens, overlapTokens int) []Chunk {
	if maxTokens <= 0 {
		maxTokens = DefaultChunkTokens
	}
	if overlapTokens < 0 {
		overlapTokens = 0
	}
	if overlapTokens >= maxTokens {
		overlapTokens = maxTokens / 2
	}

	normalized := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if normalized == "" {
		return nil
	}

	maxChars := maxTokens * charsPerToken
	overlapChars := overlapTokens * charsPerToken

	// bodyMax is what a chunk may hold besides its overlap prefix. Always positive:
	// the clamp above keeps overlapChars <= maxChars/2.
	bodyMax := maxChars - overlapChars - separatorRunes

	var (
		chunks       []Chunk
		current      []string
		currentChars int
		carry        string
	)

	flush := func() {
		if len(current) == 0 {
			return
		}
		content := strings.Join(current, paragraphSeparator)
		if carry != "" {
			content = carry + paragraphSeparator + content
		}
		chunks = append(chunks, Chunk{Index: len(chunks), Content: content})
		carry = tailWords(content, overlapChars)
		current = nil
		currentChars = 0
	}

	for _, segment := range segments(normalized, bodyMax) {
		size := len([]rune(segment))
		separator := 0
		if len(current) > 0 {
			separator = separatorRunes
		}
		if currentChars+separator+size > bodyMax {
			flush()
			separator = 0
		}
		current = append(current, segment)
		currentChars += separator + size
	}
	flush()

	return chunks
}

// paragraphSeparator joins packed segments, matching what they were split on.
const paragraphSeparator = "\n\n"

// separatorRunes is the separator length in runes, the unit all budgets use.
var separatorRunes = len([]rune(paragraphSeparator))

// blankLine matches a paragraph break, tolerating trailing spaces.
var blankLine = regexp.MustCompile(`\n[ \t]*\n`)

// segments breaks text into pieces that each fit in maxChars: whole paragraphs
// when they fit, else word-boundary splits.
func segments(text string, maxChars int) []string {
	var out []string
	for _, block := range blankLine.Split(text, -1) {
		paragraph := strings.TrimSpace(block)
		if paragraph == "" {
			continue
		}
		if len([]rune(paragraph)) <= maxChars {
			out = append(out, paragraph)
			continue
		}
		out = append(out, splitWords(paragraph, maxChars)...)
	}
	return out
}

// splitWords breaks an over-long paragraph at whitespace. A single word longer
// than the budget (URL, base64) is hard-cut: an oversized chunk fails the
// embedding call.
func splitWords(paragraph string, maxChars int) []string {
	var (
		pieces  []string
		current strings.Builder
		count   int
	)
	emit := func() {
		if count > 0 {
			pieces = append(pieces, current.String())
			current.Reset()
			count = 0
		}
	}

	for _, word := range strings.FieldsFunc(paragraph, unicode.IsSpace) {
		for _, part := range cutRunes(word, maxChars) {
			size := len([]rune(part))
			separator := 0
			if count > 0 {
				separator = 1
			}
			if count+separator+size > maxChars {
				emit()
				separator = 0
			}
			if separator > 0 {
				current.WriteByte(' ')
			}
			current.WriteString(part)
			count += separator + size
		}
	}
	emit()
	return pieces
}

// cutRunes slices s into runs of at most n runes, returning s unchanged when it
// already fits.
func cutRunes(s string, n int) []string {
	runes := []rune(s)
	if len(runes) <= n {
		return []string{s}
	}
	var out []string
	for len(runes) > n {
		out = append(out, string(runes[:n]))
		runes = runes[n:]
	}
	if len(runes) > 0 {
		out = append(out, string(runes))
	}
	return out
}

// tailWords returns the last chars runes of text, snapped forward to a word
// boundary (forward, so the overlap never exceeds its allowance).
func tailWords(text string, chars int) string {
	if chars <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= chars {
		return strings.TrimSpace(text)
	}

	tail := string(runes[len(runes)-chars:])
	if idx := strings.IndexFunc(tail, unicode.IsSpace); idx >= 0 {
		tail = tail[idx:]
	}
	return strings.TrimSpace(tail)
}
