package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"cortex/internal/config"
)

// The seeder's Gmail client must be unscoped: a label-scoped duplicate check
// misses unlabelled fixtures and inserts them twice.
func TestBuildGmailClientIsUnscoped(t *testing.T) {
	dir := t.TempDir()

	credentialsPath := filepath.Join(dir, "credentials.json")
	writeJSONFile(t, credentialsPath, map[string]any{
		"installed": map[string]string{
			"client_id":     "test-client-id",
			"client_secret": "test-client-secret",
		},
	})

	tokenPath := filepath.Join(dir, "token.json")
	writeJSONFile(t, tokenPath, map[string]string{
		"refresh_token": "test-refresh-token",
	})

	tests := []struct {
		name string
		cfg  *config.Config
	}{
		{
			name: "with no query scope configured",
			cfg: &config.Config{
				GmailCredentialsPath: credentialsPath,
				GmailTokenPath:       tokenPath,
			},
		},
		{
			// GMAIL_QUERY_SCOPE (the agent's pin) must not leak into the seeder.
			name: "even when a query scope is configured",
			cfg: &config.Config{
				GmailCredentialsPath: credentialsPath,
				GmailTokenPath:       tokenPath,
				GmailQueryScope:      "label:vantage-labs",
			},
		},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, err := buildGmailClient(tc.cfg, logger)
			if err != nil {
				t.Fatalf("buildGmailClient: %v", err)
			}
			if client == nil {
				t.Fatal("buildGmailClient returned a nil client without an error")
			}
			if got := client.QueryScope(); got != "" {
				t.Errorf("seeder client query scope = %q, want empty: a scoped "+
					"client cannot see fixtures seeded before the label existed, "+
					"so the duplicate check would insert them again", got)
			}
		})
	}
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
