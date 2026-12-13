// Package app assembles the object graph shared by every command that runs the
// real agent: LLM provider, source clients, RAG indexer, tool registry and
// orchestrator. cmd/server and cmd/eval share it so both measure the same agent.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/google/uuid"

	"cortex/internal/agent"
	"cortex/internal/config"
	"cortex/internal/connections"
	"cortex/internal/keys"
	"cortex/internal/llm"
	"cortex/internal/rag"
	"cortex/internal/tools"
	"cortex/internal/tools/gmail"
	"cortex/internal/tools/jira"
	"cortex/internal/tools/notion"
)

const dbConnectTimeout = 10 * time.Second

// Options selects per-command behavior of the shared graph.
type Options struct {
	// BYOK runs each investigation as its owner: their stored LLM key and their
	// connected sources (or the demo workspace if they have none). Off (cmd/eval),
	// every run uses the server key and the demo registry, never a user's credentials.
	BYOK bool
}

// Deps is the assembled graph.
//
// The demo-workspace fields (JiraClient, NotionClient, GmailClient, Registry)
// are nil when their source is not configured; that is a supported deployment.
// Provider and Indexer are nil without OPENAI_API_KEY.
type Deps struct {
	Pool *pgxpool.Pool
	// Provider is the server's own LLM client, used for embeddings and by
	// non-BYOK processes. Nil when OPENAI_API_KEY is unset.
	Provider     llm.Provider
	Keys         *keys.Service
	Connections  *connections.Service
	JiraClient   *jira.Client
	NotionClient *notion.Client
	GmailClient  *gmail.Client
	Indexer      *rag.Indexer
	Registry     *tools.Registry
	Orchestrator *agent.Orchestrator
	// ConnectionBuilder builds per-user tool and writer registries, so a write
	// executes through the same client its proposal was validated against.
	// Nil when BYOK is off: that process can neither propose nor execute writes.
	ConnectionBuilder *connections.RegistryBuilder
}

// Build connects to Postgres, constructs every source client and wires the
// orchestrator. The caller owns Close.
func Build(ctx context.Context, cfg *config.Config, logger *slog.Logger, opts Options) (*Deps, error) {
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	// Build owns the pool until it returns Deps, so release it on failure.
	deps, err := build(ctx, pool, cfg, logger, opts)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return deps, nil
}

// Close releases the resources Build acquired.
func (d *Deps) Close() {
	d.Pool.Close()
}

