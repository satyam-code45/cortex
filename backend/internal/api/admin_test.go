package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cortex/internal/api"
)

// POST /api/admin/index enqueues one job per source, or one for the named source.

var indexSources = []string{"gmail", "jira", "notion"}

func newIndexRouter(enqueuer api.Enqueuer, sources []string) http.Handler {
	return api.NewRouter(withTestAuth(api.Deps{
		DB:           &stubDB{},
		Enqueuer:     enqueuer,
		Model:        testModel,
		IndexSources: sources,
		Logger:       discardLogger(),
	}))
}

func postIndex(t *testing.T, h http.Handler, body string, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := localRequest(http.MethodPost, "/api/admin/index", reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAdminIndexQueuesJobs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		body        string
		contentType string
		wantStatus  int
		wantQueued  []string
	}{
		{
			// A bodyless POST must still carry the JSON content type, which forces a preflight.
			name:        "no body reindexes every source",
			contentType: "application/json",
			wantStatus:  http.StatusAccepted,
			wantQueued:  indexSources,
		},
		{
			name:       "a bodyless request without a JSON content type is refused",
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:        "empty JSON object reindexes every source",
			body:        `{}`,
			contentType: "application/json",
			wantStatus:  http.StatusAccepted,
			wantQueued:  indexSources,
		},
		{
			name:        "a named source reindexes just that one",
			body:        `{"source":"notion"}`,
			contentType: "application/json",
			wantStatus:  http.StatusAccepted,
			wantQueued:  []string{"notion"},
		},
		{
			name:        "the source name is case-insensitive",
			body:        `{"source":"Notion"}`,
			contentType: "application/json",
			wantStatus:  http.StatusAccepted,
			wantQueued:  []string{"notion"},
		},
		{
			name:        "an unknown source is a client error",
			body:        `{"source":"slack"}`,
			contentType: "application/json",
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "a malformed body is a client error",
			body:        `{"source":`,
			contentType: "application/json",
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "a body without a JSON content type is refused",
			body:        `{"source":"notion"}`,
			contentType: "text/plain",
			wantStatus:  http.StatusUnsupportedMediaType,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			enqueuer := &stubEnqueuer{}
			h := newIndexRouter(enqueuer, indexSources)

			rec := postIndex(t, h, tt.body, tt.contentType)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus != http.StatusAccepted {
				if len(enqueuer.indexed) != 0 {
					t.Errorf("queued %v on a rejected request, want nothing", enqueuer.indexed)
				}
				return
			}

			var body struct {
				Queued []string `json:"queued"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response %q: %v", rec.Body.String(), err)
			}
			if !equalStringSlices(body.Queued, tt.wantQueued) {
				t.Errorf("queued = %v, want %v", body.Queued, tt.wantQueued)
			}
			if !equalStringSlices(enqueuer.indexed, tt.wantQueued) {
				t.Errorf("enqueuer received %v, want %v", enqueuer.indexed, tt.wantQueued)
			}
		})
	}
}

// A partial enqueue is a failure: a 202 for two of three sources reads as done.
func TestAdminIndexReportsAQueueFailure(t *testing.T) {
	t.Parallel()

	enqueuer := &stubEnqueuer{err: errStubDBQuery}
	h := newIndexRouter(enqueuer, indexSources)

	rec := postIndex(t, h, "", "application/json")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "stubDB") {
		t.Errorf("the error body leaks the internal failure: %q", rec.Body.String())
	}
}

// Without an indexer, the endpoint says so rather than pretending to queue.
func TestAdminIndexIsUnavailableWithoutSources(t *testing.T) {
	t.Parallel()

	enqueuer := &stubEnqueuer{}
	h := newIndexRouter(enqueuer, nil)

	rec := postIndex(t, h, "", "application/json")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 (body %q)", rec.Code, rec.Body.String())
	}
	if len(enqueuer.indexed) != 0 {
		t.Errorf("queued %v with no sources configured", enqueuer.indexed)
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
