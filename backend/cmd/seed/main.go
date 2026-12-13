// Command seed loads the committed Vantage Labs fixtures into Jira, Notion, and
// Gmail.
//
// Planning is the default; --confirm is required to write. Re-running is safe.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"cortex/internal/config"
	"cortex/internal/tools/gmail"
)

// seedTarget names one seedable system.
type seedTarget string

const (
	targetJira   seedTarget = "jira"
	targetNotion seedTarget = "notion"
	targetGmail  seedTarget = "gmail"
	targetAll    seedTarget = "all"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	confirm := flag.Bool("confirm", false,
		"actually write; without this the command only prints the plan")
	target := flag.String("target", string(targetAll),
		"what to seed: jira, notion, gmail, or all")
	fixturesDir := flag.String("fixtures", "",
		"directory holding the fixture files (default: ../seeder/fixtures)")
	only := flag.String("project", "",
		"jira only: seed just this project key, e.g. ATLAS")
	limit := flag.Int("limit", 0,
		"jira only: seed at most this many issues (0 means all); useful for a first smoke test")
	replace := flag.Bool("replace", false,
		"notion only: rewrite the contents of pages that already exist, instead of leaving them alone")
	flag.Parse()

	err := run(logger, seedTarget(strings.ToLower(*target)), *confirm, *fixturesDir, *only, *limit, *replace)
	if err != nil {
		logger.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run(
	logger *slog.Logger,
	target seedTarget,
	confirm bool,
	fixturesDir, only string,
	limit int,
	replace bool,
) error {
	switch target {
	case targetJira, targetNotion, targetGmail, targetAll:
	default:
		return fmt.Errorf("unknown --target %q; expected jira, notion, gmail, or all", target)
	}

	// Check Gmail credentials first: it seeds last, after irreversible Jira/Notion writes.
	if target == targetGmail || target == targetAll {
		if confirm {
			if err := checkGmailCredentials(); err != nil {
				return err
			}
		}
	}

	if target == targetJira || target == targetAll {
		if err := runJira(logger, confirm, fixturesDir, only, limit); err != nil {
			return err
		}
	}
	if target == targetNotion || target == targetAll {
		if err := runNotion(logger, confirm, fixturesDir, replace); err != nil {
			return err
		}
	}
	if target == targetGmail || target == targetAll {
		if err := runGmail(logger, confirm, fixturesDir); err != nil {
			return err
		}
	}
	return nil
}

// checkGmailCredentials verifies the one-time OAuth flow has run, offline.
func checkGmailCredentials() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if _, err := gmail.LoadCredentials(cfg.GmailCredentialsPath); err != nil {
		return err
	}
	// The error already names `make gmail-auth`.
	if _, err := gmail.LoadToken(cfg.GmailTokenPath, cfg.GmailTokenJSON); err != nil {
		return err
	}
	return nil
}

// fixtureCandidates are tried when --fixtures is not given (backend/ or repo root).
var fixtureCandidates = []string{"../seeder/fixtures", "seeder/fixtures"}

// resolveFixturesDir finds the fixtures directory.
func resolveFixturesDir(given string) (string, error) {
	if given != "" {
		if !isFixturesDir(given) {
			return "", fmt.Errorf("%s contains none of company.json, issues.json, notion.json or gmail.json", given)
		}
		return given, nil
	}
	for _, candidate := range fixtureCandidates {
		if isFixturesDir(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("could not find the fixtures directory (tried %s); pass --fixtures",
		strings.Join(fixtureCandidates, ", "))
}

// isFixturesDir reports whether dir holds any known fixture file (not all:
// targets can be seeded alone).
func isFixturesDir(dir string) bool {
	for _, name := range []string{"company.json", "issues.json", "notion.json", "gmail.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// readJSON decodes a fixture file, rejecting unknown fields to catch key typos.
func readJSON(path string, out any) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close() //nolint:errcheck // read-only

	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
