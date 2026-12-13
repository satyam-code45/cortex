package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"

	"cortex/internal/rag"
)

// IndexSourceQueue is the River queue indexing jobs run on, separate so a long
// crawl can't starve agent runs.
const IndexSourceQueue = "index_source"

// IndexSourceArgs identifies the source to reindex.
type IndexSourceArgs struct {
	Source string `json:"source"`
}

// Kind is River's stable identifier for this job type. Persisted in river_job,
// so renaming it orphans queued jobs.
func (IndexSourceArgs) Kind() string { return "index_source" }

// IndexSourceWorker runs one source crawl. The logic lives in rag.Indexer.
type IndexSourceWorker struct {
	river.WorkerDefaults[IndexSourceArgs]

	indexer *rag.Indexer
	logger  *slog.Logger
}

// NewIndexSourceWorker builds the worker.
func NewIndexSourceWorker(indexer *rag.Indexer, logger *slog.Logger) (*IndexSourceWorker, error) {
	if indexer == nil {
		return nil, errors.New("jobs: indexer is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &IndexSourceWorker{indexer: indexer, logger: logger}, nil
}

// Work reindexes the job's source. Errors are retried: crawl failures are
// usually rate limits. Only documents already written are skipped on retry;
// INDEX_MAX_DOCUMENTS bounds the cost.
func (w *IndexSourceWorker) Work(ctx context.Context, job *river.Job[IndexSourceArgs]) error {
	w.logger.Info("index job started",
		"source", job.Args.Source, "job_id", job.ID, "attempt", job.Attempt)

	stats, err := w.indexer.IndexSource(ctx, job.Args.Source)
	if err != nil {
		// Unknown sources never become known; cancel instead of retrying.
		if errors.Is(err, rag.ErrUnknownSource) {
			w.logger.Error("index job cancelled: unknown source",
				"source", job.Args.Source, "job_id", job.ID)
			return river.JobCancel(fmt.Errorf("unknown source %q", job.Args.Source))
		}
		return fmt.Errorf("index source %s: %w", job.Args.Source, err)
	}

	w.logger.Info("index job finished",
		"source", stats.Source, "fetched", stats.Fetched, "changed", stats.Changed,
		"unchanged", stats.Unchanged, "chunks", stats.Chunks, "job_id", job.ID)
	return nil
}
