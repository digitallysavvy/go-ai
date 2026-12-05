package workflow

import (
	"encoding/json"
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

// confA hot path: ajvMarshal runs per validated value; guard.Call adds nothing.
func TestR120confAAjvMarshalAllocs(t *testing.T) {
	v := map[string]interface{}{"a": 1.0, "b": "x"}
	with := testing.AllocsPerRun(200, func() { _, _, _, _ = ajvMarshal(v) })
	without := testing.AllocsPerRun(200, func() { _, _ = jsonMarshalForAllocs(v) })
	if with > without+1 {
		t.Fatalf("ajvMarshal allocs %.1f vs bare json.Marshal %.1f", with, without)
	}
}

func jsonMarshalForAllocs(v interface{}) ([]byte, error) { return json.Marshal(v) }
