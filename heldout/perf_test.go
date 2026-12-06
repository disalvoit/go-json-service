package heldout_test

// Perf budget for the G7 checkpoint: the same service, measured instead of
// argued about. The starter re-builds and re-encodes the whole list on every
// GET; this test says what that costs and refuses the cheap answer.
//
//	go test ./heldout/ -run Perf -v

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tasks"
)

const (
	perfTasks      = 10000
	budgetNsPerOp  = 250_000 // 250 µs for the whole 10 000-task list
	budgetBytesOp  = 64 << 10
	budgetAllocsOp = 24
)

// discard is a ResponseWriter that keeps no body, so the benchmark measures
// the handler instead of the recorder's memcpy.
type discard struct{ h http.Header }

func (d discard) Header() http.Header         { return d.h }
func (d discard) Write(p []byte) (int, error) { return len(p), nil }
func (d discard) WriteHeader(int)             {}

func seedViaAPI(tb testing.TB, n int) *tasks.Service {
	tb.Helper()
	svc := tasks.New()
	h := svc.Handler()
	for i := 0; i < n; i++ {
		body := fmt.Sprintf(`{"title":"task %d"}`, i+1)
		req := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			tb.Fatalf("seed POST %d = %d", i, rec.Code)
		}
	}
	return svc
}

func TestPerfListEncodingBudget(t *testing.T) {
	svc := seedViaAPI(t, perfTasks)
	h := svc.Handler()

	req := httptest.NewRequest(http.MethodGet, "/tasks", nil) // one request: NewRequest costs 4 KB by itself
	w := discard{h: http.Header{}}
	r := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			h.ServeHTTP(w, req)
		}
	})
	t.Logf("GET /tasks over %d tasks: %d ns/op, %d B/op, %d allocs/op",
		perfTasks, r.NsPerOp(), r.AllocedBytesPerOp(), r.AllocsPerOp())

	if ns := r.NsPerOp(); ns > budgetNsPerOp {
		t.Errorf("ns/op %d over budget %d: the list is being rebuilt per request", ns, budgetNsPerOp)
	}
	if b := r.AllocedBytesPerOp(); b > budgetBytesOp {
		t.Errorf("B/op %d over budget %d", b, budgetBytesOp)
	}
	if a := r.AllocsPerOp(); a > budgetAllocsOp {
		t.Errorf("allocs/op %d over budget %d", a, budgetAllocsOp)
	}
}

// TestListReflectsWrites is the test a cache has to earn: any write after a
// read must be visible on the next list, or the fast path is serving stale
// data.
func TestPerfListReflectsWrites(t *testing.T) {
	svc := seedViaAPI(t, 3)
	h := svc.Handler()

	list := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tasks", nil))
		return rec.Body.String()
	}
	if got := list(); !strings.Contains(got, `"task 1"`) {
		t.Fatalf("first list: %s", got)
	}

	req := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(`{"title":"after the read"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d", rec.Code)
	}
	if got := list(); !strings.Contains(got, `"after the read"`) {
		t.Fatalf("list after a write is stale: %s", got)
	}

	u, _ := url.Parse("/tasks/1")
	req = httptest.NewRequest(http.MethodDelete, u.String(), nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := list(); strings.Contains(got, `"task 1"`) {
		t.Fatalf("list after a delete still holds the task: %s", got)
	}
}
