package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/jobs"
)

// Enqueue transactionality: the chat insert and the job commit or roll back
// together. Needs real Postgres with River's schema (`make migrate-test`).

// testDatabaseLockID namespaces the advisory lock serializing DB tests across
// packages ("cortex" in hex).
const testDatabaseLockID = int64(0x636F72746578)

// testPool connects to TEST_DATABASE_URL and truncates. Skips when unset.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database-backed test")
	}
	assertNotDevDatabase(t, dsn)

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping TEST_DATABASE_URL: %v", err)
	}
	// Serialize truncating tests across packages with a session advisory lock.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire test database connection: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", testDatabaseLockID); err != nil {
		conn.Release()
		t.Fatalf("lock test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", testDatabaseLockID); err != nil {
			t.Errorf("unlock test database: %v", err)
		}
		conn.Release()
	})

	if _, err := pool.Exec(ctx, "TRUNCATE users CASCADE"); err != nil {
		t.Fatalf("truncate application tables: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE river_job"); err != nil {
		t.Fatalf("truncate river_job (has `make migrate-test` run?): %v", err)
	}
	return pool
}

func assertNotDevDatabase(t *testing.T, dsn string) {
	t.Helper()
	name, err := databaseName(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if devDSN := os.Getenv("DATABASE_URL"); devDSN != "" {
		if devName, err := databaseName(devDSN); err == nil && devName == name {
			t.Fatalf("TEST_DATABASE_URL points at the development database %q; tests truncate it", name)
		}
	}
	if !strings.HasSuffix(name, "_test") {
		t.Fatalf("TEST_DATABASE_URL database %q must end in _test; tests truncate it", name)
	}
}

// databaseName extracts the database name without echoing the DSN (it carries
// the password).
func databaseName(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		// Not %w: *url.Error formats the raw URL, password included.
		return "", errors.New("invalid DSN")
	}
	name := strings.TrimPrefix(u.Path, "/")
	if name == "" {
		return "", errors.New("DSN has no database name")
	}
	return name, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func queryInt(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return n
}

// The job is visible only after the caller commits, and names its run.
func TestEnqueueAgentRunCommitsWithCallerWork(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	queue, err := jobs.New(jobs.Config{Pool: pool, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("build queue: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck // no-op after commit

	var userID, conversationID, runID uuid.UUID
	if err := tx.QueryRow(ctx,
		`INSERT INTO users (email) VALUES ('enqueue@cortex.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO conversations (user_id, title) VALUES ($1, 'q') RETURNING id`, userID).
		Scan(&conversationID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO agent_runs (conversation_id, query, status) VALUES ($1, 'q', 'pending') RETURNING id`,
		conversationID).Scan(&runID); err != nil {
		t.Fatalf("insert agent_run: %v", err)
	}

	if err := queue.EnqueueAgentRun(ctx, tx, runID); err != nil {
		t.Fatalf("EnqueueAgentRun: %v", err)
	}

	if n := queryInt(t, pool, `SELECT count(*) FROM river_job`); n != 0 {
		t.Errorf("river_job = %d before commit, want 0", n)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM agent_runs`); n != 0 {
		t.Errorf("agent_runs = %d before commit, want 0", n)
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	if n := queryInt(t, pool, `SELECT count(*) FROM agent_runs WHERE id = $1`, runID); n != 1 {
		t.Errorf("agent_runs = %d after commit, want 1", n)
	}

	var kind, queueName, state, jobRunID string
	if err := pool.QueryRow(ctx,
		`SELECT kind, queue, state::text, args->>'run_id' FROM river_job`).
		Scan(&kind, &queueName, &state, &jobRunID); err != nil {
		t.Fatalf("load river_job: %v", err)
	}
	if want := (jobs.AgentRunArgs{}).Kind(); kind != want {
		t.Errorf("job kind = %q, want %q", kind, want)
	}
	if queueName != jobs.AgentRunQueue {
		t.Errorf("job queue = %q, want %q", queueName, jobs.AgentRunQueue)
	}
	if state != "available" {
		t.Errorf("job state = %q, want available", state)
	}
	if jobRunID != runID.String() {
		t.Errorf("job args run_id = %q, want %q (a job for a different run looks up a missing row)",
			jobRunID, runID)
	}
	if n := queryInt(t, pool, `SELECT count(*) FROM river_job`); n != 1 {
		t.Errorf("river_job = %d after commit, want exactly 1", n)
	}
}

// If the caller's transaction rolls back, so does the job.
func TestEnqueueAgentRunRollsBackWithCallerWork(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	queue, err := jobs.New(jobs.Config{Pool: pool, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("build queue: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}

	var userID, conversationID, runID uuid.UUID
	if err := tx.QueryRow(ctx,
		`INSERT INTO users (email) VALUES ('rollback@cortex.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO conversations (user_id, title) VALUES ($1, 'q') RETURNING id`, userID).
		Scan(&conversationID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO agent_runs (conversation_id, query, status) VALUES ($1, 'q', 'pending') RETURNING id`,
		conversationID).Scan(&runID); err != nil {
		t.Fatalf("insert agent_run: %v", err)
	}
	if err := queue.EnqueueAgentRun(ctx, tx, runID); err != nil {
		t.Fatalf("EnqueueAgentRun: %v", err)
	}

	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	for _, table := range []string{"users", "conversations", "agent_runs", "river_job"} {
		if n := queryInt(t, pool, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s = %d after rollback, want 0", table, n)
		}
	}
}

func TestAgentRunArgsPayload(t *testing.T) {
	if got := (jobs.AgentRunArgs{}).Kind(); got != "agent_run" {
		t.Errorf("Kind() = %q, want %q (renaming it orphans every queued job)", got, "agent_run")
	}
	if jobs.AgentRunQueue != "agent_runs" {
		t.Errorf("AgentRunQueue = %q, want %q", jobs.AgentRunQueue, "agent_runs")
	}
}

func TestInsertOnlyQueueStartStop(t *testing.T) {
	pool := testPool(t)
	queue, err := jobs.New(jobs.Config{Pool: pool, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("build queue: %v", err)
	}
	if err := queue.Start(context.Background()); err != nil {
		t.Errorf("Start on an insert-only queue: %v", err)
	}
	if err := queue.Stop(context.Background()); err != nil {
		t.Errorf("Stop on an insert-only queue: %v", err)
	}
}

func TestNewRequiresPool(t *testing.T) {
	if _, err := jobs.New(jobs.Config{Logger: discardLogger()}); err == nil {
		t.Error("jobs.New accepted a nil pool, want an error")
	}
}

// EnqueueIndexSource must actually reach River: UniqueOpts is validated at
// insert time, not by the compiler, so only a real insert proves it.
func TestEnqueueIndexSourceInsertsAJob(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	queue, err := jobs.New(jobs.Config{Pool: pool, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("build queue: %v", err)
	}

	if err := queue.EnqueueIndexSource(ctx, "notion"); err != nil {
		t.Fatalf("EnqueueIndexSource: %v", err)
	}

	var kind, queueName, state string
	var args []byte
	if err := pool.QueryRow(ctx,
		`SELECT kind, queue, state, args FROM river_job ORDER BY id DESC LIMIT 1`).
		Scan(&kind, &queueName, &state, &args); err != nil {
		t.Fatalf("read river_job: %v", err)
	}
	if kind != "index_source" {
		t.Errorf("kind = %q, want index_source", kind)
	}
	if queueName != jobs.IndexSourceQueue {
		t.Errorf("queue = %q, want %q", queueName, jobs.IndexSourceQueue)
	}
	// Decoded: Postgres normalizes jsonb formatting.
	var decoded jobs.IndexSourceArgs
	if err := json.Unmarshal(args, &decoded); err != nil {
		t.Fatalf("decode river_job.args: %v", err)
	}
	if decoded.Source != "notion" {
		t.Errorf("args.source = %q, want notion", decoded.Source)
	}

	// A second request for a pending source collapses into the first.
	if err := queue.EnqueueIndexSource(ctx, "notion"); err != nil {
		t.Fatalf("second EnqueueIndexSource: %v", err)
	}
	var notionJobs int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM river_job WHERE kind = 'index_source' AND args->>'source' = 'notion'`).
		Scan(&notionJobs); err != nil {
		t.Fatalf("count river_job: %v", err)
	}
	if notionJobs != 1 {
		t.Errorf("notion index jobs = %d, want 1 (the duplicate must collapse)", notionJobs)
	}

	if err := queue.EnqueueIndexSource(ctx, "jira"); err != nil {
		t.Fatalf("EnqueueIndexSource(jira): %v", err)
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM river_job WHERE kind = 'index_source'`).Scan(&total); err != nil {
		t.Fatalf("count river_job: %v", err)
	}
	if total != 2 {
		t.Errorf("index jobs = %d, want 2 (one per source)", total)
	}
}
