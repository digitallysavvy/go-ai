package workflow

import (
	"net/http"
	"sync/atomic"
	"testing"
)

type r120confAReadPanicBody struct{ closed *atomic.Int32 }

func (b r120confAReadPanicBody) Read([]byte) (int, error) { panic("read boom") }
func (b r120confAReadPanicBody) Close() error             { b.closed.Add(1); return nil }

// confA: the chat transport closes a failed response whose Read panics.
func TestR120confAChatTransportBodyClosedWhenReadPanics(t *testing.T) {
	var closed atomic.Int32
	resp := &http.Response{StatusCode: 500, Header: http.Header{}, Body: r120confAReadPanicBody{&closed}}
	func() {
		defer func() { _ = recover() }()
		_ = failedFetchChatError(resp, "http://x.test/")
	}()
	if closed.Load() != 1 {
		t.Fatalf("Body.Close calls = %d after a Read that panicked, want 1", closed.Load())
	}
}
