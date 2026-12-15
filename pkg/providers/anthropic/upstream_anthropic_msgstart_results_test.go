package anthropic

// Port of TS 67f696fb57 (#25822) anthropic-language-model.test.ts
// "should emit tool calls, search results, and sources from message_start content".

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestUpstream25822MessageStartServerToolResults(t *testing.T) {
	body := sseBody([]sseEntry{
		{
			event: "message_start",
			data: `{"type":"message_start","message":{"id":"msg_resumed","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":1},"stop_reason":"tool_use","content":[` +
				`{"type":"tool_use","id":"toolu_file","name":"get_file","input":{"path":"notes.txt"},"caller":{"type":"code_execution_20260120","tool_id":"srvtoolu_code"}},` +
				`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_search","content":[{"type":"web_search_result","url":"https://example.com","title":"Example","encrypted_content":"encrypted-result"}]}` +
				`]}}`,
		},
		{event: "message_stop", data: `{"type":"message_stop"}`},
	})
	stream := newAnthropicStream(body, false, nil)

	var types_ []string
	var streamErr error
	for {
		chunk, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			streamErr = err
			break
		}
		switch chunk.Type {
		case provider.ChunkTypeToolCall, provider.ChunkTypeToolResult, provider.ChunkTypeSource, provider.ChunkTypeError:
			s := string(chunk.Type)
			if chunk.Type == provider.ChunkTypeError {
				s += fmt.Sprintf(": %v %v", chunk.Err, chunk.Text)
			}
			types_ = append(types_, s)
		}
	}
	t.Logf("stream err=%v; tool-call/tool-result/source/error chunks=%v", streamErr, types_)
	if streamErr != nil {
		t.Fatalf("stream failed: %v", streamErr)
	}
	want := []string{string(provider.ChunkTypeToolCall), string(provider.ChunkTypeToolResult), string(provider.ChunkTypeSource)}
	if len(types_) != len(want) {
		t.Fatalf("chunks = %v, want %v", types_, want)
	}
	for i := range want {
		if types_[i] != want[i] {
			t.Fatalf("chunks = %v, want %v", types_, want)
		}
	}
}

func TestServerToolResultStreamVariantFields(t *testing.T) {
	const mcpCall = `{"type":"content_block_start","index":0,"content_block":{"type":"mcp_tool_use","id":"tool_1","name":"lookup","server_name":"weather","input":{}}}`
	const webCaller = `,"caller":{"type":"code_execution_20260120","tool_id":"code_1"}`
	tests := []struct {
		name      string
		fields    string
		extra     string
		wantIssue string
	}{
		{
			name:   "mcp_tool_result",
			fields: `"is_error":false,"content":["sunny",{"type":"text","text":"warm"}]`,
			extra:  `,"caller":42`,
		},
		{
			name:   "web_search_tool_result",
			fields: `"content":[{"type":"web_search_result","url":"https://example.com","title":null,"encrypted_content":"result"}]` + webCaller,
			extra:  `,"is_error":true`,
		},
		{
			name:   "web_fetch_tool_result",
			fields: `"content":{"type":"web_fetch_result","url":"https://example.com","retrieved_at":null,"content":{"type":"document","title":null,"source":{"type":"text","media_type":"text/plain","data":"hello"}}}` + webCaller,
			extra:  `,"is_error":"unused"`,
		},
		{
			name:   "code_execution_tool_result",
			fields: `"content":{"type":"code_execution_result","stdout":"hello","stderr":"","return_code":0}`,
			extra:  `,"caller":42`,
		},
		{
			name:   "bash_code_execution_tool_result",
			fields: `"content":{"type":"bash_code_execution_result","content":[],"stdout":"hello","stderr":"","return_code":0}`,
			extra:  `,"signature":false`,
		},
		{
			name:   "text_editor_code_execution_tool_result",
			fields: `"content":{"type":"text_editor_code_execution_create_result","is_file_update":true}`,
			extra:  `,"server_name":[]`,
		},
		{
			name:   "tool_search_tool_result",
			fields: `"content":{"type":"tool_search_tool_search_result","tool_references":[{"type":"tool_reference","tool_name":"lookup"}]}`,
			extra:  `,"is_error":{}`,
		},
		{
			name:   "advisor_tool_result",
			fields: `"content":{"type":"advisor_result","text":"hello"}`,
			extra:  `,"id":42`,
		},
		{
			name:      "mcp_tool_result",
			fields:    `"is_error":"false","content":"sunny"`,
			wantIssue: "is_error",
		},
		{
			name:      "web_search_tool_result",
			fields:    `"content":[],"caller":42`,
			wantIssue: "caller",
		},
	}
	for _, event := range []string{"message_start", "content_block_start"} {
		for _, tt := range tests {
			name := event + "/" + tt.name
			if tt.wantIssue != "" {
				name += "/invalid_" + tt.wantIssue
			}
			t.Run(name, func(t *testing.T) {
				read := func(extra string) []*provider.StreamChunk {
					block := fmt.Sprintf(`{"type":%q,"tool_use_id":"tool_1",%s%s}`, tt.name, tt.fields, extra)
					data := `{"type":"content_block_start","index":1,"content_block":` + block + `}`
					if event == "message_start" {
						data = `{"type":"message_start","message":{"id":"resumed","usage":{"input_tokens":1},"content":[` + block + `]}}`
					}
					s := newAnthropicStream(sseBody([]sseEntry{
						{event: "content_block_start", data: mcpCall},
						{event: event, data: data},
						{event: "message_stop", data: `{"type":"message_stop"}`},
					}), false)
					s.generateID = func() string { return "source_1" }
					chunks := drainStream(t, s)
					if len(chunks) == 0 || chunks[len(chunks)-1].Type != provider.ChunkTypeFinish {
						t.Fatal("stream did not reach message_stop")
					}
					var out []*provider.StreamChunk
					for _, chunk := range chunks {
						switch chunk.Type {
						case provider.ChunkTypeError, provider.ChunkTypeToolResult, provider.ChunkTypeSource:
							out = append(out, chunk)
						}
					}
					return out
				}

				if tt.wantIssue != "" {
					got := read("")
					if len(got) != 1 || got[0].Type != provider.ChunkTypeError {
						t.Fatalf("expected one validation error, got %v", got)
					}
					var validationErr *providererrors.TypeValidationError
					if !errors.As(got[0].Err, &validationErr) || !strings.Contains(validationErr.Message, `"`+tt.wantIssue+`"`) {
						t.Fatalf("expected validation error for %s, got %v", tt.wantIssue, got[0].Err)
					}
					return
				}

				want := read("")
				if len(want) == 0 || want[0].Type != provider.ChunkTypeToolResult || want[0].ToolResult == nil {
					t.Fatalf("expected tool result without the extra field, got %v", want)
				}
				if result := want[0].ToolResult; tt.name == "mcp_tool_result" && (result.ToolCallID != "tool_1" || result.ToolName != "lookup" || !result.Dynamic || !reflect.DeepEqual(result.ProviderMetadata, anthropicMCPToolUseMetadata("weather"))) {
					t.Fatalf("MCP result lost pairing metadata: %+v", result)
				}
				got := read(tt.extra)
				if len(got) != len(want) {
					t.Fatalf("got %d result/source/error chunks with %s, want %d", len(got), tt.extra, len(want))
				}
				for i := range want {
					if !reflect.DeepEqual(got[i], want[i]) {
						t.Fatalf("chunk %d with %s = %+v (tool result %+v), want %+v (tool result %+v)", i, tt.extra, got[i], got[i].ToolResult, want[i], want[i].ToolResult)
					}
				}
			})
		}
	}
}

