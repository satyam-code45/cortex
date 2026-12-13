// Package eval runs YAML-defined cases through the real agent, grades them with
// mechanical checks and LLM judges, and reports pass rates.
package eval

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Case categories. A negative case passes correctness by honestly declining.
const (
	CategorySingleHop   = "single-hop"
	CategoryMultiHop    = "multi-hop"
	CategoryCrossSource = "cross-source"
	CategoryNegative    = "negative"
)

// categories is the closed set, for validation.
var categories = map[string]bool{
	CategorySingleHop:   true,
	CategoryMultiHop:    true,
	CategoryCrossSource: true,
	CategoryNegative:    true,
}

// Case is one graded question, loaded from evals/cases/<id>.yaml.
type Case struct {
	ID       string `yaml:"id"`
	Question string `yaml:"question"`
	// ExpectedAnswer is what correctness grades against; for a negative case, the decline.
	ExpectedAnswer string `yaml:"expected_answer"`
	// ExpectedSources are substrings of an evidence row's external_id, title, or
	// URL, since Jira keys and Gmail/Notion ids aren't stable.
	ExpectedSources []string `yaml:"expected_sources"`
	Category        string   `yaml:"category"`
	// MaxToolCalls is the efficiency budget.
	MaxToolCalls int `yaml:"max_tool_calls"`
}

// LoadCases reads and validates every *.yaml case in dir, in sorted order.
func LoadCases(dir string) ([]Case, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read cases directory: %w", err)
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		// Other files are an error, so a misnamed case can't silently drop out.
		if !strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml") {
			return nil, fmt.Errorf("unexpected file %s in cases directory: cases must be *.yaml", entry.Name())
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("no *.yaml cases in %s", dir)
	}

	cases := make([]Case, 0, len(names))
	seen := make(map[string]string, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read case %s: %w", name, err)
		}

		var c Case
		decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
		// Reject unknown fields so a typo doesn't silently become a zero default.
		decoder.KnownFields(true)
		if err := decoder.Decode(&c); err != nil {
			return nil, fmt.Errorf("parse case %s: %w", name, err)
		}

		if err := validateCase(c); err != nil {
			return nil, fmt.Errorf("case %s: %w", name, err)
		}
		if prev, dup := seen[c.ID]; dup {
			return nil, fmt.Errorf("case %s: id %q already used by %s", name, c.ID, prev)
		}
		seen[c.ID] = name
		cases = append(cases, c)
	}
	return cases, nil
}

// validateCase enforces the invariants grading depends on.
func validateCase(c Case) error {
	if strings.TrimSpace(c.ID) == "" {
		return errors.New("id is required")
	}
	if strings.TrimSpace(c.Question) == "" {
		return errors.New("question is required")
	}
	if strings.TrimSpace(c.ExpectedAnswer) == "" {
		return errors.New("expected_answer is required")
	}
	if !categories[c.Category] {
		return fmt.Errorf("category %q is not one of single-hop, multi-hop, cross-source, negative", c.Category)
	}
	if c.MaxToolCalls <= 0 {
		return errors.New("max_tool_calls must be positive")
	}
	// A negative case can't expect sources.
	if c.Category == CategoryNegative && len(c.ExpectedSources) > 0 {
		return errors.New("negative cases must not list expected_sources")
	}
	if c.Category != CategoryNegative && len(c.ExpectedSources) == 0 {
		return errors.New("non-negative cases must list at least one expected source")
	}
	return nil
}
