package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"cortex/internal/api"
	"cortex/internal/auth"
)

const devUserEmail = "dev@cortex.local"

// testAPIToken is the static bearer token test routers accept.
const testAPIToken = "test-api-token"

// stubEnqueuer is a hand-written api.Enqueuer that records what was queued.
// When err is set, every enqueue fails, so tests can check the transaction rolls back.
type stubEnqueuer struct {
	mu      sync.Mutex
	err     error
	runIDs  []uuid.UUID
	indexed []string

	// writes and resumed record the actions and runs queued by approval tests.
	writes  []uuid.UUID
	resumed []uuid.UUID

	// lastIndexFinishedAt configures NewestFinalizedIndexJob; the zero value
	// means no index job has ever finished (no cooldown).
	lastIndexFinishedAt time.Time
}

var _ api.Enqueuer = (*stubEnqueuer)(nil)

func (s *stubEnqueuer) EnqueueAgentRun(_ context.Context, _ pgx.Tx, runID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runIDs = append(s.runIDs, runID)
	return s.err
}

// EnqueueExecuteWrite records a queued write execution. A failing enqueue must
// roll back the approval, or the decision would never be acted on.
func (s *stubEnqueuer) EnqueueExecuteWrite(_ context.Context, _ pgx.Tx, actionID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, actionID)
	return s.err
}

// EnqueueResumeRun records a queued run continuation.
func (s *stubEnqueuer) EnqueueResumeRun(_ context.Context, _ pgx.Tx, runID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resumed = append(s.resumed, runID)
	return s.err
}

// queuedWrites returns the actions queued for execution.
func (s *stubEnqueuer) queuedWrites() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.writes...)
}

// queuedResumes returns the runs queued to continue.
func (s *stubEnqueuer) queuedResumes() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.resumed...)
}

// EnqueueIndexSource records a queued reindex.
func (s *stubEnqueuer) EnqueueIndexSource(_ context.Context, source string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexed = append(s.indexed, source)
	return s.err
}

func (s *stubEnqueuer) NewestFinalizedIndexJob(_ context.Context) (time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastIndexFinishedAt, !s.lastIndexFinishedAt.IsZero(), nil
}

func (s *stubEnqueuer) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runIDs)
}

func (s *stubEnqueuer) lastRunID(t *testing.T) uuid.UUID {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.runIDs) == 0 {
		t.Fatal("enqueuer was never called")
	}
	return s.runIDs[len(s.runIDs)-1]
}

// stubDB satisfies api.DB without Postgres. Every query fails loudly so tests
// can assert a request was rejected before any database work.
type stubDB struct {
	pingErr  error
	beginErr error
	begins   int
}

func (d *stubDB) Begin(_ context.Context) (pgx.Tx, error) {
	d.begins++
	if d.beginErr != nil {
		return nil, d.beginErr
	}
	return nil, errors.New("stubDB: Begin is not supported; this test must not reach the database")
}

func (d *stubDB) Ping(_ context.Context) error { return d.pingErr }

func (d *stubDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errStubDBQuery
}

func (d *stubDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, errStubDBQuery
}

func (d *stubDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	// The one query the bearer-auth middleware makes before any handler runs.
	if strings.Contains(sql, "INSERT INTO users") {
		email := devUserEmail
		if len(args) == 1 {
			if s, ok := args[0].(string); ok {
				email = s
			}
		}
		return userRow{email: email}
	}
	return errRow{}
}

// stubUserID is the fixed id userRow scans.
var stubUserID = uuid.MustParse("00000000-0000-0000-0000-00000000d0d0")

// userRow satisfies the UpsertUser scan (id, email, created_at, name,
// avatar_url, google_sub, use_demo_workspace).
type userRow struct{ email string }

func (r userRow) Scan(dest ...any) error {
	if len(dest) != 7 {
		return fmt.Errorf("userRow: %d scan destinations, want 7", len(dest))
	}
	*(dest[0].(*uuid.UUID)) = stubUserID
	*(dest[1].(*string)) = r.email
	*(dest[2].(*pgtype.Timestamptz)) = pgtype.Timestamptz{Time: time.Unix(0, 0).UTC(), Valid: true}
	*(dest[3].(**string)) = nil
	*(dest[4].(**string)) = nil
	*(dest[5].(**string)) = nil
	*(dest[6].(*bool)) = false
	return nil
}

