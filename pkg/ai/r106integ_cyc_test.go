package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r106integSelfTwice holds itself under two keys: a walk that has only the
// depth cap and goes on past the member it cannot enter visits 2^10000
// nodes, so these probes pin the active-path tracking of cycleguard (round
// 106 audit: the round-105 probes passed with the tracking disabled).
func r106integSelfTwice() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}

// r106integSliceTwice is the same for a slice: it holds itself twice.
func r106integSliceTwice() []interface{} {
	s := make([]interface{}, 2)
	s[0], s[1] = s, s
	return s
}

func r106integWithin(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		// The walk cannot be stopped, and a goroutine left spinning would
		// slow every later test: end the test binary here (failure only).
		panic(name + ": did not finish on a map that holds itself twice")
	}
}

// r106integNamesCycle fails unless err reports the reference cycle (not the
// depth cap, which is what a walk without the active path would hit).
func r106integNamesCycle(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "reference cycle") || strings.Contains(err.Error(), "10000 levels") {
		t.Errorf("%s: err = %v, want the reference cycle named", name, err)
	}
}

func TestR106integCycleTrackingPinned(t *testing.T) {
	r106integWithin(t, "cloneApprovalJSON", func() { cloneApprovalJSON(r106integSelfTwice()) })
	r106integWithin(t, "cloneApprovalJSONSlice", func() { cloneApprovalJSON(r106integSliceTwice()) })
	r106integWithin(t, "cloneUIValue", func() { cloneUIValue(r106integSelfTwice()) })
	r106integWithin(t, "cloneUIValueSlice", func() { cloneUIValue(r106integSliceTwice()) })
	r106integWithin(t, "cloneUIMessageChunk", func() { cloneUIMessageChunk(UIMessageChunk(r106integSelfTwice())) })
	r106integWithin(t, "jsMergeUIMetadata", func() { jsMergeUIMetadata(r106integSelfTwice(), r106integSelfTwice()) })
	r106integWithin(t, "cloneSchemaMap", func() { cloneSchemaMap(r106integSelfTwice()) })
	r106integWithin(t, "buildStreamObjectResponseFormat", func() {
		_, _ = buildStreamObjectResponseFormat(StreamObjectOptions{OutputMode: ObjectModeArray, Schema: schema.NewSimpleJSONSchema(r106integSelfTwice())})
	})
	_, err := SignToolApproval([]byte("k"), "a", "b", "c", r106integSelfTwice())
	r106integNamesCycle(t, "SignToolApproval", err)
	_, err = VerifyToolApprovalSignature([]byte("k"), "AAAA", "a", "b", "c", r106integSelfTwice())
	r106integNamesCycle(t, "VerifyToolApprovalSignature", err)
	_, err = FingerprintTools([]types.Tool{{Name: "t", Parameters: r106integSelfTwice()}})
	r106integNamesCycle(t, "FingerprintTools", err)
}
