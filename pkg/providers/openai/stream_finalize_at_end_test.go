package openai

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func drainOpenAI(t *testing.T, sse string) []*provider.StreamChunk {
	t.Helper()
	s := newOpenAIStream(io.NopCloser(strings.NewReader(sse)))
	var out []*provider.StreamChunk
	for {
		c, err := s.Next()
		if err != nil {
			return out
		}
		out = append(out, c)
	}
}

// TS records finish_reason in transform() and finalizes tool calls, usage and
// the finish part in flush(), so deltas and x_groq usage after finish_reason
// still count; a finish_reason that shares a chunk with content is recorded.
func TestOpenAIStream_FinalizesAtStreamEnd(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":"}}]},"finish_reason":"tool_calls"}]}` + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}` + "\n\n" +
		"data: [DONE]\n\n"
	chunks := drainOpenAI(t, sse)
	var call *provider.StreamChunk
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeToolCall {
			call = c
		}
	}
	if call == nil {
		t.Fatalf("no tool call: %v", chunks)
	}
	if v, _ := call.ToolCall.Arguments["a"].(float64); v != 1 {
		t.Fatalf("args = %v", call.ToolCall.Arguments)
	}
	last := chunks[len(chunks)-1]
	if last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonToolCalls || last.Usage == nil || last.Usage.InputTokens == nil || *last.Usage.InputTokens != 3 {
		t.Fatalf("finish = %+v", last)
	}
}

func TestOpenAIStream_FinishReasonSharingChunkWithContent(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"length"}]}` + "\n\n" + "data: [DONE]\n\n"
	chunks := drainOpenAI(t, sse)
	last := chunks[len(chunks)-1]
	if last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonLength {
		t.Fatalf("finish = %+v", last)
	}
}

func TestOpenAIStream_ToolCallTypePresence(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		wantError   bool
	}{
		{name: "omitted"},
		{name: "null", field: `"type":null,`},
		{name: "empty", field: `"type":"",`, wantError: true},
		{name: "function", field: `"type":"function",`},
		{name: "custom", field: `"type":"custom",`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sse := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1",` + tc.field +
				`"function":{"name":"f","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n" +
				"data: [DONE]\n\n"
			var started, finalized, rejected bool
			var finish types.FinishReason
			for _, chunk := range drainOpenAI(t, sse) {
				switch chunk.Type {
				case provider.ChunkTypeToolInputStart:
					started = true
				case provider.ChunkTypeToolCall:
					finalized = true
				case provider.ChunkTypeFinish:
					finish = chunk.FinishReason
				case provider.ChunkTypeError:
					var validation *providererrors.TypeValidationError
					if rejected || !errors.As(chunk.Err, &validation) ||
						!strings.Contains(chunk.Text, `"path":["choices",0,"delta","tool_calls",0,"type"]`) {
						t.Fatalf("unexpected error chunk: %+v", chunk)
					}
					rejected = true
				}
			}
			wantFinish := types.FinishReasonToolCalls
			if tc.wantError {
				wantFinish = types.FinishReasonError
			}
			if rejected != tc.wantError || started == tc.wantError || finalized == tc.wantError || finish != wantFinish {
				t.Fatalf("start=%t tool-call=%t finish=%q error=%t, want finish=%q rejection=%t",
					started, finalized, finish, rejected, wantFinish, tc.wantError)
			}
		})
	}
}
