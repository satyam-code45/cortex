package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"cortex/internal/tools"
)

// The two read-only Gmail tools: search and get message.

const (
	// sourceGmail labels evidence produced by this package.
	sourceGmail = "gmail"

	// defaultSearchResults is used when the model omits max_results.
	defaultSearchResults = 10
	// maxSearchResults caps one search; each hit costs a metadata fetch.
	maxSearchResults = 25
)

// NewTools builds the Gmail tool set backed by c.
func NewTools(c *Client) []tools.Tool {
	return []tools.Tool{
		&searchTool{client: c},
		&getMessageTool{client: c},
	}
}

// ---------------------------------------------------------------------------
// gmail_search
// ---------------------------------------------------------------------------

type searchTool struct{ client *Client }

func (t *searchTool) Name() string { return "gmail_search" }

func (t *searchTool) Description() string {
	return "Search email using Gmail's own query syntax. Email is where anything from OUTSIDE " +
		"the company lives — a vendor announcing a slipped delivery date, a partner changing " +
		"terms, a customer escalating — along with the internal threads where decisions were " +
		"argued out before they were written down anywhere. When a ticket or a document says " +
		"something was communicated, agreed, or announced but does not say what was said, the " +
		"original is usually here.\n" +
		"WRITING THE QUERY: start with one or two distinctive words that would appear in the " +
		"message itself — a company name, a product name, a person's actual address — not a " +
		"phrase you expect to see in a subject line. Gmail matches whole words, so `subject:delay` " +
		"does NOT match \"delayed\". Never guess a sender or a domain: filter on from: only with an " +
		"address you have actually read somewhere. Operators (from:, to:, subject:, " +
		"after:/before: as YYYY/MM/DD, has:attachment) are for narrowing a search that returns too " +
		"much, not for the first attempt — an operator-heavy first query is the most common way to " +
		"get zero results from a mailbox that contains the answer. If a query with operators " +
		"returns nothing, retry with a single bare keyword before concluding anything. That caution " +
		"is about operators you invent; an operator that expresses what the user asked for belongs " +
		"in the first query.\n" +
		"WHAT THE SYNTAX CAN SAY: results come newest first. in:inbox / in:sent pick a folder (alone, " +
		"with max_results, they list the latest mail); is:unread, is:starred, has:attachment; " +
		"newer_than:2d / older_than:1m for relative time; after:/before: as YYYY/MM/DD for exact " +
		"dates; from:/to: match a display name as well as an address; subject:; OR and -word. An " +
		"empty query means in:inbox.\n" +
		"Returns one compact line per message; call gmail_get_message for the full text. One " +
		"message is rarely the whole story — a cause and the decision it led to are usually " +
		"separate messages, days apart."
}

