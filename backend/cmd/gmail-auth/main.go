// Command gmail-auth performs the one-time Gmail OAuth authorization and caches
// the resulting refresh token.
//
// Run it once per machine:
//
//	make gmail-auth
//
// The token is written to .gmail-token.json (0600, gitignored). The loopback
// redirect keeps the authorization code on this machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"cortex/internal/config"
	"cortex/internal/tools/gmail"
)

const (
	// authTimeout bounds how long the command waits for the browser round trip.
	authTimeout = 5 * time.Minute
	// shutdownTimeout lets the success page render before the listener closes.
	shutdownTimeout = 2 * time.Second
	// readHeaderTimeout guards the loopback listener against a slow client.
	readHeaderTimeout = 10 * time.Second
)

// scopes requested at consent. insert and labels are only for the seeder.
var scopes = []string{
	gmail.ScopeReadonly,
	gmail.ScopeInsert,
	gmail.ScopeLabels,
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// Resolved against the repo root so this works from backend/ or the root.
	credentialsPath := flag.String("credentials",
		config.RepoPath(envOr("GMAIL_CREDENTIALS_JSON", config.DefaultGmailCredentialsPath)),
		"path to the OAuth Desktop client JSON downloaded from Google Cloud")
	tokenPath := flag.String("token",
		config.RepoPath(envOr("GMAIL_TOKEN_PATH", config.DefaultGmailTokenPath)),
		"where to cache the refresh token")
	noBrowser := flag.Bool("no-browser", false,
		"print the consent URL instead of trying to open a browser")
	flag.Parse()

	if err := run(logger, *credentialsPath, *tokenPath, *noBrowser); err != nil {
		logger.Error("gmail authorization failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, credentialsPath, tokenPath string, noBrowser bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()

	creds, err := gmail.LoadCredentials(credentialsPath)
	if err != nil {
		return err
	}

	// Google allows any loopback port for Desktop clients, so let the OS pick.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen on loopback: %w", err)
	}
	defer listener.Close() //nolint:errcheck // best-effort close on shutdown

	redirectURI := fmt.Sprintf("http://127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port)

	pkce, err := gmail.NewPKCE()
	if err != nil {
		return err
	}
	state, err := gmail.RandomState()
	if err != nil {
		return err
	}

	authURL := creds.AuthCodeURL(redirectURI, state, pkce, scopes)
	fmt.Println()
	fmt.Println("Open this URL to authorize Crossread to read your Gmail:")
	fmt.Println()
	fmt.Println("  " + authURL)
	fmt.Println()
	if !noBrowser {
		openBrowser(logger, authURL)
	}
	fmt.Println("Waiting for the redirect…")

	code, err := waitForCode(ctx, listener, state)
	if err != nil {
		return err
	}

	token, err := gmail.ExchangeCode(ctx, creds, code, redirectURI, pkce, nil)
	if err != nil {
		return err
	}
	if err := gmail.SaveToken(tokenPath, token); err != nil {
		return err
	}

	absolute, err := filepath.Abs(tokenPath)
	if err != nil {
		absolute = tokenPath
	}
	// Never print the token: it's a long-lived mailbox credential.
	logger.Info("gmail authorized", "token_file", absolute, "scopes", strings.Join(scopes, " "))
	fmt.Println()
	fmt.Println("Authorized. Refresh token cached at " + absolute + " (mode 0600).")
	return nil
}

// codeResult is what the loopback handler produces.
type codeResult struct {
	code string
	err  error
}

// waitForCode serves the redirect and returns the authorization code.
func waitForCode(ctx context.Context, listener net.Listener, wantState string) (string, error) {
	results := make(chan codeResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()

		// State check rejects codes from another consent flow or local process.
		if got := query.Get("state"); got != wantState {
			writePage(w, http.StatusBadRequest, "Authorization failed",
				"The redirect did not carry the expected state value. Nothing was saved. Run `make gmail-auth` again.")
			send(results, codeResult{err: errors.New("gmail: redirect state did not match; the flow was not completed by this process")})
			return
		}
		if errCode := query.Get("error"); errCode != "" {
			writePage(w, http.StatusBadRequest, "Authorization declined",
				"Google reported: "+errCode+". Nothing was saved.")
			send(results, codeResult{err: fmt.Errorf("gmail: authorization declined: %s", errCode)})
			return
		}
		code := query.Get("code")
		if code == "" {
			writePage(w, http.StatusBadRequest, "Authorization failed",
				"The redirect carried no authorization code. Nothing was saved.")
			send(results, codeResult{err: errors.New("gmail: redirect carried no authorization code")})
			return
		}

		writePage(w, http.StatusOK, "Crossread is authorized",
			"You can close this tab and return to the terminal.")
		send(results, codeResult{code: code})
	})

	server := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderTimeout}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			send(results, codeResult{err: fmt.Errorf("loopback server: %w", err)})
		}
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	select {
	case result := <-results:
		return result.code, result.err
	case <-ctx.Done():
		return "", fmt.Errorf("gmail: gave up waiting for the browser redirect: %w", ctx.Err())
	}
}

// send delivers a result without blocking if one is already queued.
func send(ch chan<- codeResult, result codeResult) {
	select {
	case ch <- result:
	default:
	}
}

// writePage renders a minimal response for the browser tab. Both fields are
// escaped: detail can carry Google's error parameter verbatim.
func writePage(w http.ResponseWriter, status int, heading, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>%s</title>`+
		`<body style="font:16px system-ui;margin:4rem auto;max-width:36rem;color:#111">`+
		`<h1 style="font-size:1.25rem">%s</h1><p>%s</p></body>`,
		html.EscapeString(heading), html.EscapeString(heading), html.EscapeString(detail))
}

// openBrowser best-effort opens the consent URL; it is already printed anyway.
func openBrowser(logger *slog.Logger, url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		logger.Debug("could not open a browser automatically", "error", err)
		return
	}
	// Reap in the background to avoid a zombie.
	go func() { _ = cmd.Wait() }()
}

// envOr returns the value of key, or def when the variable is unset or empty.
func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
