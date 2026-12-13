package gmail

import (
	"encoding/base64"
	"html"
	"io"
	"mime/quotedprintable"
	"regexp"
	"strings"
)

// MIME extraction: prefer text/plain anywhere in the tree, fall back to
// stripped text/html, never return attachment bytes.

// maxBodyRunes caps an extracted body; long threads would bloat the context.
const maxBodyRunes = 8000

func headerValue(headers []messageHeader, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return strings.TrimSpace(h.Value)
		}
	}
	return ""
}

// extractBody returns the best plain-text body and whether it was derived
// from (lossy) stripped HTML.
func extractBody(payload *messagePart) (body string, fromHTML bool) {
	if payload == nil {
		return "", false
	}
	if plain := findPart(payload, "text/plain"); plain != "" {
		return truncateRunes(plain, maxBodyRunes), false
	}
	if htmlBody := findPart(payload, "text/html"); htmlBody != "" {
		return truncateRunes(stripHTML(htmlBody), maxBodyRunes), true
	}
	return "", false
}

// findPart searches the part tree depth-first for the first part of the given
// MIME type that carries inline content.
func findPart(part *messagePart, mimeType string) string {
	if part == nil {
		return ""
	}
	// Skip attachments, even text/plain ones: they are not the body.
	if part.Filename == "" && strings.HasPrefix(strings.ToLower(part.MimeType), mimeType) {
		if decoded := decodePartBody(part); strings.TrimSpace(decoded) != "" {
			return decoded
		}
	}
	for i := range part.Parts {
		if found := findPart(&part.Parts[i], mimeType); found != "" {
			return found
		}
	}
	return ""
}

func decodePartBody(part *messagePart) string {
	if part.Body == nil || part.Body.Data == "" {
		return ""
	}
	raw, err := base64.URLEncoding.WithPadding(base64.NoPadding).
		DecodeString(strings.TrimRight(part.Body.Data, "="))
	if err != nil {
		// Some clients emit standard base64 with +/ instead of -_.
		raw, err = base64.StdEncoding.DecodeString(part.Body.Data)
		if err != nil {
			return ""
		}
	}
	return maybeDecodeQuotedPrintable(string(raw), headerValue(part.Headers, "Content-Transfer-Encoding"))
}

// softLineBreak matches a quoted-printable soft line break, which decoded
// text effectively never contains.
var softLineBreak = regexp.MustCompile(`=\r?\n`)

// maybeDecodeQuotedPrintable decodes quoted-printable only when the text still
// looks encoded. Gmail usually decodes already but keeps the original header,
// so a soft line break is required as corroboration.
func maybeDecodeQuotedPrintable(text, encoding string) string {
	if !strings.EqualFold(strings.TrimSpace(encoding), "quoted-printable") {
		return text
	}
	if !softLineBreak.MatchString(text) {
		return text
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(text)))
	if err != nil {
		return text
	}
	return string(decoded)
}

var (
	// scriptOrStyle matches blocks whose contents are code, not prose.
	scriptOrStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	// blockBreak matches tags that end a visual line.
	blockBreak = regexp.MustCompile(`(?i)<(br|/p|/div|/tr|/h[1-6]|/li)\s*/?>`)
	// anyTag matches whatever markup is left.
	anyTag = regexp.MustCompile(`(?s)<[^>]*>`)
	// manyBlankLines matches three or more consecutive newlines.
	manyBlankLines = regexp.MustCompile(`\n{3,}`)
)

// stripHTML renders an HTML body as rough plain text. Not a parser: the model
// only needs the words and unescaped entities.
func stripHTML(input string) string {
	text := scriptOrStyle.ReplaceAllString(input, " ")
	text = blockBreak.ReplaceAllString(text, "\n")
	text = anyTag.ReplaceAllString(text, "")
	text = html.UnescapeString(text)
	// Normalize U+00A0 to a plain space.
	text = strings.ReplaceAll(text, " ", " ")

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(strings.Join(strings.Fields(line), " "))
	}
	return strings.TrimSpace(manyBlankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// truncateRunes caps text at n runes, with a marker so the model knows the
// thread is incomplete.
func truncateRunes(text string, n int) string {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) <= n {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:n])) + "\n\n[message truncated]"
}
