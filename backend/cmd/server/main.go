// Command server runs the Crossread HTTP API.
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"cortex/internal/api"
	"cortex/internal/app"
	"cortex/internal/auth"
	"cortex/internal/config"
	"cortex/internal/connections"
	"cortex/internal/jobs"
)

const (
	// shutdownTimeout is how long in-flight requests get to drain.
	shutdownTimeout = 10 * time.Second
	// readHeaderTimeout guards against slow-header (Slowloris) clients.
	readHeaderTimeout = 10 * time.Second
	// readTimeout covers the slow-body variant.
	readTimeout = 30 * time.Second
	// writeTimeout must exceed the handler's LLM timeout.
	writeTimeout = 90 * time.Second
	// idleTimeout reaps keep-alive connections.
	idleTimeout = 120 * time.Second
	// queueDrainTimeout is generous: a killed run has already paid for its LLM calls.
	queueDrainTimeout = 60 * time.Second
)

// apiOrigin is the public scheme-and-host for OAuth redirect URIs, which Google
// matches exactly. Defaults to localhost.
func apiOrigin(cfg *config.Config) string {
	if cfg.APIPublicURL != "" {
		return cfg.APIPublicURL
	}
	return "http://localhost:" + cfg.Port
}

// browserOrigin is where browsers reach the API, and so where OAuth providers
// send them back: the proxy in front of it when there is one.
func browserOrigin(cfg *config.Config) string {
	return cmp.Or(cfg.APIBrowserURL, apiOrigin(cfg))
}

