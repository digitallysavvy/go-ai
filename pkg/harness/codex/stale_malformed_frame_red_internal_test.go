//go:build tsportred

package codex

import (
	"strings"
	"testing"
	"time"
)

// Owner's property: an undecodable frame arriving after an abort surfaces as
// exactly one error part on the live turn, and the turn then continues
// normally. RED by design (finding, not fixed): the decode error has no seq,
// so it reaches the live turn, which forwards it and settles with that error.
// Build tag tsportred.
func TestTSPortRedStaleMalformedFrameAfterAbortTurnContinues(t *testing.T) {
	_, conn, second, live := scmSetup(t)
	conn.in <- []byte(`{"type":"finish","seq":2,"finishReason":{"unified":"stop"},"totalUsage":{}}`)
	time.Sleep(200 * time.Millisecond)
	select {
	case <-second.Done():
		t.Fatalf("live turn settled by the malformed frame: %v (parts %q)", second.Err(), live.joined())
	default:
	}
	conn.in <- []byte(`{"type":"text-delta","seq":3,"id":"new","delta":"ok"}`)
	conn.in <- []byte(`{"type":"finish","seq":4,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`)
	scmWait(t, second.Done(), "the live turn")
	if got := live.joined(); !strings.HasPrefix(got, "error,") || strings.Count(got, "error") != 1 {
		t.Fatalf("parts = %q", got)
	}
}
