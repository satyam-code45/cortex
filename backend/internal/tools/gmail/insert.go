package gmail

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Message insertion, used only by the seeder. Fixtures are inserted rather
// than sent so Gmail keeps their Date header and the timeline stays real.

// Gmail's system label ids are literal strings, unlike user label ids.
const (
	// LabelInbox makes a message reachable by an ordinary search; without it
	// only `in:anywhere` finds an inserted message.
	LabelInbox = "INBOX"
	// LabelUnread makes a seeded fixture read like newly arrived mail.
	LabelUnread = "UNREAD"
	// A fixture in trash or spam is treated as absent, so re-seeding repairs it.
	LabelTrash = "TRASH"
	LabelSpam  = "SPAM"
)

// FixtureLabelIDs returns the labels every seeded fixture must carry. INBOX
// is always included, or search cannot see the message.
func FixtureLabelIDs(fixtureLabelID string) []string {
	ids := []string{LabelInbox, LabelUnread}
	if strings.TrimSpace(fixtureLabelID) != "" {
		ids = append(ids, fixtureLabelID)
	}
	return ids
}

// FixtureMessage is one seeded email.
type FixtureMessage struct {
	From    string
	To      string
	Cc      string
	Subject string
	Date    time.Time
	Body    string
}

type insertRequest struct {
	Raw      string   `json:"raw"`
	LabelIDs []string `json:"labelIds,omitempty"`
}

// InsertMessage places a message directly in the mailbox, dated by its own Date
// header, and returns the new message id.
func (c *Client) InsertMessage(ctx context.Context, msg FixtureMessage, labelIDs []string) (string, error) {
	raw, err := BuildRFC5322(msg)
	if err != nil {
		return "", err
	}

	query := url.Values{}
	// Otherwise Gmail dates the message "now", ignoring its Date header.
	query.Set("internalDateSource", "dateHeader")

	body := insertRequest{
		Raw:      base64.URLEncoding.EncodeToString([]byte(raw)),
		LabelIDs: labelIDs,
	}

	var inserted message
	if err := c.postRaw(ctx, "/gmail/v1/users/me/messages", query, body, &inserted); err != nil {
		return "", err
	}
	return inserted.ID, nil
}