// publicHostname is the bare hostname of APIPublicURL, for the Host-header
// allowlist. Empty when this is a local run, where only loopback is answered to.
func publicHostname(cfg *config.Config) string {
	if cfg.APIPublicURL == "" {
		return ""
	}
	parsed, err := url.Parse(cfg.APIPublicURL)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// cookieSecure reports whether auth cookies need Secure. Taken from config
// because TLS terminates at the proxy, so r.TLS is nil.
func cookieSecure(cfg *config.Config) bool {
	return strings.HasPrefix(cfg.APIPublicURL, "https://")
}

// cookieCrossSite reports whether frontend and API hosts differ, forcing
// SameSite=None. Compares hosts, not registrable domains, erring toward None:
// CORS and the JSON content-type already cover what Lax would add.
func cookieCrossSite(cfg *config.Config) bool {
	if cfg.APIPublicURL == "" {
		return false
	}
	api, err := url.Parse(browserOrigin(cfg))
	if err != nil {
		return false
	}
	frontend, err := url.Parse(cfg.FrontendOrigin)
	if err != nil {
		return false
	}
	return !strings.EqualFold(api.Hostname(), frontend.Hostname())
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}

// run wires the process together and blocks until shutdown completes.
func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// BYOK: each run uses its owner's stored LLM key.
	deps, err := app.Build(ctx, cfg, logger, app.Options{BYOK: true})
	if err != nil {
		return err
	}
	defer deps.Close()
	// Log which workspace is offered: demo-less and misconfigured look the same otherwise.
	if deps.Registry != nil {
		logger.Info("demo workspace configured",
			"sources", strings.Join(cfg.DemoSources(), ", "),
			"tools", deps.Registry.Len(), "names", strings.Join(deps.Registry.Names(), ", "))
	} else {
		logger.Info("no demo workspace configured; every user answers from their own connected sources")
	}

	// Open sign-in plus a demo workspace exposes the operator's real data; warn loudly.
	if len(cfg.AuthAllowedEmails) > 0 {
		logger.Info("sign-in is restricted", "allowed_emails", len(cfg.AuthAllowedEmails))
	} else if deps.Registry != nil {
		logger.Warn("sign-in is open to any Google account AND a demo workspace is configured: " +
			"anyone who signs in can query the demo Jira, Notion and Gmail. " +
			"Set AUTH_ALLOWED_EMAILS to restrict sign-in.")
	} else {
		logger.Info("sign-in is open to any Google account")
	}

	worker, err := jobs.NewAgentRunWorker(deps.Orchestrator, logger)
	if err != nil {
		return err
	}

	// No demo workspace means nothing to index, so no index worker.
	var indexWorker *jobs.IndexSourceWorker
	if deps.Indexer != nil {
		indexWorker, err = jobs.NewIndexSourceWorker(deps.Indexer, logger)
		if err != nil {
			return err
		}
	}

	resumeWorker, err := jobs.NewResumeRunWorker(deps.Orchestrator, logger)
	if err != nil {
		return err
	}

	// Writes need per-user connections; without them the workers aren't registered.
	var writeWorker *jobs.ExecuteWriteWorker
	var expireWorker *jobs.ExpireActionsWorker
	if deps.ConnectionBuilder != nil {
		// nil queue: jobs.New injects it, breaking the construction cycle.
		writeWorker, err = jobs.NewExecuteWriteWorker(deps.Pool,
			deps.ConnectionBuilder.WritersForUser, nil, logger)
		if err != nil {
			return err
		}
		expireWorker, err = jobs.NewExpireActionsWorker(deps.Pool, cfg.ActionTTL, nil, logger)
		if err != nil {
			return err
		}
	}

	queue, err := jobs.New(jobs.Config{
		Pool:         deps.Pool,
		Worker:       worker,
		IndexWorker:  indexWorker,
		ResumeWorker: resumeWorker,
		WriteWorker:  writeWorker,
		ExpireWorker: expireWorker,
		MaxWorkers:   cfg.AgentRunWorkers,
		IndexWorkers: cfg.IndexWorkers,
		WriteWorkers: cfg.WriteActionWorkers,
		Logger:       logger,
	})
	if err != nil {
		return err
	}
	// Not the signal context: River derives the work context from it, so Ctrl-C
	// would cancel in-flight runs instead of letting queue.Stop drain them.
	if err := queue.Start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	// Log what was registered, not what was configured.
	indexWorkers := 0
	if indexWorker != nil {
		indexWorkers = cfg.IndexWorkers
	}
	logger.Info("queue workers started",
		"agent_queue", jobs.AgentRunQueue, "agent_workers", cfg.AgentRunWorkers,
		"index_queue", jobs.IndexSourceQueue, "index_workers", indexWorkers,
		"indexing_enabled", indexWorker != nil,
		"write_queue", jobs.WriteActionQueue, "write_workers", cfg.WriteActionWorkers,
		"writes_enabled", writeWorker != nil,
		"demo_sources", strings.Join(cfg.DemoSources(), ", "))

	// Without API_PUBLIC_URL the Host allowlist refuses non-localhost requests
	// (including platform health checks) with 421.
	if !isLoopback(cfg.Host) && cfg.APIPublicURL == "" {
		logger.Warn("server is bound beyond loopback with no API_PUBLIC_URL set; "+
			"every request not addressed to localhost will be refused with 421",
			"host", cfg.Host)
	}

	handler := api.NewRouter(api.Deps{
		DB:             deps.Pool,
		Enqueuer:       queue,
		Model:          cfg.LLMModel,
		IndexSources:   indexSourceNames(deps),
		FrontendOrigin: cfg.FrontendOrigin,
		Logger:         logger,

		OIDC: &auth.OIDC{
			Client: auth.Client{
				ID:       cfg.GoogleOAuthClientID,
				Secret:   cfg.GoogleOAuthClientSecret,
				AuthURL:  auth.GoogleAuthURL,
				TokenURL: auth.GoogleTokenURL,
			},
			JWKS:        auth.NewJWKSCache(auth.GoogleJWKSURL, nil),
			RedirectURI: browserOrigin(cfg) + "/api/auth/google/callback",
		},
		SendMail:           mailSender(cfg),
		Keys:               deps.Keys,
		Connections:        deps.Connections,
		ConnectRedirectURI: browserOrigin(cfg) + "/api/connections/gmail/callback",
		NotionOAuth: &connections.NotionOAuth{
			ClientID:     cfg.NotionOAuthClientID,
			ClientSecret: cfg.NotionOAuthClientSecret,
		},
		AtlassianOAuth: &connections.AtlassianOAuth{
			ClientID:     cfg.AtlassianOAuthClientID,
			ClientSecret: cfg.AtlassianOAuthClientSecret,
		},
		NotionConnectRedirectURI: browserOrigin(cfg) + "/api/connections/notion/callback",
		JiraConnectRedirectURI:   browserOrigin(cfg) + "/api/connections/jira/callback",
		PublicHostname:           publicHostname(cfg),
		CookieSecure:             cookieSecure(cfg),
		CookieCrossSite:          cookieCrossSite(cfg),
		APIToken:                 cfg.AuthAPIToken,
		BearerEmail:              cfg.DevUserEmail,
		AllowedEmails:            lowered(cfg.AuthAllowedEmails),
		AdminEmails:              lowered(cfg.AdminEmails),
		RunsPerUserPerHour:       cfg.RunsPerUserPerHour,
		IndexRefreshCooldown:     cfg.IndexRefreshCooldown,
		ActionTTL:                cfg.ActionTTL,
		WriteReadiness:           writeReadiness(deps),
		OpenAIBaseURL:            cfg.OpenAIBaseURL,
	})

	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, cfg.Port),
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr, "model", cfg.LLMModel)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining", "timeout", shutdownTimeout)
	}

	// The signal context is already cancelled, so the drain gets its own.
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	// Drain workers after HTTP so nothing new is enqueued meanwhile.
	queueCtx, cancelQueue := context.WithTimeout(context.Background(), queueDrainTimeout)
	defer cancelQueue()
	if err := queue.Stop(queueCtx); err != nil {
		logger.Error("queue did not drain cleanly", "error", err)
	}

	return <-serveErr
}

