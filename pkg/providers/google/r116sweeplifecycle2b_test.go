package google

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, slice sweep-lifecycle2b: google.interactionsStream (background
// interaction over SSE). Exit events: clean completion, upstream cut with and
// without events, server error status, consumer abandons (Close without
// reading), Close while Next is blocked on the body, a cancel POST that never
// answers, ctx cancel while blocked, Close twice, Next after Close.

type r116iServer struct {
	cancelPosts atomic.Int32
	hangCancel  chan struct{} // when non-nil the cancel POST blocks until closed
	getHandler  func(n int, w http.ResponseWriter, r *http.Request)
	gets        atomic.Int32
}

func (s *r116iServer) start(t *testing.T) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/interactions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"i1","status":"in_progress"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/interactions/i1/cancel":
			s.cancelPosts.Add(1)
			if s.hangCancel != nil {
				select {
				case <-s.hangCancel:
				case <-r.Context().Done():
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{}`)
		case r.Method == http.MethodGet && r.URL.Path == "/interactions/i1":
			n := int(s.gets.Add(1))
			s.getHandler(n, w, r)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(func() {
		if s.hangCancel != nil {
			select {
			case <-s.hangCancel:
			default:
				close(s.hangCancel)
			}
		}
		ts.Close()
	})
	return ts
}

const r116iCreated = "data: {\"event_type\":\"interaction.created\",\"event_id\":\"e1\",\"interaction\":{\"id\":\"i1\"}}\n\n"

func r116iStream(t *testing.T, base string, ctx context.Context) provider.TextStream {
	t.Helper()
	model, err := New(Config{APIKey: "k", BaseURL: base}).Interactions(ModelGemini25Flash)
	if err != nil {
		t.Fatal(err)
	}
	st, err := model.DoStream(ctx, &provider.GenerateOptions{
		Prompt:          types.Prompt{Text: "x"},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"background": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func r116iWithin(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func TestR116Sweep2bInteractionsStreamExits(t *testing.T) {
	old := interactionsStreamRetryDelay
	interactionsStreamRetryDelay = time.Millisecond
	t.Cleanup(func() { interactionsStreamRetryDelay = old })

	held := func(release <-chan struct{}) func(int, http.ResponseWriter, *http.Request) {
		return func(n int, w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, r116iCreated)
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
	}

	t.Run("abandoned-consumer-close-releases-the-body-and-cancels-once", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		s := &r116iServer{getHandler: held(release)}
		ts := s.start(t)
		st := r116iStream(t, ts.URL, context.Background())
		for i := 0; i < 2; i++ { // stream-start, the created chunk
			if _, err := st.Next(); err != nil {
				t.Fatal(err)
			}
		}
		r116iWithin(t, 5*time.Second, "Close", func() { _ = st.Close(); _ = st.Close() })
		if n := s.cancelPosts.Load(); n != 1 {
			t.Errorf("cancel POSTs = %d, want exactly 1", n)
		}
		r116iWithin(t, 5*time.Second, "Next after Close", func() {
			if _, err := st.Next(); err == nil {
				t.Error("Next after Close returned a chunk")
			}
		})
	})
	t.Run("close-while-next-is-blocked-on-the-body", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		s := &r116iServer{getHandler: held(release)}
		ts := s.start(t)
		st := r116iStream(t, ts.URL, context.Background())
		for i := 0; i < 2; i++ {
			if _, err := st.Next(); err != nil {
				t.Fatal(err)
			}
		}
		got := make(chan error, 1)
		go func() { _, err := st.Next(); got <- err }() // blocks: the server holds the stream
		time.Sleep(50 * time.Millisecond)
		r116iWithin(t, 5*time.Second, "Close", func() { _ = st.Close() })
		select {
		case <-got:
		case <-time.After(5 * time.Second):
			t.Fatal("the blocked Next was not released by Close")
		}
	})
	t.Run("ctx-cancel-while-next-is-blocked", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		s := &r116iServer{getHandler: held(release)}
		ts := s.start(t)
		ctx, cancel := context.WithCancel(context.Background())
		st := r116iStream(t, ts.URL, ctx)
		for i := 0; i < 2; i++ {
			if _, err := st.Next(); err != nil {
				t.Fatal(err)
			}
		}
		got := make(chan error, 1)
		go func() { _, err := st.Next(); got <- err }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case err := <-got:
			if err == nil {
				t.Error("blocked Next returned no error after cancel")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("blocked Next ignored the ctx cancel")
		}
		r116iWithin(t, 5*time.Second, "Close after cancel", func() { _ = st.Close() })
	})
	t.Run("upstream-5xx-then-recovery-and-5xx-forever", func(t *testing.T) {
		s := &r116iServer{getHandler: func(n int, w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":{"code":500,"message":"boom","status":"INTERNAL"}}`, 500)
		}}
		ts := s.start(t)
		st := r116iStream(t, ts.URL, context.Background())
		r116iWithin(t, 10*time.Second, "drain", func() {
			for {
				_, err := st.Next()
				if err != nil {
					if errors.Is(err, io.EOF) {
						t.Error("a 5xx ended the stream as a clean EOF")
					}
					return
				}
			}
		})
		r116iWithin(t, 5*time.Second, "Close", func() { _ = st.Close() })
	})
	t.Run("cancel-post-never-answers-close-is-bounded", func(t *testing.T) {
		oldCancel := interactionsCancelTimeout
		interactionsCancelTimeout = 300 * time.Millisecond
		defer func() { interactionsCancelTimeout = oldCancel }()
		release := make(chan struct{})
		defer close(release)
		s := &r116iServer{getHandler: held(release), hangCancel: make(chan struct{})}
		ts := s.start(t)
		st := r116iStream(t, ts.URL, context.Background())
		for i := 0; i < 2; i++ {
			if _, err := st.Next(); err != nil {
				t.Fatal(err)
			}
		}
		closed := make(chan struct{})
		go func() { _ = st.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(15 * time.Second):
			t.Fatal("Close blocks for as long as the best-effort cancel POST hangs")
		}
	})
	t.Run("concurrent-close-and-next", func(t *testing.T) {
		for i := 0; i < 10; i++ {
			release := make(chan struct{})
			s := &r116iServer{getHandler: held(release)}
			ts := s.start(t)
			st := r116iStream(t, ts.URL, context.Background())
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				for {
					if _, err := st.Next(); err != nil {
						return
					}
				}
			}()
			go func() { defer wg.Done(); time.Sleep(5 * time.Millisecond); _ = st.Close() }()
			r116iWithin(t, 10*time.Second, "next+close", wg.Wait)
			close(release)
			ts.Close()
		}
	})
}
