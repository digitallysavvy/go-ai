package http

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// faultyError is an error value that came back from caller code (a
// RoundTripper's, an http.Client's, an io.Reader's) whose method `method`
// (Error, Is, As, Unwrap) misbehaves: it fires one fault of the matrix, or
// blocks until release is closed (entered is closed when it blocks).
type faultyError struct {
	method  string
	fire    func()
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (e *faultyError) misbehave(method string) {
	if e.method != method {
		return
	}
	if e.fire != nil {
		e.fire()
		return
	}
	e.once.Do(func() { close(e.entered) })
	<-e.release
}

func (e *faultyError) Error() string        { e.misbehave("Error"); return "faulty transport error" }
func (e *faultyError) Is(target error) bool { e.misbehave("Is"); return false }
func (e *faultyError) As(target any) bool   { e.misbehave("As"); return false }
func (e *faultyError) Unwrap() error        { e.misbehave("Unwrap"); return nil }

var faultyMethods = []string{"Error", "Is", "As", "Unwrap"}

// inspectCells is the fault matrix of one site: the four fault kinds of
// faultcell and a method that blocks, across the four methods of an error.
// run is called in the child process.
func inspectCells(run func(t *testing.T, e *faultyError)) []faultcell.Cell {
	var cells []faultcell.Cell
	for _, m := range faultyMethods {
		for _, f := range faultcell.Faults {
			cells = append(cells, faultcell.Cell{Name: m + "-" + f.Name, Run: func(t *testing.T) {
				run(t, &faultyError{method: m, fire: f.Fire})
			}})
		}
		cells = append(cells, faultcell.Cell{Name: m + "-block", Run: func(t *testing.T) {
			e := &faultyError{method: m, entered: make(chan struct{}), release: make(chan struct{})}
			defer close(e.release)
			run(t, e)
		}})
	}
	return cells
}

// errorFaultText reports whether text is that of a routed fault of caller code.
func isRoutedFault(err error) bool {
	return err != nil && faultcell.IsFaultText(err.Error())
}

// Site 1: TransportErrorCtx reads the error a caller's http.Client or
// RoundTripper returned (errors.As, errors.Is, Error). It runs on the goroutine
// of the call (an SDK goroutine for a streaming call), so a fault of those
// methods must not end it: the result is an error that carries the fault, the
// call's goroutine goes on, and a method that blocks does not outlive a done
// request context.
func TestInspectSitesTransportErrorFaults(t *testing.T) {
	faultcell.RunAll(t, inspectCells(func(t *testing.T, e *faultyError) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if e.fire == nil {
			// a blocked method: the request ends (the caller cancels) and
			// the call must return, not wait for the method
			stop := make(chan struct{})
			defer close(stop)
			go func() {
				select {
				case <-e.entered:
					cancel()
				case <-stop:
				}
			}()
		}
		got := TransportErrorCtx(ctx, e)
		if got == nil {
			t.Fatal("TransportErrorCtx returned nil")
		}
		switch {
		case e.fire == nil:
		case e.method == "Error":
			// only the text could not be read: the error is returned behind
			// the fixed text (Spec-Change: v0.6.0 ruling 39, an unknown
			// error is returned as is, no longer a connection failure)
			if !strings.Contains(got.Error(), transportFallbackText) {
				t.Fatalf("result %q, want the fixed text", got.Error())
			}
			return
		case !isRoutedFault(got):
			t.Fatalf("result = %T, want an error that carries the fault of the %s method", got, e.method)
		}
		if _, retryable := got.(interface{ IsRetryable() bool }); retryable && e.method != "Error" {
			t.Fatalf("result %T is retryable although the error could not be classified", got)
		}
	}))
}

// Site 2: the Read error of a file part's Content is handed to the pipe the
// HTTP transport reads. net/http formats and inspects the errors it gets from a
// request body on its own goroutines; a fault of those methods must not end the
// process.
func TestInspectSitesMultipartReadErrorFaults(t *testing.T) {
	faultcell.RunAll(t, inspectCells(func(t *testing.T, e *faultyError) {
		// the text read of a blocking Error method ends at this bound, which
		// must not hold the pipe (and so Client.Do) for the real 5 s
		transportReadBound = 20 * time.Millisecond
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
		}))
		defer srv.Close()
		body, contentType, err := NewMultipartStreamBody([]MultipartStreamPart{
			{IsFile: true, Name: "f", Content: faultReader{e}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if e.fire == nil {
			stop := make(chan struct{})
			defer close(stop)
			go func() {
				select {
				case <-e.entered:
					cancel()
				case <-stop:
				}
			}()
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, body)
		req.Header.Set("Content-Type", contentType)
		// Do returns promptly, whatever method of the reader's error blocks
		var resp *http.Response
		var doErr error
		faultcell.Within(t, "Client.Do with a blocking reader error", func() { resp, doErr = http.DefaultClient.Do(req) })
		if doErr == nil {
			_ = resp.Body.Close()
		}
		_ = body.Close()
		if doErr == nil {
			t.Fatal("the upload succeeded although the reader failed")
		}
		// the failure reads without running the caller's methods again
		if text := doErr.Error(); e.method != "Error" && !strings.Contains(text, "faulty transport error") {
			t.Fatalf("the upload error %q lost the reader's text", text)
		}
	}))
}

type faultReader struct{ err error }

func (r faultReader) Read([]byte) (int, error) { return 0, r.err }

// The request ctx is NOT cancelled: a reader error whose method blocks must not
// hold the pipe (and so Client.Do) longer than transportReadBound (red when the
// bound is removed: the body ctx only ends at Close, which comes after Do).
func TestMultipartBlockedReaderErrorWithoutCancelDoesNotHoldDo(t *testing.T) {
	for _, m := range faultyMethods {
		t.Run(m, func(t *testing.T) {
			old := transportReadBound
			transportReadBound = 100 * time.Millisecond
			defer func() { transportReadBound = old }()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) }))
			defer srv.Close()
			e := &faultyError{method: m, entered: make(chan struct{}), release: make(chan struct{})}
			defer close(e.release)
			body, ct, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "f", Content: faultReader{e}}})
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, body)
			req.Header.Set("Content-Type", ct)
			res := make(chan error, 1)
			go func() { _, err := http.DefaultClient.Do(req); res <- err }()
			select {
			case <-res:
			case <-time.After(5 * time.Second):
				t.Fatalf("Client.Do still blocked after the reader error began blocking in %s (bound 100ms)", m)
			}
		})
	}
}
