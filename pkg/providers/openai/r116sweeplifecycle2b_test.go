package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116, slice sweep-lifecycle2b: openAIBatchResultsStream beyond the Close
// contract: files served one after the other, an upstream failure on a later
// file, a body cut mid-line, ctx cancel while blocked, an abandoned consumer.

const r116bLine = `{"id":"r","custom_id":"c%d","error":{"code":"x","message":"m"}}` + "\n"

func r116bStream(t *testing.T, srv *httptest.Server, ctx context.Context, files ...string) *openAIBatchResultsStream {
	t.Helper()
	return newOpenAIBatchResultsStream(ctx, NewBatch(New(Config{APIKey: "k", BaseURL: srv.URL})), files, nil)
}

func r116bWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func TestR116Sweep2bBatchResultsStreamExits(t *testing.T) {
	t.Run("two-files-then-clean-eof-and-next-after-eof", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, strings.Replace(r116bLine, "%d", "1", 1))
		}))
		defer srv.Close()
		s := r116bStream(t, srv, context.Background(), "f1", "f2")
		n := 0
		r116bWithin(t, "drain", func() {
			for {
				_, err := s.Next()
				if errors.Is(err, io.EOF) {
					return
				}
				if err != nil {
					t.Errorf("err = %v", err)
					return
				}
				n++
			}
		})
		if n != 2 {
			t.Errorf("items = %d, want 2", n)
		}
		r116bWithin(t, "Next after EOF + Close", func() {
			if _, err := s.Next(); !errors.Is(err, io.EOF) {
				t.Errorf("Next after EOF = %v", err)
			}
			_ = s.Close()
			_ = s.Close()
		})
	})
	t.Run("second-file-5xx-error-is-terminal-for-the-stream", func(t *testing.T) {
		var gets atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if gets.Add(1) != 2 { // files 1 and 3 are fine, file 2 fails
				_, _ = io.WriteString(w, strings.Replace(r116bLine, "%d", "1", 1))
				return
			}
			http.Error(w, `{"error":{"message":"boom"}}`, 500)
		}))
		defer srv.Close()
		s := r116bStream(t, srv, context.Background(), "f1", "f2", "f3")
		r116bWithin(t, "drain", func() {
			if _, err := s.Next(); err != nil {
				t.Fatal(err)
			}
			_, err := s.Next()
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("a 5xx on the second file = %v, want an error", err)
			}
			// after the error the stream must not go on to serve file 3 as if nothing happened
			if item, err2 := s.Next(); err2 == nil {
				t.Errorf("Next after a stream error served %+v from a later file (results of the failed file were skipped silently)", item)
			}
		})
	})
	t.Run("body-cut-mid-line", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"id":"r","custom_id":"c1","err`)
		}))
		defer srv.Close()
		s := r116bStream(t, srv, context.Background(), "f1")
		r116bWithin(t, "Next", func() {
			if _, err := s.Next(); err == nil || errors.Is(err, io.EOF) {
				t.Errorf("a truncated final line ended the stream as %v", err)
			}
		})
		_ = s.Close()
	})
	t.Run("ctx-cancel-while-blocked", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		s := r116bStream(t, srv, ctx, "f1")
		got := make(chan error, 1)
		go func() { _, err := s.Next(); got <- err }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case err := <-got:
			if err == nil {
				t.Error("no error after cancel")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("blocked Next ignored the ctx cancel")
		}
		r116bWithin(t, "Close", func() { _ = s.Close() })
	})
	t.Run("abandoned-consumer-close-releases-the-request", func(t *testing.T) {
		var open atomic.Int32
		released := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			open.Add(1)
			_, _ = io.WriteString(w, strings.Replace(r116bLine, "%d", "1", 1))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			released <- struct{}{}
		}))
		defer srv.Close()
		s := r116bStream(t, srv, context.Background(), "f1")
		if _, err := s.Next(); err != nil {
			t.Fatal(err)
		}
		_ = s.Close() // never read again
		select {
		case <-released:
		case <-time.After(5 * time.Second):
			t.Fatal("the server never saw the request end after Close of an abandoned stream")
		}
	})
}
