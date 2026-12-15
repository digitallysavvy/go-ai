package ai

import (
	"fmt"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of smaller stream-text.test.ts blocks (raw chunks forwarding, ...).

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should call onChunk with raw chunks when include.rawChunks is enabled
func TestTSPortCore3_RawChunksOnChunkSnapshot(t *testing.T) {
	tr := true
	raw := func(v map[string]interface{}) provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: v}
	}
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
		raw(map[string]interface{}{"type": "stream-start", "data": "start"}),
		raw(map[string]interface{}{"type": "response-metadata", "id": "test-id", "modelId": "test-model"}),
		raw(map[string]interface{}{"type": "text-delta", "content": "Hello"}),
		raw(map[string]interface{}{"type": "text-delta", "content": ", world!"}),
		raw(map[string]interface{}{"type": "finish", "reason": "stop"}),
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "test-id", ModelID: "test-model", Timestamp: r87cstreambMeta("").ResponseMetadata.Timestamp}}}
	chunks = append(chunks, r87cstreambText("1", "Hello, world!")...)
	chunks = append(chunks, r87cstreambFinish(types.FinishReasonStop, "stop"))
	var mu sync.Mutex
	var got []provider.StreamChunk
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, chunks), Prompt: "test prompt", Include: &IncludeOptions{RawChunks: &tr}, Internal: r87cstreambIDs(),
		OnChunk: func(c provider.StreamChunk) { mu.Lock(); got = append(got, c); mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	var projected []map[string]interface{}
	for _, c := range got {
		if c.Type == provider.ChunkTypeRaw {
			projected = append(projected, map[string]interface{}{"type": "raw", "rawValue": c.Raw})
		} else if m := r87cstreambPart(c); m != nil {
			projected = append(projected, m)
		}
	}
	r87cstreambAssert(t, "onChunk chunks", projected, `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		{"rawValue":{"data":"start","type":"stream-start"},"type":"raw"},
		{"rawValue":{"id":"test-id","modelId":"test-model","type":"response-metadata"},"type":"raw"},
		{"rawValue":{"content":"Hello","type":"text-delta"},"type":"raw"},
		{"rawValue":{"content":", world!","type":"text-delta"},"type":"raw"},
		{"rawValue":{"reason":"stop","type":"finish"},"type":"raw"},
		{"id":"1","type":"text-start"},{"id":"1","text":"Hello, world!","type":"text-delta"},{"id":"1","type":"text-end"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"test-id","modelId":"test-model","timestamp":"1970-01-01T00:00:00.000Z"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

// TestTSPortCore3_IncludeRawChunksFlag covers the TS cases that assert the
// includeRawChunks flag the model receives. Each row lists the streamText
// calls of the TS test in order and the flag the model sees on each.
func TestTSPortCore3_IncludeRawChunksFlag(t *testing.T) {
	tr, f := true, false
	for _, tc := range []struct {
		name  string
		calls []StreamTextOptions
		want  []bool
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should pass through the include.rawChunks flag correctly to the model
		{"include.rawChunks true", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &tr}}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should pass includeRawChunks flag correctly to the model
		{"true, false, unset", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &tr}}, {Include: &IncludeOptions{RawChunks: &f}}, {}}, []bool{true, false, false}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should use deprecated includeRawChunks as fallback
		{"deprecated includeRawChunks", []StreamTextOptions{{IncludeRawChunks: true}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should prefer include.rawChunks over deprecated includeRawChunks
		{"include wins over includeRawChunks", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &f}, IncludeRawChunks: true}}, []bool{false}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should accept deprecated experimental_include as an alias for include
		{"experimental_include alias", []StreamTextOptions{{ExperimentalInclude: &IncludeOptions{RawChunks: &tr}}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should prefer include.rawChunks over deprecated experimental_include.rawChunks
		{"include wins over experimental_include", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &f}, ExperimentalInclude: &IncludeOptions{RawChunks: &tr}}}, []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var flags []bool
			for _, opts := range tc.calls {
				opts.Model, opts.Prompt = r82streamRawModel(&flags), "test prompt"
				r71streamRun(t, opts)
			}
			if fmt.Sprint(flags) != fmt.Sprint(tc.want) {
				t.Fatalf("model includeRawChunks = %v, want %v", flags, tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should not forward raw chunks when includeRawChunks is disabled
func TestTSPortCore3_RawChunksNotForwardedWhenDisabled(t *testing.T) {
	f := false
	var flags []bool
	_, parts := r73streamParts(t, StreamTextOptions{
		Model:  r82streamRawModel(&flags, map[string]interface{}{"type": "raw-data", "content": "should not appear"}),
		Prompt: "test prompt", Include: &IncludeOptions{RawChunks: &f},
	})
	for _, p := range parts {
		if p.Type == provider.ChunkTypeRaw {
			t.Fatalf("raw part forwarded with include.rawChunks false: %+v", p)
		}
	}
}
