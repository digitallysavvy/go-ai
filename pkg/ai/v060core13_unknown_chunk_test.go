package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 33: TS toUIMessageChunk's exhaustive default throws
// `Unknown chunk type: ${type}` (to-ui-message-chunk.ts). Go's function has no
// error result, so it panics with *UnknownChunkTypeError (a TS throw from a
// synchronous call), like the other TS throws of such functions.

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > throws for unknown part types
func TestV060core13ToUIMessageChunkUnknownTypePanics(t *testing.T) {
	var recovered interface{}
	func() {
		defer func() { recovered = recover() }()
		ToUIMessageChunk(provider.StreamChunk{Type: "unknown"}, UIMessageStreamResultOptions{})
	}()
	err, ok := recovered.(error)
	if !ok {
		t.Fatalf("recovered %#v, want an error", recovered)
	}
	var unknown *UnknownChunkTypeError
	if !errors.As(err, &unknown) || err.Error() != "Unknown chunk type: unknown" || unknown.Type != "unknown" {
		t.Fatalf("err = %v (%T), want *UnknownChunkTypeError \"Unknown chunk type: unknown\"", err, err)
	}
}

// Every known chunk type, the Go-only ones included, converts without a
// panic (differential check of the same function on ordinary input).
func TestV060core13ToUIMessageChunkKnownTypesDoNotPanic(t *testing.T) {
	for _, typ := range []provider.ChunkType{
		provider.ChunkTypeText, provider.ChunkTypeReasoning, provider.ChunkTypeUsage, provider.ChunkTypeStart,
		provider.ChunkTypeStartStep, provider.ChunkTypeFinish, provider.ChunkTypeFinishStep, provider.ChunkTypeAbort,
		provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoningEnd,
		provider.ChunkTypePing, provider.ChunkTypeRaw, provider.ChunkTypeToolInputEnd, provider.ChunkTypeStreamStart,
		provider.ChunkTypeResponseMetadata, provider.ChunkTypeFirstChunk, provider.ChunkTypeStreamFinish, provider.ChunkTypeDiscardStep,
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", typ, r)
				}
			}()
			ToUIMessageChunk(provider.StreamChunk{Type: typ}, UIMessageStreamResultOptions{})
		}()
	}
}

// In a UI message stream the throw fails the stream with that error.
func TestV060core13ToUIMessageStreamUnknownTypeFailsStream(t *testing.T) {
	stream := testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "a"},
		{Type: "unknown"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	chunks, errs := ToUIMessageStream(ctx, stream)
	for range chunks {
	}
	var got error
	for err := range errs {
		if got == nil {
			got = err
		}
	}
	var unknown *UnknownChunkTypeError
	if !errors.As(got, &unknown) || got.Error() != "Unknown chunk type: unknown" {
		t.Fatalf("stream error = %v, want \"Unknown chunk type: unknown\"", got)
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog expired")
	}
}

// IsKnownChunkType agrees with ToUIMessageChunk: true exactly when it does
// not panic.
func TestV060core13IsKnownChunkTypeMatchesToUIMessageChunk(t *testing.T) {
	for _, typ := range []provider.ChunkType{provider.ChunkTypeText, provider.ChunkTypeRaw, provider.ChunkTypeStreamStart, "model-call-start", "unknown", ""} {
		panicked := func() (p bool) {
			defer func() { p = recover() != nil }()
			ToUIMessageChunk(provider.StreamChunk{Type: typ}, UIMessageStreamResultOptions{})
			return false
		}()
		if IsKnownChunkType(typ) == panicked {
			t.Fatalf("%q: IsKnownChunkType %v, ToUIMessageChunk panicked %v", typ, IsKnownChunkType(typ), panicked)
		}
	}
}
