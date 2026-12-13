package agent

import (
	"errors"
	"slices"
	"strings"

	"cortex/internal/tools"
)

// ErrNoChosenSources marks a run limited to sources its workspace does not
// have. Permanent for the job, like ErrNoSources.
var ErrNoChosenSources = errors.New("agent: none of the chosen sources is available")

// knowledgeBaseTool spans every source, so it cannot honour a subset.
const knowledgeBaseTool = "search_knowledge_base"

// toolSource returns the source a tool belongs to by name prefix, or "" for
// none (the knowledge base).
func toolSource(name string) string {
	for _, s := range []string{"jira", "notion", "gmail"} {
		if strings.HasPrefix(name, s+"_") {
			return s
		}
	}
	return ""
}

// restrictSources limits a run to the chosen sources. A nil or all-covering
// choice returns reg and src unchanged so the prompt stays byte-identical;
// otherwise excluded sources' tools and the knowledge base are dropped.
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