func (t *searchTool) Schema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "A Gmail search query, e.g. subject:refunds after:2026/05/01. Use in:inbox to list the newest mail."
    },
    "max_results": {
      "type": "integer",
      "description": "Maximum messages to return (1-25, default 10)",
      "minimum": 1,
      "maximum": 25
    }
  }
}`)
}

func (t *searchTool) Execute(ctx context.Context, args json.RawMessage) (tools.Result, error) {
	var in struct {
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return tools.Result{}, fmt.Errorf("decode arguments: %w", err)
	}
	query := strings.TrimSpace(in.Query)
	if query == "" {
		// An empty query ("summarize my last 5 emails") means the newest inbox mail.
		query = "in:inbox"
	}
	limit := in.MaxResults
	if limit <= 0 {
		limit = defaultSearchResults
	}
	limit = min(limit, maxSearchResults)

	messages, unavailable, err := t.client.searchMessages(ctx, query, limit)
	if err != nil {
		return tools.Result{}, err
	}

	if len(messages) == 0 {
		// Gmail silently matches nothing on a bad operator or date, so zero
		// results often means a broken query.
		return tools.Result{
			Content: fmt.Sprintf("No messages matched the Gmail query: %s\n\n"+
				"Note: this does not establish that no such mail exists, and an empty result is "+
				"far more often a query problem than an empty mailbox.\n"+
				"- A guessed sender or domain matches nothing. If this query used from: or to: "+
				"with an address you have not actually read in a document or another message, "+
				"drop that clause entirely.\n"+
				"- Gmail matches whole words: subject:delay does not match \"delayed\". A subject "+
				"phrase you expected rather than read will usually miss.\n"+
				"- An unrecognized operator or a date that is not YYYY/MM/DD silently returns "+
				"nothing rather than erroring.\n"+
				"Retry with ONE distinctive bare keyword and no operators at all — a company "+
				"name, a product name, a surname. If that also returns nothing, the mailbox "+
				"genuinely has no such mail and you can say so.", query),
			Evidence: []tools.EvidenceItem{},
		}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%d message(s) matching `%s`:\n", len(messages), query)
	evidence := make([]tools.EvidenceItem, 0, len(messages))
	for _, msg := range messages {
		line := formatMessageLine(&msg)
		b.WriteString(line)
		b.WriteString("\n")
		evidence = append(evidence, tools.EvidenceItem{
			Source:     sourceGmail,
			ExternalID: msg.ID,
			Title:      msg.subject(),
			URL:        webURL(msg.ID),
			Snippet:    snippet(msg.Snippet),
			Timestamp:  msg.sentAt(),
		})
	}
	if len(messages) == limit {
		fmt.Fprintf(&b, "(result limit of %d reached — there may be more matches)\n", limit)
	}
	if unavailable > 0 {
		// Say so, or the model reads a short list as complete.
		fmt.Fprintf(&b, "(%d further match(es) could not be retrieved and are not shown)\n", unavailable)
	}

	return tools.Result{Content: strings.TrimRight(b.String(), "\n"), Evidence: evidence}, nil
}

func formatMessageLine(msg *message) string {
	return fmt.Sprintf("%s [%s] from: %s — %s | %s",
		msg.ID,
		formatDate(msg.sentAt()),
		msg.header("From"),
		msg.subject(),
		snippet(msg.Snippet),
	)
}

// searchMessages lists matching ids, then fetches each one's metadata (the
// list endpoint returns bare ids).
func (c *Client) searchMessages(ctx context.Context, query string, limit int) ([]message, int, error) {
	scoped, err := c.scopedQuery(query)
	if err != nil {
		return nil, 0, err
	}
	listQuery := url.Values{}
	listQuery.Set("q", scoped)
	listQuery.Set("maxResults", strconv.Itoa(limit))

	var list listResponse
	if err := c.get(ctx, "/gmail/v1/users/me/messages", listQuery, &list); err != nil {
		return nil, 0, err
	}

	messages := make([]message, 0, len(list.Messages))
	unavailable := 0
	for _, ref := range list.Messages {
		if len(messages) >= limit {
			break
		}
		msg, err := c.getMessage(ctx, ref.ID, "metadata")
		if err != nil {
			// Skip one unreadable (e.g. just-deleted) message rather than failing
			// the whole search.
			if ctx.Err() != nil {
				return nil, 0, err
			}
			unavailable++
			continue
		}
		messages = append(messages, *msg)
	}
	return messages, unavailable, nil
}

func (c *Client) getMessage(ctx context.Context, id, format string) (*message, error) {
	query := url.Values{}
	query.Set("format", format)
	if format == "metadata" {
		// Otherwise Gmail returns every header (Received:, DKIM-Signature: etc.).
		query["metadataHeaders"] = []string{"From", "To", "Subject", "Date"}
	}

	var msg message
	if err := c.get(ctx, "/gmail/v1/users/me/messages/"+url.PathEscape(id), query, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

// ---------------------------------------------------------------------------
// gmail_get_message
// ---------------------------------------------------------------------------

type getMessageTool struct{ client *Client }

func (t *getMessageTool) Name() string { return "gmail_get_message" }

func (t *getMessageTool) Description() string {
	return "Read one email in full — headers plus the plain-text body — given a message id from " +
		"gmail_search. Search returns only a one-line snippet, and the detail that matters " +
		"(the reason given, the date promised, who was copied) is in the body. Expect to read " +
		"more than one: the message announcing a problem and the message deciding what to do " +
		"about it are usually days apart and from different people, so reading only the first " +
		"leaves the question half answered."
}

func (t *getMessageTool) Schema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "message_id": {
      "type": "string",
      "description": "The message id from gmail_search, e.g. 18f2a3b4c5d6e7f8"
    }
  },
  "required": ["message_id"]
}`)
}

func (t *getMessageTool) Execute(ctx context.Context, args json.RawMessage) (tools.Result, error) {
	var in struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return tools.Result{}, fmt.Errorf("decode arguments: %w", err)
	}
	messageID, err := normalizeMessageID(in.MessageID)
	if err != nil {
		return tools.Result{}, err
	}

	msg, err := t.client.getMessage(ctx, messageID, "full")
	if err != nil {
		return tools.Result{}, err
	}

	body, fromHTML := extractBody(msg.Payload)
	if strings.TrimSpace(body) == "" {
		// Say so; an empty string reads as an empty email.
		body = "(no plain-text body could be extracted from this message; it may be an " +
			"attachment-only or calendar message)"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\n", msg.header("From"))
	if to := msg.header("To"); to != "" {
		fmt.Fprintf(&b, "To: %s\n", to)
	}
	fmt.Fprintf(&b, "Date: %s\n", formatDate(msg.sentAt()))
	fmt.Fprintf(&b, "Subject: %s\n", msg.subject())
	fmt.Fprintf(&b, "(Gmail message %s)\n", msg.ID)
	if fromHTML {
		// Flag it: HTML-extracted text is a lossy rendering.
		b.WriteString("(this message had no plain-text part; the body below was extracted from HTML)\n")
	}
	b.WriteString("\n")
	b.WriteString(body)

	return tools.Result{
		Content: b.String(),
		Evidence: []tools.EvidenceItem{{
			Source:     sourceGmail,
			ExternalID: msg.ID,
			Title:      msg.subject(),
			URL:        webURL(msg.ID),
			Snippet:    snippet(body),
			Timestamp:  msg.sentAt(),
		}},
	}, nil
}