// mailSender returns a plain-text mail sender, or nil when no mail service is
// configured. Brevo goes over HTTPS, which works where SMTP ports are blocked.
func mailSender(cfg *config.Config) func(to, subject, text, html string) error {
	from := cmp.Or(cfg.SMTPFrom, cfg.SMTPUsername)
	if cfg.BrevoAPIKey != "" && from != "" {
		client := &http.Client{Timeout: 15 * time.Second}
		return func(to, subject, text, html string) error {
			msg := map[string]any{
				"sender":      map[string]string{"name": "Crossread", "email": from},
				"to":          []map[string]string{{"email": to}},
				"subject":     subject,
				"textContent": text,
			}
			if html != "" {
				msg["htmlContent"] = html
			}
			payload, _ := json.Marshal(msg)
			req, err := http.NewRequest(http.MethodPost, "https://api.brevo.com/v3/smtp/email", bytes.NewReader(payload))
			if err != nil {
				return err
			}
			req.Header.Set("api-key", cfg.BrevoAPIKey)
			req.Header.Set("content-type", "application/json")
			req.Header.Set("accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return fmt.Errorf("brevo send: %w", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode >= 300 {
				msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
				return fmt.Errorf("brevo send: %s: %s", resp.Status, msg)
			}
			return nil
		}
	}
	if cfg.SMTPAddr == "" {
		return nil
	}
	host, _, _ := net.SplitHostPort(cfg.SMTPAddr)
	auth := smtp.PlainAuth("", cfg.SMTPUsername, cfg.SMTPPassword, host)
	return func(to, subject, text, html string) error {
		// to is a validated address and subject a constant: no header injection.
		msg := "From: Crossread <" + from + ">\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nMIME-Version: 1.0\r\n"
		if html == "" {
			msg += "Content-Type: text/plain; charset=utf-8\r\n\r\n" + text
		} else {
			const b = "crossread-alt-boundary"
			msg += "Content-Type: multipart/alternative; boundary=" + b + "\r\n\r\n" +
				"--" + b + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + text + "\r\n" +
				"--" + b + "\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + html + "\r\n--" + b + "--\r\n"
		}
		// net/smtp has no timeout; a blocked port would hang the request for minutes.
		// ponytail: the goroutine lingers until the OS gives up; a dialer with a deadline if that matters.
		done := make(chan error, 1)
		go func() { done <- smtp.SendMail(cfg.SMTPAddr, auth, from, []string{to}, []byte(msg)) }()
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("smtp send: %w", err)
			}
			return nil
		case <-time.After(20 * time.Second):
			return fmt.Errorf("smtp send: no answer from %s in 20s", cfg.SMTPAddr)
		}
	}
}

// lowered lower-cases entries to match the lower-cased email from the ID token.
func lowered(items []string) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = strings.ToLower(item)
	}
	return out
}

// isLoopback reports whether host binds only to this machine. Empty or
// unparseable counts as exposed.
func isLoopback(host string) bool {
	switch host {
	case "localhost":
		return true
	case "":
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// writeReadiness returns the builder's readiness check, or nil without per-user connections.
func writeReadiness(deps *app.Deps) func(ctx context.Context, userID uuid.UUID, source string) error {
	if deps.ConnectionBuilder == nil {
		return nil
	}
	return deps.ConnectionBuilder.CheckWriteReadiness
}

// indexSourceNames lists sources POST /api/admin/index accepts; empty hides indexing.
func indexSourceNames(deps *app.Deps) []string {
	if deps.Indexer == nil {
		return nil
	}
	return deps.Indexer.Sources()
}
