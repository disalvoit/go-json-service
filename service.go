package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Task is the resource the API serves.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// Service is an in-memory task store plus the HTTP surface in front of it.
type Service struct {
	mu    sync.RWMutex
	n     int
	items map[string]*Task
	list  []byte // encoded body of GET /tasks; nil when a write has invalidated it
}

// New returns an empty service.
func New() *Service { return &Service{items: map[string]*Task{}} }

// Handler returns the HTTP handler for the API.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/tasks", s.handleTasks)
	mux.HandleFunc("/tasks/", s.handleTask)
	mux.HandleFunc("/debug/slow", s.handleSlow)
	mux.HandleFunc("/debug/panic", s.handlePanic)
	return mux
}

// Serve runs the server on ln until ctx is cancelled, then stops it.
func (s *Service) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler()}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// ---------------------------------------------------------------- handlers

func (s *Service) handleTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		body := s.listBody()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	case http.MethodPost:
		var in struct {
			Title string `json:"title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.n++
		t := &Task{ID: strconv.Itoa(s.n), Title: in.Title}
		s.items[t.ID] = t
		s.list = nil // invalidate the encoded list
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, t)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Service) handleTask(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Path[len("/tasks/"):]
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		t, ok := s.items[id]
		s.mu.RUnlock()
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, t)
	case http.MethodDelete:
		s.mu.Lock()
		_, ok := s.items[id]
		delete(s.items, id)
		s.list = nil
		s.mu.Unlock()
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleSlow is a diagnostic route: it is the request that has to survive a
// shutdown. Nothing else in the API takes long enough to prove the claim.
func (s *Service) handleSlow(w http.ResponseWriter, r *http.Request) {
	time.Sleep(400 * time.Millisecond)
	writeJSON(w, http.StatusOK, map[string]string{"slept": "400ms"})
}

// handlePanic is a diagnostic route: it is the failure the middleware has to
// contain without taking the connection with it.
func (s *Service) handlePanic(w http.ResponseWriter, r *http.Request) {
	panic("handler exploded")
}

// ------------------------------------------------------------------ helpers

// listBody returns the encoded list, rebuilding it only when a write has
// invalidated it. Fast path: a read lock, no copy, no encoding. Two concurrent
// misses rebuild once, because the second one re-checks under the write lock.
func (s *Service) listBody() []byte {
	s.mu.RLock()
	body := s.list
	s.mu.RUnlock()
	if body != nil {
		return body
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list == nil {
		out := make([]*Task, 0, len(s.items))
		for _, t := range s.items {
			out = append(out, t)
		}
		sort.Slice(out, func(i, j int) bool { return lessID(out[i].ID, out[j].ID) })
		b, err := json.Marshal(out)
		if err != nil { // unreachable: every field of Task is a string or a bool
			panic(err)
		}
		s.list = b
	}
	return s.list
}

func lessID(a, b string) bool {
	ia, ea := strconv.Atoi(a)
	ib, eb := strconv.Atoi(b)
	if ea == nil && eb == nil {
		return ia < ib
	}
	return a < b
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "encoding error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
