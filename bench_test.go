package tasks

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// seed fills the store directly: building 10 000 tasks through the handler
// would dominate the benchmark with POST work, not with the read path.
func seed(n int) *Service {
	s := New()
	for i := 0; i < n; i++ {
		id := strconv.Itoa(i + 1)
		s.items[id] = &Task{ID: id, Title: "task " + id}
	}
	s.n = n
	return s
}

// nopWriter is a ResponseWriter that keeps no body: httptest.ResponseRecorder
// copies every response into a buffer, so it measures the harness, not the
// handler (480 KB/op of pure memcpy on the 10k list).
type nopWriter struct{ h http.Header }

func newNop() *nopWriter                         { return &nopWriter{h: http.Header{}} }
func (w *nopWriter) Header() http.Header         { return w.h }
func (w *nopWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *nopWriter) WriteHeader(int)             {}

func benchGet(b *testing.B, svc *Service, path string) {
	h := svc.Handler()
	// One request, reused: httptest.NewRequest allocates a 4 KB bufio reader
	// per call, which is harness cost, not handler cost.
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := newNop()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.ServeHTTP(w, req)
	}
}

func BenchmarkList10k(b *testing.B) { benchGet(b, seed(10000), "/tasks") }
func BenchmarkList1k(b *testing.B)  { benchGet(b, seed(1000), "/tasks") }
func BenchmarkGetOne(b *testing.B)  { benchGet(b, seed(10000), "/tasks/5000") }