// BuildRFC5322 renders a fixture as a single text/plain MIME message,
// 7bit when the body is ASCII and base64 otherwise.
func BuildRFC5322(msg FixtureMessage) (string, error) {
	if strings.TrimSpace(msg.From) == "" || strings.TrimSpace(msg.To) == "" {
		return "", fmt.Errorf("gmail: fixture %q needs both From and To", msg.Subject)
	}
	date := msg.Date
	if date.IsZero() {
		return "", fmt.Errorf("gmail: fixture %q has no date; an undated fixture cannot anchor a timeline", msg.Subject)
	}

	body := strings.ReplaceAll(msg.Body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", encodeAddress(msg.From))
	fmt.Fprintf(&b, "To: %s\r\n", encodeAddress(msg.To))
	if strings.TrimSpace(msg.Cc) != "" {
		fmt.Fprintf(&b, "Cc: %s\r\n", encodeAddress(msg.Cc))
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", msg.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", date.Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n")

	if isASCII(body) {
		b.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		b.WriteString(body)
	} else {
		b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		encoded := base64.StdEncoding.EncodeToString([]byte(body))
		for start := 0; start < len(encoded); start += 76 {
			b.WriteString(encoded[start:min(start+76, len(encoded))])
			b.WriteString("\r\n")
		}
	}
	return b.String(), nil
}

// encodeAddress RFC 2047-encodes only the display name; Gmail rejects an
// encoded-word inside the angle brackets.
func encodeAddress(address string) string {
	trimmed := strings.TrimSpace(address)
	open := strings.LastIndex(trimmed, "<")
	if open <= 0 || !strings.HasSuffix(trimmed, ">") {
		return trimmed
	}
	name := strings.Trim(strings.TrimSpace(trimmed[:open]), `"`)
	if name == "" || isASCII(name) {
		return trimmed
	}
	return mime.QEncoding.Encode("utf-8", name) + " " + trimmed[open:]
}

func isASCII(text string) bool {
	for i := range len(text) {
		if text[i] > 127 {
			return false
		}
	}
	return true
}

// EnsureLabel returns the id of the named label, creating it when absent.
func (c *Client) EnsureLabel(ctx context.Context, name string) (string, error) {
	var list labelListResponse
	if err := c.get(ctx, "/gmail/v1/users/me/labels", nil, &list); err != nil {
		return "", err
	}
	for _, label := range list.Labels {
		if strings.EqualFold(label.Name, name) {
			return label.ID, nil
		}
	}

	body := map[string]string{
		"name":                  name,
		"labelListVisibility":   "labelShow",
		"messageListVisibility": "show",
	}
	var created labelResponse
	if err := c.postRaw(ctx, "/gmail/v1/users/me/labels", nil, body, &created); err != nil {
		return "", fmt.Errorf("create label %q: %w", name, err)
	}
	return created.ID, nil
}

// SeededMessage is what FindBySubject reports about an already-present fixture.
type SeededMessage struct {
	// ID is the Gmail message id.
	ID string
	// InInbox reports whether an ordinary search can reach the message.
	InInbox bool
}

// FindBySubject reports whether a message with this exact subject exists, so
// re-seeding does not duplicate (insert is not idempotent). It searches
// in:anywhere but ignores trash and spam, which Gmail keeps for 30 days.
func (c *Client) FindBySubject(ctx context.Context, subject string) (*SeededMessage, bool, error) {
	// Gmail has no escape syntax inside a quoted phrase, so strip quotes; the
	// exact subject is compared below.
	scoped, err := c.scopedQuery(`in:anywhere subject:"` + strings.ReplaceAll(subject, `"`, " ") + `"`)
	if err != nil {
		return nil, false, err
	}
	query := url.Values{}
	query.Set("q", scoped)
	query.Set("maxResults", "5")
	query.Set("includeSpamTrash", "true")

	var list listResponse
	if err := c.get(ctx, "/gmail/v1/users/me/messages", query, &list); err != nil {
		return nil, false, err
	}
	// subject: matches words, not the exact string.
	for _, ref := range list.Messages {
		msg, err := c.getMessage(ctx, ref.ID, "metadata")
		if err != nil {
			return nil, false, err
		}
		if !strings.EqualFold(strings.TrimSpace(msg.subject()), strings.TrimSpace(subject)) {
			continue
		}
		if slices.Contains(msg.LabelIDs, LabelTrash) || slices.Contains(msg.LabelIDs, LabelSpam) {
			// Thrown away: treat it as gone.
			continue
		}
		{
			return &SeededMessage{
				ID:      msg.ID,
				InInbox: slices.Contains(msg.LabelIDs, LabelInbox),
			}, true, nil
		}
	}
	return nil, false, nil
}

type profileResponse struct {
	EmailAddress string `json:"emailAddress"`
}

// UserEmail returns the address of the authenticated mailbox. The seeder
// substitutes it for {{me}} in the fixtures.
func (c *Client) UserEmail(ctx context.Context) (string, error) {
	var profile profileResponse
	if err := c.get(ctx, "/gmail/v1/users/me/profile", nil, &profile); err != nil {
		return "", err
	}
	if profile.EmailAddress == "" {
		return "", fmt.Errorf("gmail: the profile endpoint returned no address")
	}
	return profile.EmailAddress, nil
}

// CountMatching reports how many messages a query returns (up to 50) without
// fetching them. The seeder uses it to check fixtures are searchable.
func (c *Client) CountMatching(ctx context.Context, query string) (int, error) {
	scoped, err := c.scopedQuery(query)
	if err != nil {
		return 0, err
	}
	q := url.Values{}
	q.Set("q", scoped)
	q.Set("maxResults", "50")

	var list listResponse
	if err := c.get(ctx, "/gmail/v1/users/me/messages", q, &list); err != nil {
		return 0, err
	}
	return len(list.Messages), nil
}
