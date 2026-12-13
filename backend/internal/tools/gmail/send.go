package gmail

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"cortex/internal/tools"
)

// Sending real mail (unlike InsertMessage), gated by its own OAuth scope and
// human approval.

// OutgoingMessage is a fully resolved message to send; nothing is derived at
// send time.
type OutgoingMessage struct {
	// From is shown on the approval card; Gmail overwrites it with the account.
	From string
	To   []string
	Cc   []string

	Subject string
	Body    string

	// ThreadID places the message in an existing thread; empty starts a new one.
	ThreadID string
	// InReplyTo and References thread the reply for other mail clients;
	// threadId only groups it in our own mailbox.
	InReplyTo  string
	References string
}

type sendRequest struct {
	Raw      string `json:"raw"`
	ThreadID string `json:"threadId,omitempty"`
}

// Send delivers a message and returns its new message and thread ids.
func (c *Client) Send(ctx context.Context, msg OutgoingMessage) (messageID, threadID string, err error) {
	raw, err := buildOutgoing(msg, time.Now())
	if err != nil {
		return "", "", err
	}

	var sent message
	body := sendRequest{
		Raw:      base64.URLEncoding.EncodeToString([]byte(raw)),
		ThreadID: msg.ThreadID,
	}
	if err := c.postRaw(ctx, "/gmail/v1/users/me/messages/send", nil, body, &sent); err != nil {
		return "", "", fmt.Errorf("send message: %w", err)
	}
	return sent.ID, sent.ThreadID, nil
}

type draftRequest struct {
	Message sendRequest `json:"message"`
}

// CreateDraft saves a message to the Drafts folder and returns the draft id and
// the id of the message inside it. Nothing is sent.
func (c *Client) CreateDraft(ctx context.Context, msg OutgoingMessage) (draftID, messageID string, err error) {
	raw, err := buildOutgoing(msg, time.Now())
	if err != nil {
		return "", "", err
	}

	var created struct {
		ID      string  `json:"id"`
		Message message `json:"message"`
	}
	body := draftRequest{Message: sendRequest{
		Raw:      base64.URLEncoding.EncodeToString([]byte(raw)),
		ThreadID: msg.ThreadID,
	}}
	if err := c.postRaw(ctx, "/gmail/v1/users/me/drafts", nil, body, &created); err != nil {
		return "", "", fmt.Errorf("create draft: %w", err)
	}
	return created.ID, created.Message.ID, nil
}

// ReplyContext is what a message being replied to contributes to the reply.
type ReplyContext struct {
	// ThreadID is the thread to send into.
	ThreadID string
	// MessageID is the original's Message-ID, used as the reply's In-Reply-To.
	MessageID string
	// References is the original's References chain plus its Message-ID.
	References string
	// Subject is the original subject.
	Subject string
	// To is the original's sender.
	To string
}

// LookupReplyContext reads the threading facts off a message. Called at
// proposal time so the approved payload fully determines what is sent.
func (c *Client) LookupReplyContext(ctx context.Context, messageID string) (*ReplyContext, error) {
	id, err := normalizeMessageID(messageID)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("format", "metadata")
	query["metadataHeaders"] = []string{"Message-ID", "References", "Subject", "From"}

	var msg message
	if err := c.get(ctx, "/gmail/v1/users/me/messages/"+url.PathEscape(id), query, &msg); err != nil {
		return nil, fmt.Errorf("look up message %s: %w", id, err)
	}

	rfcID := msg.header("Message-ID")
	references := strings.TrimSpace(msg.header("References"))
	switch {
	case rfcID == "":
		// Nothing to thread against; the reply starts its own chain.
		references = ""
	case references == "":
		references = rfcID
	default:
		references = references + " " + rfcID
	}

	return &ReplyContext{
		ThreadID:   msg.ThreadID,
		MessageID:  rfcID,
		References: references,
		Subject:    msg.header("Subject"),
		To:         msg.header("From"),
	}, nil
}

// buildOutgoing renders an OutgoingMessage as a raw MIME message.
func buildOutgoing(msg OutgoingMessage, now time.Time) (string, error) {
	to := joinAddresses(msg.To)
	if to == "" {
		return "", fmt.Errorf("gmail: a message needs at least one recipient: %w", tools.ErrInvalidArgument)
	}
	if strings.TrimSpace(msg.From) == "" {
		return "", fmt.Errorf("gmail: a message needs a sender: %w", tools.ErrInvalidArgument)
	}

	body := strings.ReplaceAll(msg.Body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", encodeAddress(msg.From))
	fmt.Fprintf(&b, "To: %s\r\n", to)
	if cc := joinAddresses(msg.Cc); cc != "" {
		fmt.Fprintf(&b, "Cc: %s\r\n", cc)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", msg.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", now.Format(time.RFC1123Z))
	if inReplyTo := strings.TrimSpace(msg.InReplyTo); inReplyTo != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\n", inReplyTo)
	}
	if references := strings.TrimSpace(msg.References); references != "" {
		fmt.Fprintf(&b, "References: %s\r\n", references)
	}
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

// joinAddresses renders an address list as a MIME header value, encoding each
// display name and dropping blanks.
func joinAddresses(addresses []string) string {
	encoded := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if trimmed := strings.TrimSpace(address); trimmed != "" {
			encoded = append(encoded, encodeAddress(trimmed))
		}
	}
	return strings.Join(encoded, ", ")
}

// ParseRecipients validates and normalizes a recipient list.
func ParseRecipients(field string, addresses []string) ([]string, error) {
	out := make([]string, 0, len(addresses))
	for _, address := range addresses {
		trimmed := strings.TrimSpace(address)
		if trimmed == "" {
			continue
		}
		parsed, err := mail.ParseAddress(trimmed)
		if err != nil {
			return nil, fmt.Errorf("gmail: %s contains %q, which is not a valid email address: %w",
				field, trimmed, tools.ErrInvalidArgument)
		}
		out = append(out, parsed.String())
	}
	return out, nil
}

// AddressDomain returns the lowercased domain of an address.
func AddressDomain(address string) (string, error) {
	parsed, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil {
		return "", fmt.Errorf("gmail: %q is not a valid email address: %w", address, tools.ErrInvalidArgument)
	}
	at := strings.LastIndex(parsed.Address, "@")
	if at < 0 || at == len(parsed.Address)-1 {
		return "", fmt.Errorf("gmail: %q has no domain: %w", address, tools.ErrInvalidArgument)
	}
	return strings.ToLower(parsed.Address[at+1:]), nil
}
