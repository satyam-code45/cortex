package config_test

import (
	"slices"
	"strings"
	"testing"

	"cortex/internal/config"
)

// The demo workspace is optional, one source at a time: no demo credentials
// is supported, a half-configured source fails at startup, and each pin is
// required only with the source it pins.
//
// Every case sets GMAIL_TOKEN_PATH so a developer's real token file is ignored.

// demolessEnv is the minimum environment with no demo workspace (and no
// OPENAI_API_KEY).
func demolessEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":               testDatabaseURL,
		"GOOGLE_OAUTH_CLIENT_ID":     testGoogleClientID,
		"GOOGLE_OAUTH_CLIENT_SECRET": testGoogleSecret,
		"AUTH_API_TOKEN":             testAuthAPIToken,
		"LLM_KEY_ENCRYPTION_SECRET":  testEncryptionSecret,
		"GMAIL_TOKEN_PATH":           testGmailTokenAbsentPath,
		// Pinned so the default path doesn't find a developer's real OAuth client.
		"GMAIL_CREDENTIALS_JSON": testGmailCredsPath,
	}
}

func withDemoless(overrides map[string]string) map[string]string {
	env := demolessEnv()
	for k, v := range overrides {
		env[k] = v
	}
	return env
}

// demoJiraEnv is a whole demo Jira source plus the pin it requires.
var demoJiraEnv = map[string]string{
	"JIRA_BASE_URL":  testJiraBaseURL,
	"JIRA_EMAIL":     testJiraEmail,
	"JIRA_API_TOKEN": testJiraAPIToken,
	"JIRA_PROJECTS":  testJiraProjectsPin,
	// Funds the indexing crawl.
	"OPENAI_API_KEY": testAPIKey,
}

