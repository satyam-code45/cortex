package agent

import (
	"errors"
	"slices"
	"strings"

	"cortex/internal/tools"
)

// ErrNoChosenSources marks a run whose question was limited to sources the
// run's workspace does not have (say, only Gmail, for a user with no Gmail
// connected). Permanent for the life of the job, like ErrNoSources.
var ErrNoChosenSources = errors.New("agent: none of the chosen sources is available")

// knowledgeBaseTool searches the indexed corpus across every source at once,
// so it cannot honour a choice that leaves a source out.
const knowledgeBaseTool = "search_knowledge_base"

// toolSource names the source a tool reaches by its prefix ("jira_search_issues"
// is jira), or "" for a tool that belongs to no source (the Claude Code
// delegate, the knowledge base).
func toolSource(name string) string {
	for _, s := range []string{"jira", "notion", "gmail"} {
		if strings.HasPrefix(name, s+"_") {
			return s
		}
	}
	return ""
}

// restrictSources limits a run to the sources chosen for its question.
//
// A nil choice, or one that covers every source the registry reaches, changes
// nothing: the registry and sources come back as they are, so an unrestricted
// demo run keeps its byte-identical prompt. Otherwise the excluded sources'
// tools (reads and writes alike) leave the registry, and so does the knowledge
// base, which cannot be held to a subset.
//
// ponytail: the knowledge base is dropped whole; filtering its SQL by
// source = ANY($sources) would keep it for restricted runs.
func restrictSources(reg *tools.Registry, src Sources, chosen []string) (*tools.Registry, Sources, error) {
	if len(chosen) == 0 {
		return reg, src, nil
	}
	var available, kept []string
	for _, name := range reg.Names() {
		if s := toolSource(name); s != "" && !slices.Contains(available, s) {
			available = append(available, s)
		}
	}
	slices.Sort(available)
	for _, s := range available {
		if slices.Contains(chosen, s) {
			kept = append(kept, s)
		}
	}
	if len(kept) == len(available) {
		return reg, src, nil
	}
	filtered := reg.Filter(func(name string) bool {
		if name == knowledgeBaseTool {
			return false
		}
		s := toolSource(name)
		return s == "" || slices.Contains(kept, s)
	})
	restricted := Sources{Mode: src.Mode, Connected: kept, Chosen: true}
	if len(kept) == 0 {
		return filtered, restricted, ErrNoChosenSources
	}
	return filtered, restricted, nil
}
