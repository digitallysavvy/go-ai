package google

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TestR104integInteractionsCloseWhileNextRuns closes a resumable Interactions
// stream from the test goroutine while another goroutine is inside Next
// (StreamTextResult.Close does this on a mid-stream close). Close reads the
// completion state and the reader that Next writes, and both sides record
// the cancel request: under -race this failed while those fields were plain.
func TestR104integInteractionsCloseWhileNextRuns(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	// The detector sees the conflicting accesses only when both land in its
	// history window: repeat so one run fails reliably without the fix.
	for i := 0; i < 20; i++ {
		r104integInteractionsCloseOnce(t, srv.URL)
	}
	if n := gets.Load(); n != 0 {
		t.Fatalf("stream reconnected %d times after Close, want 0", n)
	}
}

func r104integInteractionsCloseOnce(t *testing.T, baseURL string) {
	t.Helper()
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := &interactionsStream{
		ctx:           context.Background(),
		client:        New(Config{APIKey: "k", BaseURL: baseURL}).client,
		reader:        pr,
		parser:        streaming.NewSSEParser(pr),
		interactionID: "i1",
		transformID:   "i1",
		open:          map[int]*interactionOpenBlock{},
		resumable:     true,
	}
	first := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		signalled := false
		for {
			if _, err := s.Next(); err != nil {
				break
			}
			if !signalled {
				signalled = true
				close(first)
			}
		}
		if !signalled {
			close(first)
		}
	}()
	<-first
	_, _ = io.WriteString(pw, "data: {\"event_type\":\"interaction.completed\",\"event_id\":\"e1\",\"interaction\":{\"id\":\"i1\",\"status\":\"completed\"}}\n\n")
	_ = s.Close()
	<-done
	if _, err := s.Next(); err == nil {
		t.Fatal("Next after Close returned a chunk, want an error")
	}
}

// TestR104integInteractionsCloseStopsReconnect: a Close that lands while
// Next is blocked on an open interaction ends the stream; Next does not
// reconnect with a new GET after the reader it was reading is closed.
func TestR104integInteractionsCloseStopsReconnect(t *testing.T) {
	shortRetryDelay(t)
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := &interactionsStream{
		ctx:           context.Background(),
		client:        New(Config{APIKey: "k", BaseURL: srv.URL}).client,
		reader:        pr,
		parser:        streaming.NewSSEParser(pr),
		interactionID: "i1",
		transformID:   "i1",
		open:          map[int]*interactionOpenBlock{},
		resumable:     true,
	}
	if _, err := s.Next(); err != nil { // stream-start
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() {
		for {
			if _, err := s.Next(); err != nil {
				errc <- err
				return
			}
		}
	}()
	_, _ = io.WriteString(pw, "data: {\"event_type\":\"interaction.created\",\"event_id\":\"e1\",\"interaction\":{\"id\":\"i1\",\"status\":\"in_progress\"}}\n\n")
	_ = s.Close()
	if err := <-errc; err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
	if n := gets.Load(); n != 0 {
		t.Fatalf("stream reconnected %d times after Close, want 0", n)
	}
}
