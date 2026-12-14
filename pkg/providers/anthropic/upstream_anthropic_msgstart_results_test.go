package anthropic

// Port of TS 67f696fb57 (#25822) anthropic-language-model.test.ts
// "should emit tool calls, search results, and sources from message_start content".

import (
	"fmt"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