func merge(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestLoadDemoWorkspaceIsOptionalPerSource(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string

		wantErr         bool
		wantErrContains []string
		wantErrOmits    []string

		wantJira    bool
		wantNotion  bool
		wantGmail   bool
		wantSources []string
	}{
		{
			// Boots with no demo and says so.
			name:        "no demo credentials at all loads with no demo workspace",
			env:         demolessEnv(),
			wantSources: nil,
		},
		{
			// Pins alone are inert: they must not create a demo source.
			name: "pins without their sources neither fail nor create a demo",
			env: withDemoless(map[string]string{
				"GMAIL_QUERY_SCOPE": testGmailQueryScope,
				"JIRA_PROJECTS":     testJiraProjectsPin,
			}),
			wantSources: nil,
		},
		{
			name:        "demo Jira alone",
			env:         merge(demolessEnv(), demoJiraEnv),
			wantJira:    true,
			wantSources: []string{"jira"},
		},
		{
			// The server key only funds the corpus; live demo tools work without it.
			name:        "a demo workspace without the server key still loads",
			env:         merge(demolessEnv(), demoJiraEnv, map[string]string{"OPENAI_API_KEY": ""}),
			wantJira:    true,
			wantSources: []string{"jira"},
		},
		{
			name: "demo Notion alone",
			env: withDemoless(map[string]string{
				"NOTION_TOKEN":   testNotionToken,
				"OPENAI_API_KEY": testAPIKey,
			}),
			wantNotion:  true,
			wantSources: []string{"notion"},
		},
		{
			// Demo Gmail is keyed on a readable refresh token.
			name: "demo Gmail alone, from the token file",
			env: withDemoless(map[string]string{
				"GMAIL_TOKEN_PATH":  testGmailTokenPath,
				"GMAIL_QUERY_SCOPE": testGmailQueryScope,
				"OPENAI_API_KEY":    testAPIKey,
			}),
			wantGmail:   true,
			wantSources: []string{"gmail"},
		},
		{
			// For hosts whose filesystem does not survive a deploy.
			name: "demo Gmail alone, from GMAIL_TOKEN_JSON with no file",
			env: withDemoless(map[string]string{
				"GMAIL_TOKEN_JSON":  `{"refresh_token":"1//env-refresh-token"}`,
				"GMAIL_QUERY_SCOPE": testGmailQueryScope,
				"OPENAI_API_KEY":    testAPIKey,
			}),
			wantGmail:   true,
			wantSources: []string{"gmail"},
		},
		{
			name: "all three demo sources",
			env: merge(demolessEnv(), demoJiraEnv, map[string]string{
				"NOTION_TOKEN":      testNotionToken,
				"GMAIL_TOKEN_PATH":  testGmailTokenPath,
				"GMAIL_QUERY_SCOPE": testGmailQueryScope,
			}),
			wantJira:    true,
			wantNotion:  true,
			wantGmail:   true,
			wantSources: []string{"jira", "notion", "gmail"},
		},
		{
			// Half a source fails at startup.
			name:            "a demo Jira with only a site URL names both missing fields",
			env:             withDemoless(map[string]string{"JIRA_BASE_URL": testJiraBaseURL}),
			wantErr:         true,
			wantErrContains: []string{"JIRA_EMAIL", "JIRA_API_TOKEN", "Jira", "partly configured"},
			wantErrOmits:    []string{"NOTION_TOKEN", "DATABASE_URL"},
		},
		{
			name: "a demo Jira missing only its token names that token",
			env: withDemoless(map[string]string{
				"JIRA_BASE_URL":  testJiraBaseURL,
				"JIRA_EMAIL":     testJiraEmail,
				"OPENAI_API_KEY": testAPIKey,
				"JIRA_PROJECTS":  testJiraProjectsPin,
			}),
			wantErr:         true,
			wantErrContains: []string{"JIRA_API_TOKEN", "Jira", "partly configured"},
			wantErrOmits:    []string{"NOTION_TOKEN", "DATABASE_URL", "GMAIL_QUERY_SCOPE"},
		},
		{
			name: "a demo Jira missing only its site URL names that URL",
			env: withDemoless(map[string]string{
				"JIRA_EMAIL":     testJiraEmail,
				"JIRA_API_TOKEN": testJiraAPIToken,
				"OPENAI_API_KEY": testAPIKey,
				"JIRA_PROJECTS":  testJiraProjectsPin,
			}),
			wantErr:         true,
			wantErrContains: []string{"JIRA_BASE_URL", "Jira", "partly configured"},
			wantErrOmits:    []string{"NOTION_TOKEN", "DATABASE_URL"},
		},
		{
			// Only the Gmail pin is demanded, not the Jira one.
			name: "demo Gmail without GMAIL_QUERY_SCOPE is rejected",
			env: withDemoless(map[string]string{
				"GMAIL_TOKEN_PATH": testGmailTokenPath,
				"OPENAI_API_KEY":   testAPIKey,
			}),
			wantErr:         true,
			wantErrContains: []string{"GMAIL_QUERY_SCOPE"},
			wantErrOmits:    []string{"JIRA_PROJECTS", "NOTION_TOKEN"},
		},
		{
			// A refresh needs both the token and the OAuth client.
			name: "demo Gmail with a token but no OAuth client is rejected",
			env: withDemoless(map[string]string{
				"GMAIL_TOKEN_PATH":       testGmailTokenPath,
				"GMAIL_QUERY_SCOPE":      testGmailQueryScope,
				"GMAIL_CREDENTIALS_JSON": "/nonexistent/cortex-test/gmail-credentials.json",
				"OPENAI_API_KEY":         testAPIKey,
			}),
			wantErr:         true,
			wantErrContains: []string{"GMAIL_CREDENTIALS_JSON", "partly configured"},
			wantErrOmits:    []string{"JIRA_PROJECTS", "NOTION_TOKEN"},
		},
		{
			name:            "demo Jira without JIRA_PROJECTS is rejected",
			env:             merge(demolessEnv(), demoJiraEnv, map[string]string{"JIRA_PROJECTS": ""}),
			wantErr:         true,
			wantErrContains: []string{"JIRA_PROJECTS"},
			wantErrOmits:    []string{"GMAIL_QUERY_SCOPE", "NOTION_TOKEN"},
		},
		{
			// Notion has one field, so it can't be half-configured or need a pin.
			name: "demo Notion alone requires neither pin",
			env: withDemoless(map[string]string{
				"NOTION_TOKEN":   testNotionToken,
				"OPENAI_API_KEY": testAPIKey,
			}),
			wantNotion:  true,
			wantSources: []string{"notion"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range envKeys {
				t.Setenv(k, "")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			cfg, err := config.Load()

			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load() = %v, want an error", cfg)
				}
				for _, want := range tt.wantErrContains {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not mention %q", err, want)
					}
				}
				for _, omit := range tt.wantErrOmits {
					if strings.Contains(err.Error(), omit) {
						t.Errorf("error %q should not mention %q", err, omit)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}

			if cfg.DemoJira != tt.wantJira {
				t.Errorf("DemoJira = %t, want %t", cfg.DemoJira, tt.wantJira)
			}
			if cfg.DemoNotion != tt.wantNotion {
				t.Errorf("DemoNotion = %t, want %t", cfg.DemoNotion, tt.wantNotion)
			}
			if cfg.DemoGmail != tt.wantGmail {
				t.Errorf("DemoGmail = %t, want %t", cfg.DemoGmail, tt.wantGmail)
			}
			wantWorkspace := len(tt.wantSources) > 0
			if got := cfg.HasDemoWorkspace(); got != wantWorkspace {
				t.Errorf("HasDemoWorkspace() = %t, want %t", got, wantWorkspace)
			}
			if got := cfg.DemoSources(); !slices.Equal(got, tt.wantSources) {
				t.Errorf("DemoSources() = %v, want %v", got, tt.wantSources)
			}
		})
	}
}
