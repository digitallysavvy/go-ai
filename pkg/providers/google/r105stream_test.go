package google

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

func r105streamNewInteractions(baseURL string, pr io.ReadCloser) *interactionsStream {
	return &interactionsStream{
		ctx:           context.Background(),
		client:        New(Config{APIKey: "k", BaseURL: baseURL}).client,
		reader:        pr,
		parser:        streaming.NewSSEParser(pr),
		interactionID: "i1",
		transformID:   "i1",
		open:          map[int]*interactionOpenBlock{},
		resumable:     true,
	}
}

// Next records io.EOF when it sees Close; a Close that runs after it must
// still send the cancel request (io.EOF is not a failure of the stream).
func TestR105streamCloseAfterNextSawCloseStillCancels(t *testing.T) {
	var cancels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			cancels.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := r105streamNewInteractions(srv.URL, pr)
	// The interleaving: Close stored closed, Next saw it and recorded io.EOF,
	// then Close took its snapshot.
	s.closed.Store(true)
	s.err = io.EOF
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n := cancels.Load(); n != 1 {
		t.Fatalf("cancel requests = %d, want 1", n)
	}
	if err := s.Close(); err != nil { // Close twice: no second cancel
		t.Fatal(err)
	}
	if n := cancels.Load(); n != 1 {
		t.Fatalf("cancel requests after second Close = %d, want 1", n)
	}
}

// Close from another goroutine while Next is reconnecting (the GET is in
// flight) returns promptly, and the body opened afterwards is closed, not
// installed: Next ends with io.EOF, Err is nil, no goroutine is left behind.
func TestR105streamCloseWhileNextReconnects(t *testing.T) {
	shortRetryDelay(t)
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var gets, cancels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			cancels.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		gets.Add(1)
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		// An open stream: a body that is installed instead of closed leaves
		// Next blocked reading it.
		<-r.Context().Done()
	}))
	defer srv.Close()
	defer srv.CloseClientConnections() // runs first: ends the open GET handlers
	before := runtime.NumGoroutine()

	pr, pw := io.Pipe()
	s := r105streamNewInteractions(srv.URL, pr)
	if _, err := s.Next(); err != nil { // stream-start
		t.Fatal(err)
	}
	_ = pw.Close() // the connection ends before the terminal event: reconnect
	nextErr := make(chan error, 1)
	go func() {
		_, err := s.Next()
		nextErr <- err
	}()
	<-started // Next is inside the reconnect GET

	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return while Next was reconnecting")
	}
	close(release)
	select {
	case err := <-nextErr:
		if err != io.EOF {
			t.Fatalf("Next = %v, want io.EOF", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Next did not return after the reconnect finished")
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("Next after the end = %v, want io.EOF", err)
	}
	if n := gets.Load(); n != 1 {
		t.Fatalf("GET requests = %d, want 1", n)
	}
	if n := cancels.Load(); n != 1 {
		t.Fatalf("cancel requests = %d, want 1", n)
	}
	srv.CloseClientConnections()
	r105streamWaitGoroutines(t, before)
}

// Close unblocks a Next that is blocked on the network read (the body is
// closed, not only a flag set) and Close twice is harmless.
func TestR105streamCloseUnblocksReadAndTwice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := r105streamNewInteractions(srv.URL, pr)
	if _, err := s.Next(); err != nil { // stream-start
		t.Fatal(err)
	}
	nextErr := make(chan error, 1)
	go func() {
		_, err := s.Next()
		nextErr <- err
	}()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-nextErr:
		if err != io.EOF {
			t.Fatalf("Next = %v, want io.EOF", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Next stayed blocked after Close")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
}

func r105streamWaitGoroutines(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before+1 {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: %d before, %d after", before, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
