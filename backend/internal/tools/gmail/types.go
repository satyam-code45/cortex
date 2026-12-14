package gmail

import (
	"fmt"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cortex/internal/tools"
)

// Gmail REST response shapes, narrowed to the fields Crossread reads.

type messageHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type messageBody struct {
	Size int    `json:"size"`
	Data string `json:"data"`
	// AttachmentID replaces Data for large content. Never followed.
	AttachmentID string `json:"attachmentId"`
}

type messagePart struct {
	PartID   string          `json:"partId"`
	MimeType string          `json:"mimeType"`
	Filename string          `json:"filename"`
	Headers  []messageHeader `json:"headers"`
	Body     *messageBody    `json:"body"`
	Parts    []messagePart   `json:"parts"`
}

type message struct {
	ID       string   `json:"id"`
	ThreadID string   `json:"threadId"`
	LabelIDs []string `json:"labelIds"`
	Snippet  string   `json:"snippet"`
	// InternalDate is Gmail's receipt time in epoch milliseconds, as a string.
	InternalDate string       `json:"internalDate"`
	Payload      *messagePart `json:"payload"`
}

type messageRef struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
}

type listResponse struct {
	Messages           []messageRef `json:"messages"`
	NextPageToken      string       `json:"nextPageToken"`
	ResultSizeEstimate int          `json:"resultSizeEstimate"`
}

type labelResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type labelListResponse struct {
	Labels []labelResponse `json:"labels"`
}

func (m *message) header(name string) string {
	if m.Payload == nil {
		return ""
	}
	return headerValue(m.Payload.Headers, name)
}

// subject returns the message subject, or a stand-in when it has none.
func (m *message) subject() string {
	if s := m.header("Subject"); s != "" {
		return s
	}
	return "(no subject)"
}

// sentAt returns when the message was received, preferring Gmail's
// internalDate over the sender-written Date header.
func (m *message) sentAt() *time.Time {
	if ms, err := strconv.ParseInt(strings.TrimSpace(m.InternalDate), 10, 64); err == nil && ms > 0 {
		when := time.UnixMilli(ms).UTC()
		return &when
	}
	if parsed := parseMailDate(m.header("Date")); parsed != nil {
		return parsed
	}
	return nil
}

// parseMailDate parses a Date header, returning nil when absent or unparseable.
func parseMailDate(value string) *time.Time {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	parsed, err := mail.ParseDate(trimmed)
	if err != nil {
		return nil
	}
	return &parsed
}

// formatDate renders a timestamp as a bare date.
func formatDate(when *time.Time) string {
	if when == nil {
		return "unknown"
	}
	return when.Format("2006-01-02")
}

// messageIDPattern matches a Gmail message id. Ids go into request paths, so
// they are validated, not just escaped.
var messageIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{1,32}$`)

// normalizeMessageID validates a message id.
func normalizeMessageID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if !messageIDPattern.MatchString(trimmed) {
		// ErrInvalidArgument stops the loop retrying.
		return "", fmt.Errorf("%q is not a valid Gmail message id; expected the hexadecimal id "+
			"gmail_search returns for every result, e.g. 18f2a3b4c5d6e7f8: %w", id, tools.ErrInvalidArgument)
	}
	return trimmed, nil
}

// webURL is the human-facing URL for a message, used in citations.
func webURL(messageID string) string {
	return "https://mail.google.com/mail/u/0/#all/" + messageID
}

// snippet shortens text for an EvidenceItem.
func snippet(text string) string { return tools.Snippet(text) }
