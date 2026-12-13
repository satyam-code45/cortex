// Command eval runs the evaluation suite against the real agent.
//
// Each case in evals/cases/*.yaml is one graded agent run. Detail goes to
// evals/results/*.jsonl and the summary to eval_runs.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"cortex/internal/app"
	"cortex/internal/config"
	"cortex/internal/eval"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("eval failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	concurrency := flag.Int("concurrency", 4, "cases run in parallel")
	caseID := flag.String("case", "", "run only the case with this id")
	userEmail := flag.String("user", "eval@cortex.local", "email owning the eval's conversations")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// The real agent on live sources. BYOK off: evals use the server's key.
	deps, err := app.Build(ctx, cfg, logger, app.Options{})
	if err != nil {
		return err
	}
	defer deps.Close()

	cases, err := eval.LoadCases(config.RepoPath("./evals/cases"))
	if err != nil {
		return err
	}
	if *caseID != "" {
		selected := cases[:0]
		for _, c := range cases {
			if c.ID == *caseID {
				selected = append(selected, c)
			}
		}
		if len(selected) == 0 {
			return fmt.Errorf("no case with id %q in evals/cases", *caseID)
		}
		cases = selected[:1]
	}

	// Judges use the main model: the utility model graded inconsistently.
	grader, err := eval.NewGrader(deps.Provider, cfg.LLMModel, logger)
	if err != nil {
		return err
	}
	runner, err := eval.NewRunner(eval.RunnerConfig{
		DB:           deps.Pool,
		Orchestrator: deps.Orchestrator,
		Grader:       grader,
		Model:        cfg.LLMModel,
		Concurrency:  *concurrency,
		UserEmail:    *userEmail,
		Logger:       logger,
	})
	if err != nil {
		return err
	}

	startedAt := time.Now()
	sha := gitSHA()
	logger.Info("eval starting",
		"cases", len(cases), "concurrency", *concurrency, "git_sha", sha,
		"model", cfg.LLMModel, "judge_model", cfg.LLMModel)

	results := runner.Run(ctx, cases)

	path, err := eval.WriteJSONL(config.RepoPath("./evals/results"), sha, startedAt, results)
	if err != nil {
		return err
	}
	summary := eval.Summarize(results)
	// Persist only full-suite runs that weren't a provider outage, so the trend
	// table compares like with like.
	switch {
	case *caseID != "":
		logger.Info("eval: single-case run not persisted to eval_runs", "case", *caseID)
	case isProviderOutage(results):
		logger.Warn("eval: every case failed with zero tool calls — provider outage, not persisting to eval_runs")
	default:
		if err := eval.Persist(ctx, deps.Pool, sha, startedAt, summary); err != nil {
			return err
		}
	}

	fmt.Printf("\neval: %d cases, git %s, results %s\n\n", summary.Cases, sha, path)
	fmt.Println(summary.Render())
	return nil
}

// isProviderOutage reports whether every case failed before any tool call,
// meaning the LLM provider was down rather than the agent regressing.
func isProviderOutage(results []eval.CaseResult) bool {
	if len(results) == 0 {
		return false
	}
	for _, r := range results {
		if r.Status != "failed" || r.ToolCalls != 0 {
			return false
		}
	}
	return true
}

// gitSHA identifies the commit under evaluation, from git or GIT_SHA. Never
// fails: an unknown SHA isn't worth aborting a paid run.
func gitSHA() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err == nil {
		if sha := strings.TrimSpace(string(out)); sha != "" {
			return sha
		}
	}
	if sha := strings.TrimSpace(os.Getenv("GIT_SHA")); sha != "" {
		return sha
	}
	return "unknown"
}
