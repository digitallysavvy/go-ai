package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/util/*.test.ts cases whose Go counterpart is in
// pkg/ai. TS `undefined` has no Go value; where a case needs it the row says
// so.

func tsPC14JSON(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	require.NoError(t, json.Unmarshal([]byte(s), &v))
	return v
}

// canonical-hash.test.ts: canonicalJSON and hashCanonical (pkg/ai/tool_approval_signature.go).
func TestTSPortCore14_CanonicalHash(t *testing.T) {
	canon := func(v interface{}) string {
		b, err := canonicalJSON(v)
		require.NoError(t, err)
		return string(b)
	}
	hash := func(v interface{}) string {
		h, err := hashCanonical(v)
		require.NoError(t, err)
		return h
	}

	// TS: packages/ai/src/util/canonical-hash.test.ts :: canonicalJSON > is independent of key insertion order
	t.Run("canonicalJSON is independent of key insertion order", func(t *testing.T) {
		// Go maps have no insertion order; the two literals stand for the two orders.
		assert.Equal(t, canon(map[string]interface{}{"b": float64(2), "a": float64(1)}), canon(tsPC14JSON(t, `{"a":1,"b":2}`)))
		assert.Equal(t, canon(tsPC14JSON(t, `{"b":2,"a":1}`)), canon(tsPC14JSON(t, `{"a":1,"b":2}`)))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: canonicalJSON > sorts keys recursively
	t.Run("canonicalJSON sorts keys recursively", func(t *testing.T) {
		in := map[string]interface{}{
			"b": map[string]interface{}{"y": 1, "x": 2},
			"a": []interface{}{3, map[string]interface{}{"d": 1, "c": 2}},
		}
		assert.Equal(t, `{"a":[3,{"c":2,"d":1}],"b":{"x":2,"y":1}}`, canon(in))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: canonicalJSON > serializes primitives and null/undefined
	// Not made: canonicalJSON(undefined) === undefined (Go has no undefined value).
	t.Run("canonicalJSON serializes primitives and null", func(t *testing.T) {
		assert.Equal(t, "null", canon(nil))
		assert.Equal(t, `"x"`, canon("x"))
		assert.Equal(t, "42", canon(42))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: canonicalJSON > preserves undefined array element positions
	// Go cannot express an undefined element; nil (null) stands in, so the
	// assertion is that an element keeps its position and an empty array differs.
	t.Run("canonicalJSON preserves array element positions", func(t *testing.T) {
		assert.Equal(t, "[]", canon([]interface{}{}))
		assert.Equal(t, "[null]", canon([]interface{}{nil}))
		assert.Equal(t, `{"values":[null]}`, canon(map[string]interface{}{"values": []interface{}{nil}}))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: hashCanonical > produces a stable base64url digest
	t.Run("hashCanonical produces a stable base64url digest", func(t *testing.T) {
		d := hash(map[string]interface{}{"a": 1, "b": 2})
		assert.Regexp(t, `^[A-Za-z0-9_-]+$`, d)
		assert.Equal(t, d, hash(map[string]interface{}{"a": 1, "b": 2}))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: hashCanonical > is independent of key order
	t.Run("hashCanonical is independent of key order", func(t *testing.T) {
		assert.Equal(t, hash(tsPC14JSON(t, `{"a":1,"b":2}`)), hash(tsPC14JSON(t, `{"b":2,"a":1}`)))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: hashCanonical > changes when the value changes
	t.Run("hashCanonical changes when the value changes", func(t *testing.T) {
		assert.NotEqual(t, hash(map[string]interface{}{"a": 1}), hash(map[string]interface{}{"a": 2}))
	})
	// TS: packages/ai/src/util/canonical-hash.test.ts :: hashCanonical > distinguishes empty arrays from arrays containing undefined
	// nil (null) stands in for undefined.
	t.Run("hashCanonical distinguishes empty arrays from arrays with an element", func(t *testing.T) {
		assert.NotEqual(t, hash([]interface{}{}), hash([]interface{}{nil}))
		assert.NotEqual(t, hash(map[string]interface{}{"values": []interface{}{}}), hash(map[string]interface{}{"values": []interface{}{nil}}))
	})
}

// is-deep-equal-data.test.ts against isDeepEqualJSONData (validate_tool_approvals.go).
func TestTSPortCore14_IsDeepEqualData(t *testing.T) {
	eq := func(a, b interface{}) bool { return isDeepEqualJSONData(a, b) }
	obj := func(s string) interface{} { return tsPC14JSON(t, s) }

	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should check if two primitives are equal
	t.Run("primitives", func(t *testing.T) {
		assert.True(t, eq(float64(1), float64(1)))
		assert.False(t, eq(float64(1), float64(2)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should return false for different types
	t.Run("different types", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":1}`), float64(1)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should return false for null values compared with objects
	t.Run("null values compared with objects", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":1}`), nil))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should identify two equal objects
	t.Run("equal objects", func(t *testing.T) {
		assert.True(t, eq(obj(`{"a":1,"b":2}`), obj(`{"a":1,"b":2}`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should identify two objects with different values
	t.Run("different values", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":1,"b":2}`), obj(`{"a":1,"b":3}`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should identify two objects with different number of keys
	t.Run("different number of keys", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":1,"b":2}`), obj(`{"a":1,"b":2,"c":3}`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should handle nested objects
	t.Run("nested objects", func(t *testing.T) {
		assert.True(t, eq(obj(`{"a":{"c":1},"b":2}`), obj(`{"a":{"c":1},"b":2}`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should detect inequality in nested objects
	t.Run("inequality in nested objects", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":{"c":1},"b":2}`), obj(`{"a":{"c":2},"b":2}`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should compare arrays correctly
	t.Run("arrays", func(t *testing.T) {
		assert.True(t, eq(obj(`[1,2,3]`), obj(`[1,2,3]`)))
		assert.False(t, eq(obj(`[1,2,3]`), obj(`[1,2,4]`)))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should return false for null comparison with object
	t.Run("null comparison with object", func(t *testing.T) {
		assert.False(t, eq(obj(`{"a":1}`), nil))
	})
	// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should distinguish between array and object with same enumerable properties
	t.Run("array and object with the same enumerable properties", func(t *testing.T) {
		assert.False(t, eq(obj(`{"0":"one","1":"two","length":2}`), obj(`["one","two"]`)))
	})
}

// data-url.test.ts: GetTextFromDataURL (data_url.go).
func TestTSPortCore14_GetTextFromDataURL(t *testing.T) {
	cases := []struct {
		name, title, url, msg string
	}{
		// TS: packages/ai/src/util/data-url.test.ts :: getTextFromDataUrl > should throw InvalidArgumentError for a malformed data URL
		{"malformed", "", "not-a-data-url", "Invalid argument for parameter dataUrl: Invalid data URL format"},
		// TS: packages/ai/src/util/data-url.test.ts :: getTextFromDataUrl > should throw InvalidArgumentError when the data URL cannot be decoded
		// TS stubs atob to throw; the input 'invalid-base64' is not valid base64 either, so Go's decoder fails on the TS input without a stub.
		{"cannot be decoded", "", "data:text/plain;base64,invalid-base64", "Invalid argument for parameter dataUrl: Error decoding data URL"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := GetTextFromDataURL(c.url)
			var iae *providererrors.InvalidArgumentError
			require.True(t, errors.As(err, &iae), "%v", err)
			assert.Equal(t, "dataUrl", iae.Field)
			assert.Equal(t, c.url, iae.Value)
			assert.Equal(t, c.msg, err.Error())
		})
	}
}

// notify.test.ts: Notify (notify.go). TS async callbacks are Go callbacks that
// block; a thrown error is a panic. Start order of concurrent callbacks is not
// asserted where TS asserts it (goroutines).
func TestTSPortCore14_Notify(t *testing.T) {
	ctx := context.Background()
	type ev struct{ Value string }
	var mu sync.Mutex
	var calls []string
	rec := func(s string) { mu.Lock(); calls = append(calls, s); mu.Unlock() }
	reset := func() { mu.Lock(); calls = nil; mu.Unlock() }
	got := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), calls...) }

	// TS: packages/ai/src/util/notify.test.ts :: notify > callback invocation > should call a single callback with the event
	t.Run("single callback", func(t *testing.T) {
		reset()
		Notify(ctx, ev{"hello"}, func(_ context.Context, e ev) { rec(e.Value) })
		assert.Equal(t, []string{"hello"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > callback invocation > should call all callbacks when given an array
	t.Run("all callbacks of a list", func(t *testing.T) {
		reset()
		Notify(ctx, ev{"hello"},
			func(_ context.Context, e ev) { rec("first: " + e.Value) },
			func(_ context.Context, e ev) { rec("second: " + e.Value) })
		assert.ElementsMatch(t, []string{"first: hello", "second: hello"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > callback invocation > should handle undefined callbacks
	t.Run("undefined callbacks", func(t *testing.T) {
		assert.NotPanics(t, func() { Notify[ev](ctx, ev{"hello"}, nil) })
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > callback invocation > should handle omitted callbacks
	t.Run("omitted callbacks", func(t *testing.T) {
		assert.NotPanics(t, func() { Notify(ctx, ev{"hello"}) })
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > async support > should await async callbacks before continuing
	t.Run("awaits slow callbacks", func(t *testing.T) {
		reset()
		Notify(ctx, "test", func(context.Context, string) { time.Sleep(10 * time.Millisecond); rec("async done") })
		rec("after notify")
		assert.Equal(t, []string{"async done", "after notify"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > async support > should run async callbacks in parallel and await all of them
	t.Run("parallel and awaits all", func(t *testing.T) {
		reset()
		release := make(chan struct{})
		slowStarted := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			Notify(ctx, "test",
				func(context.Context, string) { rec("slow start"); close(slowStarted); <-release; rec("slow end") },
				func(context.Context, string) { <-slowStarted; rec("fast start"); rec("fast end") })
		}()
		// the fast callback ends while the slow one is still blocked (parallel)
		require.Eventually(t, func() bool { return len(got()) == 3 }, 5*time.Second, time.Millisecond)
		select {
		case <-done:
			t.Fatal("Notify returned before the slow callback finished")
		default:
		}
		assert.Equal(t, []string{"slow start", "fast start", "fast end"}, got())
		close(release)
		<-done
		assert.Equal(t, []string{"slow start", "fast start", "fast end", "slow end"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > error handling > should catch errors in a single callback without breaking
	t.Run("error in a single callback", func(t *testing.T) {
		reset()
		Notify(ctx, "test", func(context.Context, string) { rec("before throw"); panic(errors.New("callback error")) })
		rec("after notify")
		assert.Equal(t, []string{"before throw", "after notify"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > error handling > should catch errors in array callbacks and continue to next
	t.Run("error in a list continues to the next", func(t *testing.T) {
		reset()
		Notify(ctx, "test",
			func(context.Context, string) { rec("first before throw"); panic(errors.New("first error")) },
			func(context.Context, string) { rec("second runs") })
		assert.ElementsMatch(t, []string{"first before throw", "second runs"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > error handling > should catch async rejection without breaking
	// A Go callback has no rejection; a panic after blocking is the nearest input.
	t.Run("late failure of a blocking callback", func(t *testing.T) {
		reset()
		Notify(ctx, "test", func(context.Context, string) {
			rec("async before reject")
			time.Sleep(time.Millisecond)
			panic(errors.New("async error"))
		})
		rec("after notify")
		assert.Equal(t, []string{"async before reject", "after notify"}, got())
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > type safety > should preserve event type through to callback
	t.Run("event reaches the callback unchanged", func(t *testing.T) {
		type myEvent struct {
			ToolName   string
			Input      map[string]string
			StepNumber int
		}
		var received []myEvent
		Notify(ctx, myEvent{"getWeather", map[string]string{"location": "San Francisco"}, 2},
			func(_ context.Context, e myEvent) { received = append(received, e) })
		assert.Equal(t, []myEvent{{"getWeather", map[string]string{"location": "San Francisco"}, 2}}, received)
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > type safety > should work with complex nested event types
	t.Run("complex nested event", func(t *testing.T) {
		type nested struct {
			Model struct{ Provider, ModelID string }
			Steps []int
		}
		var e nested
		e.Model.Provider, e.Model.ModelID, e.Steps = "openai", "gpt-4o", []int{0, 1}
		var received []map[string]interface{}
		Notify(ctx, e, func(_ context.Context, ev nested) {
			received = append(received, map[string]interface{}{"provider": ev.Model.Provider, "totalSteps": len(ev.Steps)})
		})
		assert.Equal(t, []map[string]interface{}{{"provider": "openai", "totalSteps": 2}}, received)
	})
	// TS: packages/ai/src/util/notify.test.ts :: notify > multiple sequential notifications > should handle repeated calls with the same callback
	t.Run("repeated calls with the same callback", func(t *testing.T) {
		var events []string
		cb := func(_ context.Context, s string) { events = append(events, s) }
		Notify(ctx, "first", cb)
		Notify(ctx, "second", cb)
		Notify(ctx, "third", cb)
		assert.Equal(t, []string{"first", "second", "third"}, events)
	})
}

// prepare-headers.test.ts against textStreamResponseHead (text_stream_response.go),
// the Go prepareHeaders. Not made: the TS default value 'application/json' (Go's
// default for this helper is text/plain; charset=utf-8, fixed in the function).
func TestTSPortCore14_PrepareHeaders(t *testing.T) {
	const def = "text/plain; charset=utf-8"
	// TS: packages/ai/src/util/prepare-headers.test.ts :: prepareHeaders > should set Content-Type header if not present
	t.Run("sets Content-Type if not present", func(t *testing.T) {
		_, _, h := textStreamResponseHead(&TextStreamResponseInit{Headers: map[string]string{}})
		assert.Equal(t, def, h.Get("Content-Type"))
	})
	// TS: packages/ai/src/util/prepare-headers.test.ts :: prepareHeaders > should not overwrite existing Content-Type header
	t.Run("does not overwrite existing Content-Type", func(t *testing.T) {
		_, _, h := textStreamResponseHead(&TextStreamResponseInit{Headers: map[string]string{"Content-Type": "text/html"}})
		assert.Equal(t, "text/html", h.Get("Content-Type"))
	})
	// TS: packages/ai/src/util/prepare-headers.test.ts :: prepareHeaders > should handle undefined init
	t.Run("undefined init", func(t *testing.T) {
		_, _, h := textStreamResponseHead(nil)
		assert.Equal(t, def, h.Get("Content-Type"))
	})
	// TS: packages/ai/src/util/prepare-headers.test.ts :: prepareHeaders > should handle init headers as Headers object
	t.Run("init headers", func(t *testing.T) {
		_, _, h := textStreamResponseHead(&TextStreamResponseInit{Headers: map[string]string{"init": "foo"}})
		assert.Equal(t, "foo", h.Get("init"))
		assert.Equal(t, def, h.Get("Content-Type"))
	})
	// TS: packages/ai/src/util/prepare-headers.test.ts :: prepareHeaders > should handle Response object headers
	t.Run("response headers", func(t *testing.T) {
		_, _, h := textStreamResponseHead(&TextStreamResponseInit{Headers: map[string]string{"init": "foo", "extra": "bar"}})
		assert.Equal(t, "foo", h.Get("init"))
		assert.Equal(t, "bar", h.Get("extra"))
		assert.Equal(t, def, h.Get("Content-Type"))
	})
}

// prepare-retries.test.ts against GatewayMaxRetries (generate.go).
func TestTSPortCore14_PrepareRetries(t *testing.T) {
	// TS: packages/ai/src/util/prepare-retries.test.ts :: should set default values correctly when no input is provided
	t.Run("default maxRetries", func(t *testing.T) {
		assert.Equal(t, 2, GatewayMaxRetries(&testutil.MockLanguageModel{}, nil))
	})
}

// merge-objects.test.ts against mergeUIMaps (ui_message_stream.go), the merge
// TS updateMessageMetadata applies (mergeObjects).
func TestTSPortCore14_MergeObjects(t *testing.T) {
	obj := func(s string) map[string]interface{} { return tsPC14JSON(t, s).(map[string]interface{}) }

	// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should merge two flat objects
	t.Run("flat objects", func(t *testing.T) {
		target, source := obj(`{"a":1,"b":2}`), obj(`{"b":3,"c":4}`)
		assert.Equal(t, obj(`{"a":1,"b":3,"c":4}`), mergeUIMaps(target, source))
		assert.Equal(t, obj(`{"a":1,"b":2}`), target)
		assert.Equal(t, obj(`{"b":3,"c":4}`), source)
	})
	// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should not pollute Object.prototype via __proto__
	// Go has no Object.prototype; asserted: the key is not merged.
	t.Run("__proto__ is not merged", func(t *testing.T) {
		result := mergeUIMaps(map[string]interface{}{}, obj(`{"__proto__":{"polluted":true}}`))
		assert.NotContains(t, result, "polluted")
		assert.NotContains(t, result, "__proto__")
	})
	// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should ignore __proto__, constructor, and prototype keys
	t.Run("dangerous keys are ignored", func(t *testing.T) {
		result := mergeUIMaps(obj(`{"existing":"ok"}`), obj(`{"__proto__":{"a":1},"constructor":{"prototype":{"b":2}},"prototype":{"c":3},"safe":"value"}`))
		assert.Equal(t, obj(`{"existing":"ok","safe":"value"}`), result)
	})
	// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should ignore dangerous keys nested in mergeable objects
	t.Run("dangerous keys nested are ignored", func(t *testing.T) {
		result := mergeUIMaps(obj(`{"metadata":{"user":"alice"}}`), obj(`{"metadata":{"__proto__":{"polluted":true},"role":"admin"}}`))
		assert.Equal(t, obj(`{"user":"alice","role":"admin"}`), result["metadata"])
	})
}

// simulate-readable-stream.test.ts against SimulateReadableStream (util_compat.go).
// Not made (withheld rows): the initialDelayInMs / null delay options and the
// injectable delay, which the Go function does not have.
func TestTSPortCore14_SimulateReadableStream(t *testing.T) {
	drain := func(s provider.TextStream) []provider.StreamChunk {
		var out []provider.StreamChunk
		for {
			c, err := s.Next()
			if errors.Is(err, io.EOF) {
				return out
			}
			require.NoError(t, err)
			out = append(out, *c)
		}
	}
	// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should create a readable stream with provided values
	t.Run("provided values", func(t *testing.T) {
		in := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"}, {Type: provider.ChunkTypeText, Text: "c"}}
		assert.Equal(t, in, drain(SimulateReadableStream(in, 0)))
	})
	// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should handle empty values array
	t.Run("empty values", func(t *testing.T) {
		c, err := SimulateReadableStream(nil, 0).Next()
		assert.Nil(t, c)
		assert.ErrorIs(t, err, io.EOF)
	})
	// TS: packages/ai/src/util/simulate-readable-stream.test.ts :: simulateReadableStream > should handle different types of values
	// TS chunks are objects {id, text}; Go chunks are StreamChunk (ID, Text).
	t.Run("object values", func(t *testing.T) {
		in := []provider.StreamChunk{{Type: provider.ChunkTypeText, ID: "1", Text: "hello"}, {Type: provider.ChunkTypeText, ID: "2", Text: "world"}}
		assert.Equal(t, in, drain(SimulateReadableStream(in, 0)))
	})
}
