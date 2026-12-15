package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsp6Ev is one TS stream part (or a recorded delay) in the smoothStream
// ports. Meta is the part's providerMetadata as JSON.
type tsp6Ev struct {
	T, ID, Text, Meta, Tool, Call, Delta, Input string
	Delay                                       string
}

func tsp6Norm(raw string) string {
	if raw == "" {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "invalid:" + raw
	}
	b, _ := json.Marshal(v)
	return string(b)
}

var tsp6TypeOf = map[string]provider.ChunkType{
	"text-start": provider.ChunkTypeTextStart, "text-delta": provider.ChunkTypeText, "text-end": provider.ChunkTypeTextEnd,
	"reasoning-start": provider.ChunkTypeReasoningStart, "reasoning-delta": provider.ChunkTypeReasoning, "reasoning-end": provider.ChunkTypeReasoningEnd,
	"tool-input-start": provider.ChunkTypeToolInputStart, "tool-input-delta": provider.ChunkTypeToolInputDelta, "tool-input-end": provider.ChunkTypeToolInputEnd,
	"tool-call": provider.ChunkTypeToolCall, "ping": provider.ChunkTypePing, "error": provider.ChunkTypeError,
}

func tsp6Chunk(e tsp6Ev) provider.StreamChunk {
	c := provider.StreamChunk{Type: tsp6TypeOf[e.T], ID: e.ID}
	switch e.T {
	case "text-delta":
		c.Text = e.Text
	case "reasoning-delta":
		c.Reasoning = e.Text
	case "tool-input-start":
		c.ToolCall = &types.ToolCall{ID: e.ID, ToolName: e.Tool}
	case "tool-input-delta":
		c.Text = e.Delta
	case "tool-call":
		var args map[string]interface{}
		_ = json.Unmarshal([]byte(e.Input), &args)
		c.ToolCall = &types.ToolCall{ID: e.Call, ToolName: e.Tool, Arguments: args}
	}
	if e.Meta != "" {
		c.ProviderMetadata = json.RawMessage(e.Meta)
	}
	return c
}

func tsp6Event(c provider.StreamChunk) tsp6Ev {
	e := tsp6Ev{ID: c.ID, Meta: tsp6Norm(string(c.ProviderMetadata))}
	for name, ct := range tsp6TypeOf {
		if ct == c.Type {
			e.T = name
		}
	}
	switch c.Type {
	case provider.ChunkTypeText:
		e.Text = c.Text
	case provider.ChunkTypeReasoning:
		e.Text = c.Reasoning
	case provider.ChunkTypeToolInputStart:
		e.Tool = c.ToolCall.ToolName
	case provider.ChunkTypeToolInputDelta:
		e.Delta = c.Text
	case provider.ChunkTypeToolCall:
		e.Call, e.Tool = c.ToolCall.ID, c.ToolCall.ToolName
		b, _ := json.Marshal(c.ToolCall.Arguments)
		e.Input = string(b)
	case provider.ChunkTypeError:
		e.Text = c.Text
	}
	return e
}

// tsp6Run pipes in through SmoothStream with an emitter installed (as
// StreamText does) and returns the events in the order the TS test observes
// them. TS enqueues a chunk and logs `delay <ms>` synchronously, and the
// reader only sees the enqueued chunks after the transform awaits that delay,
// so a delay is recorded before the chunks enqueued since the previous
// delay; chunks not followed by a delay are seen when the transform call
// returns. recordDelays false drops delay events (TS cases without a
// recording delay, or that filter them out).
func tsp6Run(t *testing.T, delay *int, chunking interface{}, in []tsp6Ev, recordDelays bool) []tsp6Ev {
	t.Helper()
	var got, pending []tsp6Ev
	drain := func() {
		got = append(got, pending...)
		pending = nil
	}
	fn, err := SmoothStream(SmoothStreamOptions{
		DelayInMs: delay, Chunking: chunking,
		internalDelay: func(_ context.Context, ms *int) {
			if recordDelays {
				label := "null"
				if ms != nil && *ms != 0 {
					label = strconv.Itoa(*ms)
				}
				got = append(got, tsp6Ev{Delay: label})
			}
			drain()
		},
	})
	if err != nil {
		t.Fatalf("SmoothStream: %v", err)
	}
	ctx := WithStreamTransformEmitter(context.Background(), func(c provider.StreamChunk) { pending = append(pending, tsp6Event(c)) })
	for _, e := range in {
		ret := fn(ctx, tsp6Chunk(e))
		for _, c := range ret {
			pending = append(pending, tsp6Event(c))
		}
		drain()
	}
	return got
}