func TestContentBlockStartStreamVariantFields(t *testing.T) {
	read := func(t *testing.T, block string, deltas ...sseEntry) []*provider.StreamChunk {
		t.Helper()
		events := []sseEntry{{event: "content_block_start", data: `{"type":"content_block_start","index":0,"content_block":` + block + `}`}}
		events = append(events, deltas...)
		events = append(events,
			sseEntry{event: "content_block_stop", data: `{"type":"content_block_stop","index":0}`},
			sseEntry{event: "message_stop", data: `{"type":"message_stop"}`},
		)
		return drainStream(t, newAnthropicStream(sseBody(events), false))
	}
	for _, tt := range []struct {
		block string
		extra string
		start provider.ChunkType
	}{
		{`{"type":"text","text":""}`, `,"caller":42`, provider.ChunkTypeTextStart},
		{`{"type":"thinking","thinking":""}`, `,"name":false`, provider.ChunkTypeReasoningStart},
		{`{"type":"redacted_thinking","data":"encrypted"}`, `,"from":[]`, provider.ChunkTypeReasoningStart},
		{`{"type":"tool_use","id":"tool_1","name":"lookup","input":{"city":"Paris"}}`, `,"server_name":[]`, provider.ChunkTypeToolInputStart},
		{`{"type":"server_tool_use","id":"tool_1","name":"web_search","input":{"query":"Paris"}}`, `,"toolset_name":[]`, provider.ChunkTypeToolInputStart},
		{`{"type":"mcp_tool_use","id":"tool_1","name":"lookup","server_name":"weather","input":{}}`, `,"caller":42`, provider.ChunkTypeToolCall},
		{`{"type":"compaction","signature":"signed","content":"summary"}`, `,"id":{}`, provider.ChunkTypeTextStart},
		{`{"type":"fallback","from":{"model":"claude-fable-5"},"to":{"model":"claude-opus-4-8"}}`, `,"caller":42`, provider.ChunkTypeCustom},
	} {
		t.Run(anthropicChunkType(tt.block), func(t *testing.T) {
			var deltas []sseEntry
			if anthropicChunkType(tt.block) == "text" {
				deltas = []sseEntry{{event: "content_block_delta", data: `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`}}
			}
			want := read(t, tt.block, deltas...)
			if len(want) == 0 || want[0].Type != tt.start {
				t.Fatalf("expected first chunk %s, got %v", tt.start, want)
			}
			got := read(t, strings.TrimSuffix(tt.block, "}")+tt.extra+"}", deltas...)
			if len(got) != len(want) {
				t.Fatalf("got %d chunks with %s, want %d", len(got), tt.extra, len(want))
			}
			for i := range want {
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("chunk %d with %s = %+v, want %+v", i, tt.extra, got[i], want[i])
				}
			}
		})
	}

	t.Run("invalid_declared_caller", func(t *testing.T) {
		got := read(t, `{"type":"tool_use","id":"tool_1","name":"lookup","caller":42}`)
		if len(got) != 2 || got[0].Type != provider.ChunkTypeError || got[1].Type != provider.ChunkTypeFinish {
			t.Fatalf("expected validation error followed by finish, got %v", got)
		}
		var validationErr *providererrors.TypeValidationError
		if !errors.As(got[0].Err, &validationErr) || !strings.Contains(validationErr.Message, `"caller"`) {
			t.Fatalf("expected validation error for caller, got %v", got[0].Err)
		}
	})
}