// errStubDBQuery is returned by every stubDB query path.
var errStubDBQuery = errors.New("stubDB: queries are not supported; this test must not reach the database")

// errRow is a pgx.Row that always fails, so a stray QueryRow surfaces as a test failure.
type errRow struct{}

func (errRow) Scan(_ ...any) error { return errStubDBQuery }

// localRequest builds a request with a loopback Host and the test bearer token.
// httptest's default Host, example.com, would be rejected by hostCheck with 421.
func localRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "localhost:8080"
	req.Header.Set("Authorization", "Bearer "+testAPIToken)
	return req
}

// anonymousRequest is localRequest without credentials.
func anonymousRequest(method, target string, body io.Reader) *http.Request {
	req := localRequest(method, target, body)
	req.Header.Del("Authorization")
	return req
}

// humanRequest builds a request carrying a session cookie for devUserEmail.
// Write decisions refuse the operator token, so their tests must arrive as a person.
func humanRequest(t *testing.T, pool *pgxpool.Pool, method, target string, body io.Reader) *http.Request {
	t.Helper()
	req := anonymousRequest(method, target, body)
	cookie, _ := createSessionForEmail(t, pool, devUserEmail)
	req.AddCookie(cookie)
	return req
}

// putJSONAsHuman is putJSON for an endpoint that refuses the operator token.
func putJSONAsHuman(
	t *testing.T,
	pool *pgxpool.Pool,
	h http.Handler,
	target, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := humanRequest(t, pool, http.MethodPut, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// withTestAuth enables bearer auth, acting as the dev user.
func withTestAuth(deps api.Deps) api.Deps {
	deps.APIToken = testAPIToken
	deps.BearerEmail = devUserEmail
	return deps
}

// giveLLMKey stores a fake-ciphertext LLM key row so POST /api/chat passes the BYOK check.
func giveLLMKey(t *testing.T, pool *pgxpool.Pool, email string) {
	t.Helper()
	ctx := context.Background()
	var userID uuid.UUID
	if err := pool.QueryRow(ctx,
		"INSERT INTO users (email) VALUES ($1) ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email RETURNING id",
		email).Scan(&userID); err != nil {
		t.Fatalf("insert user %s: %v", email, err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO user_llm_keys (user_id, provider, key_ciphertext, key_last4) VALUES ($1, 'openai', '\\x00'::bytea, '0000') ON CONFLICT (user_id) DO NOTHING",
		userID); err != nil {
		t.Fatalf("insert llm key for %s: %v", email, err)
	}
}

// createSessionForEmail inserts a user and a live session via auth.NewSessionToken,
// returning the browser cookie and the user's id.
func createSessionForEmail(t *testing.T, pool *pgxpool.Pool, email string) (*http.Cookie, uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	var userID uuid.UUID
	if err := pool.QueryRow(ctx,
		"INSERT INTO users (email) VALUES ($1) ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email RETURNING id",
		email).Scan(&userID); err != nil {
		t.Fatalf("insert user %s: %v", email, err)
	}
	token, hash, err := auth.NewSessionToken()
	if err != nil {
		t.Fatalf("mint session token: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')",
		userID, hash); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	return &http.Cookie{Name: auth.SessionCookieName, Value: token}, userID
}

// discardLogger keeps test output readable; handlers log errors on purpose.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// testDatabaseLockID namespaces the advisory lock that serializes DB tests across packages.
const testDatabaseLockID = int64(0x636F72746578)

// testPool connects to TEST_DATABASE_URL and truncates the core tables.
// Tests skip when the variable is unset.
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
	// Truncating users cascades to everything. Packages run in parallel, so a session
	// advisory lock keeps another package's TRUNCATE out of this test.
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
		t.Fatalf("truncate test database: %v", err)
	}
	return pool
}

// queryInt runs a scalar query. Assertions use raw SQL, not the sqlc code under test.
func queryInt(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return n
}

// assertNotDevDatabase refuses to run against DATABASE_URL: testPool truncates
// users, which would wipe real data.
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

// databaseName extracts the database name from a DSN without leaking the password in errors.
func databaseName(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		// Not %w: *url.Error formats the raw URL, password included.
		return "", errors.New("invalid DSN")
	}
	name := strings.TrimPrefix(u.Path, "/")
	if name == "" {
		return "", fmt.Errorf("DSN has no database name")
	}
	return name, nil
}