func build(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config, logger *slog.Logger, opts Options) (*Deps, error) {
	pingCtx, cancelPing := context.WithTimeout(ctx, dbConnectTimeout)
	defer cancelPing()
	if err := pool.Ping(pingCtx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}
	logger.Info("connected to database")

	// The server's provider pays only for embeddings; nil without a server key.
	// Declared as the interface so "no key" is a testable nil (a typed nil
	// *llm.OpenAI in an interface would not be).
	var provider llm.Provider
	if cfg.OpenAIAPIKey != "" {
		provider = llm.NewOpenAI(llm.OpenAIConfig{
			APIKey:         cfg.OpenAIAPIKey,
			BaseURL:        cfg.OpenAIBaseURL,
			DefaultModel:   cfg.LLMModel,
			EmbeddingModel: cfg.EmbeddingModel,
		})
	}

	// Each demo client is built only if its source is configured; nil means that
	// demo source does not exist.
	var err error
	var jiraClient *jira.Client
	if cfg.DemoJira {
		jiraClient, err = jira.NewClient(jira.Config{
			BaseURL:  cfg.JiraBaseURL,
			Email:    cfg.JiraEmail,
			APIToken: cfg.JiraAPIToken,
			// The demo API token sees every project on the site, so JIRA_PROJECTS is
			// enforced on the client rather than left to the model's JQL.
			Projects: cfg.JiraProjects,
			Logger:   logger,
		})
		if err != nil {
			return nil, err
		}
	}

	var notionClient *notion.Client
	if cfg.DemoNotion {
		notionClient, err = notion.NewClient(notion.Config{
			Token:  cfg.NotionToken,
			Logger: logger,
		})
		if err != nil {
			return nil, err
		}
	}

	var gmailClient *gmail.Client
	if cfg.DemoGmail {
		gmailClient, err = buildGmailClient(cfg, logger)
		if err != nil {
			return nil, err
		}
	}

	// Index the same clients the tools use, so the index matches what the agent
	// reads live and the Gmail crawl honours GMAIL_QUERY_SCOPE.
	var indexSources []tools.DocumentSource
	if jiraClient != nil {
		indexSources = append(indexSources, jira.NewSource(jiraClient, cfg.IndexMaxDocuments, cfg.JiraProjects, logger))
	}
	if notionClient != nil {
		indexSources = append(indexSources, notion.NewSource(notionClient, cfg.IndexMaxDocuments, logger))
	}
	if gmailClient != nil {
		indexSources = append(indexSources, gmail.NewSource(gmailClient, cfg.IndexMaxDocuments, logger))
	}

	// No indexer without demo sources (rag.New refuses an empty list) or without
	// the server key. The server then registers no indexing worker.
	var indexer *rag.Indexer
	switch {
	case len(indexSources) > 0 && provider == nil:
		logger.Warn("indexing disabled: OPENAI_API_KEY is not set, so the demo corpus cannot be " +
			"embedded — the demo's live source tools still work, but search_knowledge_base is not registered")
	case len(indexSources) > 0:
		indexer, err = rag.New(rag.Config{
			DB:           pool,
			Embedder:     provider,
			Sources:      indexSources,
			MaxDocuments: cfg.IndexMaxDocuments,
			// Explicit: rag.Config reads a zero OverlapTokens as "no overlap".
			ChunkTokens:   rag.DefaultChunkTokens,
			OverlapTokens: rag.DefaultOverlapTokens,
			Logger:        logger,
		})
		if err != nil {
			return nil, err
		}
	}

	// The demo registry covers the configured demo sources plus the knowledge
	// base. Nil means no demo workspace. The knowledge base lives only here so
	// demo content never leaks into answers about a user's own data.
	var registry *tools.Registry
	if cfg.HasDemoWorkspace() {
		var demoTools []tools.Tool
		if jiraClient != nil {
			demoTools = append(demoTools, jira.NewTools(jiraClient)...)
		}
		if notionClient != nil {
			demoTools = append(demoTools, notion.NewTools(notionClient)...)
		}
		if gmailClient != nil {
			demoTools = append(demoTools, gmail.NewTools(gmailClient)...)
		}

		// No indexer means no corpus and no query embedder, so no tool.
		if indexer != nil {
			knowledgeBase, kbErr := rag.NewSearchTool(rag.SearchConfig{
				DB:       pool,
				Embedder: provider,
				Sources:  indexer.Sources(),
				Logger:   logger,
			})
			if kbErr != nil {
				return nil, kbErr
			}
			demoTools = append(demoTools, knowledgeBase)
		}

		registry, err = tools.NewRegistry(demoTools...)
		if err != nil {
			return nil, err
		}
	}

	// cmd/eval only runs against the demo workspace, so fail with a clear message.
	if !opts.BYOK && registry == nil {
		return nil, errors.New("app: no demo workspace is configured, so there is nothing for a non-BYOK process (cmd/eval) to run against; configure a demo source or run the server instead")
	}
	// A non-BYOK process has no run owner, so the server key is its only key.
	if !opts.BYOK && provider == nil {
		return nil, errors.New("app: OPENAI_API_KEY is not set, and a non-BYOK process (cmd/eval) has no run owner whose key it could spend instead; set it to run the eval suite")
	}

	cipher, err := keys.NewCipher(cfg.LLMKeyEncryptionSecret)
	if err != nil {
		return nil, err
	}
	keyService := keys.NewService(pool, cipher)
	// Deployed, a Jira URL may not name this machine or a private network.
	connections.RefuseInternalJiraHosts = cfg.APIPublicURL != ""
	connectionService := connections.NewService(pool, cipher, cfg.DemoSources()...)

	var connectionBuilder *connections.RegistryBuilder

	agentConfig := agent.Config{
		DB:                   pool,
		Provider:             provider,
		Registry:             registry,
		Model:                cfg.LLMModel,
		UtilityModel:         cfg.LLMUtilityModel,
		MaxIterations:        cfg.MaxIterations,
		ContextTokenBudget:   cfg.ContextTokenBudget,
		WritesPerUserPerHour: cfg.WritesPerUserPerHour,
		Logger:               logger,
	}
	if opts.BYOK {
		// Completions run on the run owner's key. Embeddings stay on the server
		// provider: they read the server's index.
		agentConfig.ProviderForUser = func(ctx context.Context, userID uuid.UUID) (llm.Provider, error) {
			userProvider, key, err := keyService.Get(ctx, userID)
			// Only unrecoverable key errors become ErrLLMKeyUnavailable (fails the run);
			// transient DB errors pass through so River retries.
			if errors.Is(err, keys.ErrNoKey) || errors.Is(err, keys.ErrUnusableKey) {
				return nil, fmt.Errorf("%w: %w", agent.ErrLLMKeyUnavailable, err)
			}
			if err != nil {
				return nil, err
			}
			if userProvider != "openai" {
				return nil, fmt.Errorf("%w: provider %q is not implemented", agent.ErrLLMKeyUnavailable, userProvider)
			}
			return llm.NewOpenAI(llm.OpenAIConfig{
				APIKey:         key,
				BaseURL:        cfg.OpenAIBaseURL,
				DefaultModel:   cfg.LLMModel,
				EmbeddingModel: cfg.EmbeddingModel,
			}), nil
		}

		// Each run's tools come from its owner's connections: all demo or all theirs.
		// The demo registry is shared so its per-upstream pacing state is too.
		builder, err := connections.NewRegistryBuilder(connections.RegistryBuilderConfig{
			Service:            connectionService,
			Demo:               registry,
			GoogleClientID:     cfg.GoogleOAuthClientID,
			GoogleClientSecret: cfg.GoogleOAuthClientSecret,
			Atlassian: &connections.AtlassianOAuth{
				ClientID:     cfg.AtlassianOAuthClientID,
				ClientSecret: cfg.AtlassianOAuthClientSecret,
			},
			GmailSendAllowedDomains: cfg.GmailSendAllowedDomains,
			Logger:                  logger,
		})
		if err != nil {
			return nil, err
		}
		agentConfig.RegistryForUser = builder.ForUser
		connectionBuilder = builder
	}
	orchestrator, err := agent.New(agentConfig)
	if err != nil {
		return nil, err
	}

	return &Deps{
		Pool:              pool,
		Provider:          provider,
		Keys:              keyService,
		Connections:       connectionService,
		JiraClient:        jiraClient,
		NotionClient:      notionClient,
		GmailClient:       gmailClient,
		Indexer:           indexer,
		Registry:          registry,
		Orchestrator:      orchestrator,
		ConnectionBuilder: connectionBuilder,
	}, nil
}

// buildGmailClient wires the cached refresh token into a Gmail client. It
// fails loudly because only cmd/gmail-auth (a human at a browser) can fix it.
func buildGmailClient(cfg *config.Config, logger *slog.Logger) (*gmail.Client, error) {
	creds, err := gmail.LoadCredentials(cfg.GmailCredentialsPath)
	if err != nil {
		return nil, err
	}
	token, err := gmail.LoadToken(cfg.GmailTokenPath, cfg.GmailTokenJSON)
	if err != nil {
		return nil, err
	}
	source, err := gmail.NewTokenSource(gmail.TokenSourceConfig{
		Credentials: creds,
		Token:       token,
		TokenPath:   cfg.GmailTokenPath,
	})
	if err != nil {
		return nil, err
	}
	return gmail.NewClient(gmail.Config{
		TokenSource: source,
		QueryScope:  cfg.GmailQueryScope,
		Logger:      logger,
	})
}
