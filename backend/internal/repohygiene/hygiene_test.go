// Package repohygiene checks the repository tree itself: no references to the
// private planning workspace, and the public artifacts are present.
package repohygiene

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// privatePatterns are extended regexes that must never match a file. Each is
// split mid-word so this file never matches itself. The day-number pattern is
// deliberately broad: a false positive costs a reworded sentence.
var privatePatterns = []struct {
	name    string
	pattern string
}{
	{
		name: "internal requirement and test ids",
		// Suffix allows a letter: leaked ids carried letter suffixes.
		pattern: "RE" + "Q-[0-9]+\\.[0-9A-Za-z]|TE" + "ST-[0-9]+\\.[0-9A-Za-z]" +
			"|BU" + "G-[0-9]+\\.[0-9A-Za-z]|EV" + "AL-[0-9]+\\.[0-9A-Za-z]",
	},
	{
		name:    "private planning document names",
		pattern: "PL" + "AN\\.md|id" + "ea\\.md|CLA" + "UDE\\.md",
	},
	{
		name:    "per-feature spec paths",
		pattern: "spe" + "cs/day",
	},
	{
		name:    "agent configuration directory",
		pattern: "\\.cla" + "ude/",
	},
	{
		name:    "day-number plan references",
		pattern: "\\bDa" + "y [0-9]",
	},
}

// TestWorkingTreeHasNoPrivatePlanningReferences checks nothing committable
// points at the planning workspace. --untracked covers new files while still
// honouring .gitignore.
func TestWorkingTreeHasNoPrivatePlanningReferences(t *testing.T) {
	root := repoRoot(t)

	for _, tc := range privatePatterns {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("git", "grep", "--untracked", "-I", "-l", "-E", tc.pattern)
			cmd.Dir = root
			out, err := cmd.Output()
			if err == nil {
				t.Errorf("these files reference the private planning workspace, "+
					"which must not appear in a public repository (pattern %q):\n%s\n"+
					"Rewrite the reference to state what it means in plain English "+
					"rather than deleting the sentence — the constraint it records "+
					"is usually worth keeping.",
					tc.pattern, strings.TrimSpace(string(out)))
				return
			}
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
				return // no matches — the tree is clean
			}
			t.Fatalf("git grep %q failed: %v (stderr: %s)", tc.pattern, err, gitStderr(err))
		})
	}
}

// TestPublicRepoArtifactsExist checks the license, README anchors and demo
// script, and that the README references its screenshot.
func TestPublicRepoArtifactsExist(t *testing.T) {
	root := repoRoot(t)

	tests := []struct {
		path        string
		mustContain []string
	}{
		{path: "LICENSE", mustContain: []string{"MIT License"}},
		{path: "README.md", mustContain: []string{"```mermaid", "docs/screenshot.jpg"}},
		{path: filepath.Join("docs", "demo.md"), mustContain: nil},
	}

	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(root, tc.path))
			if err != nil {
				t.Fatalf("required public artifact is missing: %v", err)
			}
			if len(strings.TrimSpace(string(raw))) == 0 {
				t.Fatalf("%s exists but is empty", tc.path)
			}
			for _, want := range tc.mustContain {
				if !strings.Contains(string(raw), want) {
					t.Errorf("%s does not contain %q", tc.path, want)
				}
			}
		})
	}
}

// repoRoot locates the repo root, skipping outside a git worktree. It is
// cross-checked against a marker file in case cortex is vendored in another repo.
func repoRoot(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skipf("not inside a git worktree: %v", err)
	}
	root := strings.TrimSpace(string(out))
	if _, err := os.Stat(filepath.Join(root, "backend", "go.mod")); err != nil {
		t.Fatalf("resolved repository root %q is not this repository "+
			"(no backend/go.mod); is it vendored inside an outer git repository?", root)
	}
	return root
}

// gitStderr extracts captured stderr from an exec error, for diagnostics.
func gitStderr(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return strings.TrimSpace(string(exitErr.Stderr))
	}
	return ""
}
