package gmail_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"cortex/internal/tools"
	"cortex/internal/tools/gmail"
)

const pathDrafts = "/gmail/v1/users/me/drafts"

func TestTheDraftToolExistsOnlyWithTheComposeScope(t *testing.T) {
	f := newFakeGmail(t, map[string]*route{})
	client := f.client(testQueryScope)

	if n := len(gmail.NewWriteTools(client, gmail.WriteConfig{})); n != 1 {
		t.Errorf("without CanDraft: %d write tools, want only the send tool", n)
	}
	if n := len(gmail.NewWriters(client, gmail.WriteConfig{})); n != 1 {
		t.Errorf("without CanDraft: %d writers, want only the send writer", n)
	}

	set := gmail.NewWriteTools(client, gmail.WriteConfig{CanDraft: true})
	if len(set) != 2 || set[1].Name() != "gmail_create_draft" {
		t.Fatalf("with CanDraft: tools = %v, want send and gmail_create_draft", toolNames(set))
	}
	if _, ok := set[1].(tools.Proposing); !ok {
		t.Error("gmail_create_draft is not marked as proposing a write")
	}
	writers := gmail.NewWriters(client, gmail.WriteConfig{CanDraft: true})
	if len(writers) != 2 || writers[1].Action() != "gmail.draft" {
		t.Fatalf("with CanDraft: writers do not include gmail.draft")
	}
}

func TestCreateDraftProposesWithoutTouchingTheMailbox(t *testing.T) {
	f := newFakeGmail(t, map[string]*route{})
	tool := gmail.NewWriteTools(f.client(testQueryScope), gmail.WriteConfig{Sender: "satyam@vantage.test", CanDraft: true})[1]

	result, err := tool.Execute(context.Background(), json.RawMessage(`{
		"to": ["ines@vantage.test"],
		"subject": "Launch date",
		"body_markdown": "The launch moves to the 14th."
	}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := len(f.requestsTo(pathDrafts)) + len(f.requestsTo(pathSend)); got != 0 {
		t.Fatalf("proposing a draft made %d mutating requests, want 0", got)
	}
	if result.Proposal == nil || result.Proposal.Action != "gmail.draft" {
		t.Fatalf("proposal = %+v, want action gmail.draft", result.Proposal)
	}
	payload := decodeProposal(t, result)
	if payload["from"] != "satyam@vantage.test" || payload["subject"] != "Launch date" {
		t.Errorf("payload = %v, want the resolved sender and subject", payload)
	}

	// Validation is shared with the send tool: a draft with no recipient is refused.
	_, err = tool.Execute(context.Background(), json.RawMessage(`{"subject":"x","body_markdown":"y"}`))
	if !errors.Is(err, tools.ErrInvalidArgument) {
		t.Errorf("draft without a recipient: err = %v, want ErrInvalidArgument", err)
	}
}

func TestTheDraftExecutorSavesADraftAndSendsNothing(t *testing.T) {
	f := newFakeGmail(t, map[string]*route{
		pathDrafts: bodyRoute(200, `{"id":"r-42","message":{"id":"msg-7","threadId":"thread-77"}}`),
	})
	writer := gmail.NewWriters(f.client(testQueryScope), gmail.WriteConfig{Sender: "satyam@vantage.test", CanDraft: true})[1]

	outcome, err := writer.Execute(context.Background(), json.RawMessage(`{
		"from": "satyam@vantage.test",
		"to": ["ines@vantage.test"],
		"subject": "Launch date",
		"body": "Edited before approving.",
		"thread_id": "thread-77"
	}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if n := len(f.requestsTo(pathSend)); n != 0 {
		t.Fatalf("a draft sent %d messages, want 0", n)
	}
	saved := f.requestsTo(pathDrafts)
	if len(saved) != 1 || saved[0].method != "POST" {
		t.Fatalf("draft requests = %d, want exactly one POST", len(saved))
	}

	var body struct {
		Message struct {
			Raw      string `json:"raw"`
			ThreadID string `json:"threadId"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(saved[0].body), &body); err != nil {
		t.Fatalf("decode draft body: %v", err)
	}
	if body.Message.ThreadID != "thread-77" {
		t.Errorf("threadId = %q, want the approved thread", body.Message.ThreadID)
	}
	raw, err := base64.URLEncoding.DecodeString(body.Message.Raw)
	if err != nil {
		t.Fatalf("decode raw message: %v", err)
	}
	for _, want := range []string{"ines@vantage.test", "Launch date", "Edited before approving."} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the draft does not contain %q", want)
		}
	}
	if outcome.Detail["draft_id"] != "r-42" {
		t.Errorf("outcome detail = %v, want the draft id", outcome.Detail)
	}
}

func TestTheDraftExecutorReChecksAnEditedPayload(t *testing.T) {
	f := newFakeGmail(t, map[string]*route{pathDrafts: bodyRoute(200, `{"id":"r-1","message":{"id":"m-1"}}`)})
	writer := gmail.NewWriters(f.client(testQueryScope), gmail.WriteConfig{
		Sender: "satyam@vantage.test", AllowedDomains: []string{"vantage.test"}, CanDraft: true,
	})[1]

	_, err := writer.Execute(context.Background(), json.RawMessage(`{
		"to": ["someone@elsewhere.test"], "subject": "x", "body": "y"
	}`))
	if !errors.Is(err, tools.ErrInvalidArgument) {
		t.Fatalf("edited recipient outside the allowlist: err = %v, want ErrInvalidArgument", err)
	}
	if n := len(f.requestsTo(pathDrafts)); n != 0 {
		t.Errorf("a refused draft still made %d requests", n)
	}
}

func toolNames(set []tools.Tool) []string {
	names := make([]string, len(set))
	for i, tool := range set {
		names[i] = tool.Name()
	}
	return names
}