func tsp6StripDelays(evs []tsp6Ev) (out []tsp6Ev) {
	delays := 0
	for _, e := range evs {
		if e.Delay != "" {
			delays++
			continue
		}
		out = append(out, e)
	}
	return append(out, tsp6Ev{Delay: strconv.Itoa(delays) + " delays"})
}

func tsp6Show(evs []tsp6Ev) string {
	b, _ := json.Marshal(evs)
	return string(b)
}

func tsp6NormEvs(evs []tsp6Ev) []tsp6Ev {
	out := make([]tsp6Ev, len(evs))
	for i, e := range evs {
		e.Meta = tsp6Norm(e.Meta)
		out[i] = e
	}
	return out
}

func tsp6Ptr(v int) *int { return &v }

var tsp6UnderscoreDetector = func(buffer string) (string, bool) {
	m := regexp.MustCompile(`[^_]*_`).FindString(buffer)
	return m, m != ""
}

func TestTSPortCore6_SmoothStreamEvents(t *testing.T) {
	ptr := tsp6Ptr
	cases := []struct {
		name         string
		delay        *int
		chunking     interface{}
		recordDelays bool
		// looseDelayOrder compares the chunks in order and the delays by
		// count only: the TS snapshot places two delay logs by microtask
		// timing of its reader, which has no Go counterpart.
		looseDelayOrder bool
		in, want        []tsp6Ev
	}{
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > forwards pings without flushing a partial word
		{name: "forwards pings without flushing a partial word", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hel"},
				{T: "ping"},
				{T: "text-delta", ID: "1", Text: "lo "},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "ping"},
				{T: "text-delta", ID: "1", Text: "Hello "},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > should combine partial words
		{name: "should combine partial words", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello"},
				{T: "text-delta", ID: "1", Text: ", "},
				{T: "text-delta", ID: "1", Text: "world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Hello, "},
				{T: "text-delta", ID: "1", Text: "world!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > should split larger text chunks
		{name: "should split larger text chunks", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello, World! This is an example text."},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Hello, "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "World! "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "This "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "is "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "an "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "example "},
				{T: "text-delta", ID: "1", Text: "text."},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > should keep longer whitespace sequences together
		{name: "should keep longer whitespace sequences together", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "First line"},
				{T: "text-delta", ID: "1", Text: " \n\n"},
				{T: "text-delta", ID: "1", Text: "  "},
				{T: "text-delta", ID: "1", Text: "  Multiple spaces"},
				{T: "text-delta", ID: "1", Text: "\n    Indented"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "First "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "line \n\n"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "    Multiple "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "spaces\n    "},
				{T: "text-delta", ID: "1", Text: "Indented"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > should send remaining text buffer before tool call starts
		{name: "should send remaining text buffer before tool call starts", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "I will check the"},
				{T: "text-delta", ID: "1", Text: " weather in Lon"},
				{T: "text-delta", ID: "1", Text: "don."},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "will "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "check "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "the "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "weather "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "in "},
				{T: "text-delta", ID: "1", Text: "London."},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > should send remaining text buffer before tool call starts and tool call streaming is enabled
		{name: "should send remaining text buffer before tool call starts and tool call streaming is enabled", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "I will check the"},
				{T: "text-delta", ID: "1", Text: " weather in Lon"},
				{T: "text-delta", ID: "1", Text: "don."},
				{T: "tool-input-start", ID: "2", Tool: "weather"},
				{T: "tool-input-delta", ID: "2", Delta: "{ city: \"London\" }"},
				{T: "tool-input-end", ID: "2"},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "will "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "check "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "the "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "weather "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "in "},
				{T: "text-delta", ID: "1", Text: "London."},
				{T: "tool-input-start", ID: "2", Tool: "weather"},
				{T: "tool-input-delta", ID: "2", Delta: "{ city: \"London\" }"},
				{T: "tool-input-end", ID: "2"},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > word chunking > doesn't return chunks with just spaces
		{name: "doesn't return chunks with just spaces", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: " "},
				{T: "text-delta", ID: "1", Text: " "},
				{T: "text-delta", ID: "1", Text: " "},
				{T: "text-delta", ID: "1", Text: "foo"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "   foo"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > line chunking > should split text by lines when using line chunking mode
		{name: "should split text by lines when using line chunking mode", delay: ptr(10), chunking: "line", recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "First line\nSecond line\nThird line with more text\n"},
				{T: "text-delta", ID: "1", Text: "Partial line"},
				{T: "text-delta", ID: "1", Text: " continues\nFinal line\n"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "First line\n"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Second line\n"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Third line with more text\n"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Partial line continues\n"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Final line\n"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > line chunking > should handle text without line endings in line chunking mode
		{name: "should handle text without line endings in line chunking mode", delay: nil, chunking: "line", recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Text without"},
				{T: "text-delta", ID: "1", Text: " any line"},
				{T: "text-delta", ID: "1", Text: " breaks"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Text without any line breaks"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom chunking > should return correct result for regexes that don't match from the exact start onwards
		{name: "should return correct result for regexes that don't match from the exact start onwards", delay: ptr(10), chunking: regexp.MustCompile("_"), recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello_, world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Hello_"},
				{T: "text-delta", ID: "1", Text: ", world!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom chunking > should support custom chunking regexps (character-level)
		{name: "should support custom chunking regexps (character-level)", delay: ptr(10), chunking: regexp.MustCompile("."), recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello, world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "H"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "e"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "l"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "l"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "o"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: ","},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: " "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "w"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "o"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "r"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "l"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "d"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom callback chunking > should support custom chunking callback
		{name: "should support custom chunking callback", delay: nil, chunking: tsp6UnderscoreDetector, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "He_llo, "},
				{T: "text-delta", ID: "1", Text: "w_orld!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "He_"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "llo, w_"},
				{T: "text-delta", ID: "1", Text: "orld!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > delay > should default to 10ms
		{name: "should default to 10ms", delay: nil, chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello, world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Hello, "},
				{T: "text-delta", ID: "1", Text: "world!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > delay > should support different number of milliseconds delay
		{name: "should support different number of milliseconds delay", delay: ptr(20), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello, world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "20"},
				{T: "text-delta", ID: "1", Text: "Hello, "},
				{T: "text-delta", ID: "1", Text: "world!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > delay > should support null delay
		{name: "should support null delay", delay: ptr(0), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "Hello, world!"},
				{T: "text-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{Delay: "null"},
				{T: "text-delta", ID: "1", Text: "Hello, "},
				{T: "text-delta", ID: "1", Text: "world!"},
				{T: "text-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > text part id changes > should change the id when the text part id changes
		{name: "should change the id when the text part id changes", delay: nil, chunking: nil, recordDelays: true, looseDelayOrder: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-start", ID: "2"},
				{T: "text-delta", ID: "1", Text: "I will check the"},
				{T: "text-delta", ID: "1", Text: " weather in Lon"},
				{T: "text-delta", ID: "1", Text: "don."},
				{T: "text-delta", ID: "2", Text: "I will check the"},
				{T: "text-delta", ID: "2", Text: " weather in Lon"},
				{T: "text-delta", ID: "2", Text: "don."},
				{T: "text-end", ID: "1"},
				{T: "text-end", ID: "2"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-start", ID: "2"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "will "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "check "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "the "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "weather "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "in "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "London."},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "I "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "will "},
				{T: "text-delta", ID: "2", Text: "check "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "the "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "weather "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "in "},
				{T: "text-delta", ID: "2", Text: "London."},
				{T: "text-end", ID: "1"},
				{T: "text-end", ID: "2"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > reasoning smoothing > should combine partial reasoning words
		{name: "should combine partial reasoning words", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "reasoning-delta", ID: "1", Text: "Let"},
				{T: "reasoning-delta", ID: "1", Text: " me "},
				{T: "reasoning-delta", ID: "1", Text: "think..."},
				{T: "reasoning-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "Let "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "me "},
				{T: "reasoning-delta", ID: "1", Text: "think..."},
				{T: "reasoning-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > reasoning smoothing > should split larger reasoning chunks
		{name: "should split larger reasoning chunks", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "reasoning-delta", ID: "1", Text: "First I need to analyze the problem. Then I will solve it."},
				{T: "reasoning-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "First "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "need "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "to "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "analyze "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "the "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "problem. "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "Then "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "will "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "solve "},
				{T: "reasoning-delta", ID: "1", Text: "it."},
				{T: "reasoning-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > reasoning smoothing > should flush reasoning buffer before tool call
		{name: "should flush reasoning buffer before tool call", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "reasoning-delta", ID: "1", Text: "I should check the"},
				{T: "reasoning-delta", ID: "1", Text: " weather"},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "reasoning-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "I "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "should "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "check "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "the "},
				{T: "reasoning-delta", ID: "1", Text: "weather"},
				{T: "tool-call", Tool: "weather", Call: "1", Input: "{\"city\":\"London\"}"},
				{T: "reasoning-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > reasoning smoothing > should use line chunking for reasoning
		{name: "should use line chunking for reasoning", delay: ptr(10), chunking: "line", recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "reasoning-delta", ID: "1", Text: "Step 1: Analyze\nStep 2: Solve\n"},
				{T: "reasoning-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "Step 1: Analyze\n"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "Step 2: Solve\n"},
				{T: "reasoning-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > interleaved text and reasoning > should flush text buffer when switching to reasoning
		{name: "should flush text buffer when switching to reasoning", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "reasoning-start", ID: "2"},
				{T: "text-delta", ID: "1", Text: "Hello "},
				{T: "text-delta", ID: "1", Text: "world"},
				{T: "reasoning-delta", ID: "2", Text: "Let me"},
				{T: "reasoning-delta", ID: "2", Text: " think"},
				{T: "text-end", ID: "1"},
				{T: "reasoning-end", ID: "2"},
			},
			want: []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "reasoning-start", ID: "2"},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "Hello "},
				{Delay: "10"},
				{T: "text-delta", ID: "1", Text: "world"},
				{T: "reasoning-delta", ID: "2", Text: "Let "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "2", Text: "me "},
				{T: "reasoning-delta", ID: "2", Text: "think"},
				{T: "text-end", ID: "1"},
				{T: "reasoning-end", ID: "2"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > interleaved text and reasoning > should flush reasoning buffer when switching to text
		{name: "should flush reasoning buffer when switching to text", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "text-start", ID: "2"},
				{T: "reasoning-delta", ID: "1", Text: "Thinking "},
				{T: "reasoning-delta", ID: "1", Text: "hard"},
				{T: "text-delta", ID: "2", Text: "The answer"},
				{T: "text-delta", ID: "2", Text: " is 42"},
				{T: "reasoning-end", ID: "1"},
				{T: "text-end", ID: "2"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "1"},
				{T: "text-start", ID: "2"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "Thinking "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "1", Text: "hard"},
				{T: "text-delta", ID: "2", Text: "The "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "answer "},
				{Delay: "10"},
				{T: "text-delta", ID: "2", Text: "is "},
				{T: "text-delta", ID: "2", Text: "42"},
				{T: "reasoning-end", ID: "1"},
				{T: "text-end", ID: "2"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > interleaved text and reasoning > should handle multiple switches between text and reasoning
		{name: "should handle multiple switches between text and reasoning", delay: ptr(10), chunking: nil, recordDelays: true,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "r1"},
				{T: "text-start", ID: "t1"},
				{T: "reasoning-delta", ID: "r1", Text: "Think "},
				{T: "text-delta", ID: "t1", Text: "Hello "},
				{T: "reasoning-delta", ID: "r1", Text: "more "},
				{T: "text-delta", ID: "t1", Text: "world "},
				{T: "reasoning-end", ID: "r1"},
				{T: "text-end", ID: "t1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "r1"},
				{T: "text-start", ID: "t1"},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "r1", Text: "Think "},
				{Delay: "10"},
				{T: "text-delta", ID: "t1", Text: "Hello "},
				{Delay: "10"},
				{T: "reasoning-delta", ID: "r1", Text: "more "},
				{Delay: "10"},
				{T: "text-delta", ID: "t1", Text: "world "},
				{T: "reasoning-end", ID: "r1"},
				{T: "text-end", ID: "t1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should preserve metadata from an empty delta when the buffer is empty
		{name: "should preserve metadata from an empty delta when the buffer is empty", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "reasoning-start", ID: "r1"},
				{T: "reasoning-delta", ID: "r1", Text: "Let me think. "},
				{T: "reasoning-delta", ID: "r1", Text: "", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "reasoning-end", ID: "r1"},
				{T: "text-start", ID: "t1"},
				{T: "text-delta", ID: "t1", Text: "Hello world"},
				{T: "text-end", ID: "t1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-start", ID: "r1"},
				{T: "reasoning-delta", ID: "r1", Text: "Let "},
				{T: "reasoning-delta", ID: "r1", Text: "me "},
				{T: "reasoning-delta", ID: "r1", Text: "think. "},
				{T: "reasoning-delta", ID: "r1", Text: "", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "reasoning-end", ID: "r1"},
				{T: "text-start", ID: "t1"},
				{T: "text-delta", ID: "t1", Text: "Hello "},
				{T: "text-delta", ID: "t1", Text: "world"},
				{T: "text-end", ID: "t1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should preserve an empty metadata delta after an exact boundary
		{name: "should preserve an empty metadata delta after an exact boundary", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "Done "},
				{T: "reasoning-delta", ID: "1", Text: "", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-end", ID: "1"},
			},
			want: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "Done "},
				{T: "reasoning-delta", ID: "1", Text: "", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-end", ID: "1"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should not carry metadata to a metadata-free delta with the same id
		{name: "should not carry metadata to a metadata-free delta with the same id", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "Signed", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-delta", ID: "1", Text: " plain "},
			},
			want: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "Signed", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-delta", ID: "1", Text: " plain "},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should keep different metadata values with their source deltas
		{name: "should keep different metadata values with their source deltas", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "First", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-delta", ID: "1", Text: " second ", Meta: "{\"anthropic\":{\"signature\":\"sig-b\"}}"},
			},
			want: []tsp6Ev{
				{T: "reasoning-delta", ID: "1", Text: "First", Meta: "{\"anthropic\":{\"signature\":\"sig-a\"}}"},
				{T: "reasoning-delta", ID: "1", Text: " second ", Meta: "{\"anthropic\":{\"signature\":\"sig-b\"}}"},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should not carry word-chunk metadata to a subsequent delta type
		{name: "should not carry word-chunk metadata to a subsequent delta type", delay: ptr(0), chunking: nil, recordDelays: false,
			in: []tsp6Ev{
				{T: "reasoning-delta", ID: "reasoning-1", Text: "Signed ", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "text-delta", ID: "text-1", Text: "Plain "},
			},
			want: []tsp6Ev{
				{T: "reasoning-delta", ID: "reasoning-1", Text: "Signed ", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "text-delta", ID: "text-1", Text: "Plain "},
			},
		},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should not carry line-chunk metadata to a subsequent delta id
		{name: "should not carry line-chunk metadata to a subsequent delta id", delay: ptr(0), chunking: "line", recordDelays: false,
			in: []tsp6Ev{
				{T: "text-delta", ID: "text-1", Text: "Signed line\n", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "text-delta", ID: "text-2", Text: "Plain line\n"},
			},
			want: []tsp6Ev{
				{T: "text-delta", ID: "text-1", Text: "Signed line\n", Meta: "{\"anthropic\":{\"signature\":\"sig_abc123\"}}"},
				{T: "text-delta", ID: "text-2", Text: "Plain line\n"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tsp6Run(t, tc.delay, tc.chunking, tc.in, tc.recordDelays)
			want := tsp6NormEvs(tc.want)
			if tc.looseDelayOrder {
				got, want = tsp6StripDelays(got), tsp6StripDelays(want)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("events:\n got  %s\n want %s", tsp6Show(got), tsp6Show(want))
			}
		})
	}
}

// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom chunking > should preserve chunk boundaries for %s regexps
// Go regexps are stateless (no lastIndex, no g/y flags), so the global and
// sticky variants are the same pattern and the lastIndex assertion has no
// Go counterpart; the chunk boundaries are asserted for both rows.
func TestTSPortCore6_SmoothStreamRegexpChunkBoundaries(t *testing.T) {
	for _, name := range []string{"global", "sticky"} {
		t.Run(name, func(t *testing.T) {
			in := []tsp6Ev{
				{T: "text-start", ID: "1"},
				{T: "text-delta", ID: "1", Text: "alpha beta gamma delta "},
				{T: "text-end", ID: "1"},
			}
			var texts []string
			for _, e := range tsp6Run(t, tsp6Ptr(0), regexp.MustCompile(`(?m)\S+\s+`), in, true) {
				if e.T == "text-delta" {
					texts = append(texts, e.Text)
				}
			}
			if want := []string{"alpha ", "beta ", "gamma ", "delta "}; !reflect.DeepEqual(texts, want) {
				t.Errorf("texts = %q, want %q", texts, want)
			}
		})
	}
}

// tsp6RunErr feeds a text-start, one text-delta and a text-end through
// SmoothStream and returns the error message of the first error chunk. A TS
// transform throws and the stream rejects; the Go transform ends the run
// with an error chunk whose Err is the failure.
func tsp6RunErr(t *testing.T, chunking interface{}, text string) string {
	t.Helper()
	fn, err := SmoothStream(SmoothStreamOptions{Chunking: chunking, internalDelay: func(context.Context, *int) {}})
	if err != nil {
		t.Fatalf("SmoothStream: %v", err)
	}
	for _, e := range []tsp6Ev{{T: "text-start", ID: "1"}, {T: "text-delta", ID: "1", Text: text}, {T: "text-end", ID: "1"}} {
		for _, c := range fn(context.Background(), tsp6Chunk(e)) {
			if c.Type == provider.ChunkTypeError {
				if c.Err == nil || c.Err.Error() != c.Text {
					t.Errorf("error chunk Err = %v, Text = %q", c.Err, c.Text)
				}
				return c.Text
			}
		}
	}
	t.Fatal("no error chunk")
	return ""
}

func TestTSPortCore6_SmoothStreamChunkingErrors(t *testing.T) {
	cases := []struct {
		name     string
		chunking interface{}
		text     string
		want     string
	}{
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom chunking > throws when a regexp produces an empty match
		{"regexp empty match", regexp.MustCompile(`\S*`), "hello", "Chunking RegExp must not match an empty string."},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom callback chunking > throws errors if the chunking function invalid matches > throws empty match error
		{"function empty match", func(string) (string, bool) { return "", true }, "Hello, world!", "Chunking function must return a non-empty string."},
		// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > custom callback chunking > throws errors if the chunking function invalid matches > throws match prefix error
		{"function match prefix", func(string) (string, bool) { return "world", true }, "Hello, world!", `Chunking function must return a match that is a prefix of the buffer. Received: "world" which is not a prefix of buffer "Hello, world!"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tsp6RunErr(t, tc.chunking, tc.text); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should preserve providerMetadata on every $chunking-chunked $deltaType part
func TestTSPortCore6_SmoothStreamMetadataOnEveryChunkedPart(t *testing.T) {
	const meta = `{"anthropic":{"signature":"sig_abc123"}}`
	cases := []struct {
		chunking, deltaType, startType, endType, input string
		want                                           []string
	}{
		{"word", "reasoning-delta", "reasoning-start", "reasoning-end", "First second final", []string{"First ", "second ", "final"}},
		{"line", "text-delta", "text-start", "text-end", "First line\nSecond line\nfinal line", []string{"First line\n", "Second line\n", "final line"}},
	}
	for _, tc := range cases {
		t.Run(tc.chunking+" "+tc.deltaType, func(t *testing.T) {
			got := tsp6Run(t, tsp6Ptr(0), tc.chunking, []tsp6Ev{
				{T: tc.startType, ID: "1"},
				{T: tc.deltaType, ID: "1", Text: tc.input, Meta: meta},
				{T: tc.endType, ID: "1"},
			}, false)
			var deltas, want []tsp6Ev
			for _, e := range got {
				if e.T == tc.deltaType {
					deltas = append(deltas, e)
				}
			}
			for _, text := range tc.want {
				want = append(want, tsp6Ev{T: tc.deltaType, Text: text, ID: "1", Meta: meta})
			}
			if !reflect.DeepEqual(deltas, tsp6NormEvs(want)) {
				t.Errorf("deltas = %+v, want %+v", deltas, want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should preserve providerMetadata on reasoning-delta chunks (signature for Anthropic thinking)
func TestTSPortCore6_SmoothStreamSignatureOnLastReasoningDelta(t *testing.T) {
	const meta = `{"anthropic":{"signature":"sig_abc123"}}`
	got := tsp6Run(t, tsp6Ptr(10), nil, []tsp6Ev{
		{T: "reasoning-start", ID: "1"},
		{T: "reasoning-delta", ID: "1", Text: "I am"},
		{T: "reasoning-delta", ID: "1", Text: " thinking..."},
		{T: "reasoning-delta", ID: "1", Text: "", Meta: meta},
		{T: "reasoning-end", ID: "1"},
		{T: "text-start", ID: "2"},
		{T: "text-delta", ID: "2", Text: "Hello!"},
		{T: "text-end", ID: "2"},
	}, true)
	var last *tsp6Ev
	for i := range got {
		if got[i].T == "reasoning-delta" {
			last = &got[i]
		}
	}
	if last == nil || last.Meta != tsp6Norm(meta) {
		t.Errorf("last reasoning-delta = %+v, want providerMetadata %s", last, meta)
	}
}

// TS: packages/ai/src/generate-text/smooth-stream.test.ts :: smoothStream > providerMetadata preservation > should preserve providerMetadata on reasoning-start for redacted thinking
func TestTSPortCore6_SmoothStreamReasoningStartMetadataPassesThrough(t *testing.T) {
	const meta = `{"anthropic":{"redactedData":"redacted-thinking-data"}}`
	got := tsp6Run(t, tsp6Ptr(10), nil, []tsp6Ev{{T: "reasoning-start", ID: "1", Meta: meta}, {T: "reasoning-end", ID: "1"}}, true)
	if len(got) == 0 || got[0].T != "reasoning-start" || got[0].Meta != tsp6Norm(meta) {
		t.Errorf("events = %+v, want reasoning-start with providerMetadata %s", got, meta)
	}
}
