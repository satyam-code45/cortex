package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"cortex/internal/actions"
	"cortex/internal/agent"
	"cortex/internal/tools"
	"cortex/internal/tools/gmail"
	"cortex/internal/tools/jira"
	"cortex/internal/tools/notion"
)

// Per-source write enablement. A run whose owner has not enabled writes for a
// source has no write tool in its registry at all, so no prompt can produce a
// proposal. Demo registries are built from read tools only.

// sourceClients holds the constructed clients for one connection, plus what the
// registries need to know about it.
type sourceClients struct {
	source string

	jira   *jira.Client
	notion *notion.Client
	gmail  *gmail.Client

	// gmailSender is the From address, shown in the proposal and approval card.
	gmailSender string

	// writesEnabled is the connection's flag, already false if a source
	// precondition fails (e.g. Gmail without the send scope).
	writesEnabled bool

	// allowedDomains restricts proposed email recipients; empty means any.
	allowedDomains []string
	// gmailCanDraft is whether the stored token carries the compose scope.
	gmailCanDraft bool
}

// tools returns the read tools, plus the write tools when writes are enabled.
func (c *sourceClients) tools() []tools.Tool {
	switch c.source {
	case SourceJira:
		set := jira.NewTools(c.jira)
		if c.writesEnabled {
			set = append(set, jira.NewWriteTools(c.jira)...)
		}
		return set

	case SourceNotion:
		set := notion.NewTools(c.notion)
		if c.writesEnabled {
			set = append(set, notion.NewWriteTools(c.notion)...)
		}
		return set

	case SourceGmail:
		set := gmail.NewTools(c.gmail)
		if c.writesEnabled {
			set = append(set, gmail.NewWriteTools(c.gmail, c.gmailWriteConfig())...)
		}
		return set

	default:
		return nil
	}
}

// writers returns the executors for approved actions, or nothing when writes
// are disabled. Same flag as tools, so disabling writes also blocks already
// approved actions.
func (c *sourceClients) writers() []tools.Writer {
	if !c.writesEnabled {
		return nil
	}
	switch c.source {
	case SourceJira:
		return jira.NewWriters(c.jira)
	case SourceNotion:
		return notion.NewWriters(c.notion)
	case SourceGmail:
		return gmail.NewWriters(c.gmail, c.gmailWriteConfig())
	default:
		return nil
	}
}

// gmailWriteConfig is shared by the send tool and its executor so both enforce
// the same sender and allowlist.
func (c *sourceClients) gmailWriteConfig() gmail.WriteConfig {
	return gmail.WriteConfig{Sender: c.gmailSender, AllowedDomains: c.allowedDomains, CanDraft: c.gmailCanDraft}
}

// WritersForUser builds the executors for one user's approved writes. No
// write-enabled connection yields an empty registry, not an error, so the
// action fails cleanly instead of retrying.
func (b *RegistryBuilder) WritersForUser(ctx context.Context, userID uuid.UUID) (*actions.Registry, error) {
	infos, err := b.cfg.Service.List(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Demo mode has no writers: the demo credentials aren't the user's.
	useDemo, err := b.cfg.Service.UseDemo(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Same demo check as ForUser, so the two paths can't disagree.
	if Mode(len(infos), useDemo, b.cfg.Demo != nil) == agent.ModeDemo {
		return actions.NewRegistry()
	}

	var writers []tools.Writer
	for _, info := range infos {
		if info.Status == "error" || !info.WritesEnabled {
			continue
		}
		clients, err := b.buildSource(ctx, userID, info)
		if err != nil {
			return nil, err
		}
		if clients == nil {
			continue
		}
		writers = append(writers, clients.writers()...)
	}
	return actions.NewRegistry(writers...)
}

// ErrWritesUnavailable marks a source that cannot have writes enabled, with a
// user-facing message.
var ErrWritesUnavailable = errors.New("connections: writes unavailable")

// CheckWriteReadiness reports whether writes can be enabled for one source:
//   - Jira: the account must have write permissions on the site.
//   - Gmail: the token must carry the send scope (only re-consent adds it).
//   - Notion: nothing to check without a real write; failures surface at
//     execution, behind the approval gate.
func (b *RegistryBuilder) CheckWriteReadiness(ctx context.Context, userID uuid.UUID, source string) error {
	// Confirms the source is connected before any capability check.
	if _, err := b.connectionInfo(ctx, userID, source); err != nil {
		return err
	}

	switch source {
	case SourceJira:
		var creds JiraCredentials
		if err := b.load(ctx, userID, source, &creds); err != nil {
			return err
		}
		client, _, err := b.jiraClient(userID, creds)
		if err != nil {
			return fmt.Errorf("%w: %s", ErrWritesUnavailable, err)
		}
		missing, err := client.MissingWritePermissions(ctx, "")
		if err != nil {
			// Unreachable, not unauthorized: plain error so the handler says "try again".
			return fmt.Errorf("check jira write permissions: %w", err)
		}
		if len(missing) > 0 {
			return fmt.Errorf("%w: this Jira account is missing the permissions Crossread would need "+
				"(%s). Ask a site admin to grant them, then try again",
				ErrWritesUnavailable, strings.Join(missing, ", "))
		}
		return nil

	case SourceGmail:
		var creds GmailCredentials
		if err := b.load(ctx, userID, source, &creds); err != nil {
			return err
		}
		if !GmailCanSend(creds) {
			return fmt.Errorf("%w: sending mail needs permission this connection was not given. "+
				"Reconnect Gmail to grant it — Google will ask you specifically about sending mail "+
				"on your behalf", ErrWritesUnavailable)
		}
		return nil

	case SourceNotion:
		// Nothing to check; connectionInfo above confirmed the source is connected.
		return nil

	default:
		return fmt.Errorf("%w: unknown source %q", ErrWritesUnavailable, source)
	}
}

// connectionInfo finds one source in the user's connection list.
func (b *RegistryBuilder) connectionInfo(ctx context.Context, userID uuid.UUID, source string) (Info, error) {
	infos, err := b.cfg.Service.List(ctx, userID)
	if err != nil {
		return Info{}, err
	}
	for _, info := range infos {
		if info.Source == source {
			return info, nil
		}
	}
	return Info{}, ErrNoConnection
}

// identityEmail pulls the mailbox address out of a connection's stored identity.
// Returns "" for absent or malformed values; it is display copy only.
func identityEmail(identity json.RawMessage) string {
	if len(identity) == 0 {
		return ""
	}
	var fields struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(identity, &fields); err != nil {
		return ""
	}
	return strings.TrimSpace(fields.Email)
}
