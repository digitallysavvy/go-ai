//go:build tsportred

package deepseek

import (
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexTailDeepSeekCyclicToolValues(t *testing.T) {
	cases := []struct{ name, role, id, number string }{
		// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > tool argument and output serialization resilience > safely serializes BigInt and circular structures in tool call arguments
		{"arguments", "assistant", "id", "12345678901234567890"},
		// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > tool argument and output serialization resilience > safely serializes BigInt and circular structures in tool responses
		{"output", "tool", "count", "999999999999999999"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, ok := new(big.Int).SetString(tc.number, 10)
			if !ok {
				t.Fatal("invalid big integer fixture")
			}
			value := map[string]any{tc.id: n}
			value["self"] = value
			msg := types.Message{Role: types.MessageRole(tc.role)}
			if tc.role == "assistant" {
				msg.ToolCalls = []types.ToolCall{{ID: "call-2", ToolName: "process", Arguments: value}}
			} else {
				msg.Content = []types.ContentPart{types.ToolResultContent{ToolCallID: "call-3", ToolName: "getData", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: value}}}
			}
			var wire struct {
				Messages []struct {
					Role, Content string
					ToolCalls     []struct{ Function struct{ Arguments string } } `json:"tool_calls"`
				}
			}
			p := newDeepseekProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))}, nil
			})
			m, err := p.LanguageModel("deepseek-chat")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{msg}}}); err != nil {
				t.Fatal(err)
			}
			if len(wire.Messages) != 1 || wire.Messages[0].Role != tc.role {
				t.Fatalf("messages=%+v", wire.Messages)
			}
			entry := wire.Messages[0]
			got := entry.Content
			if tc.role == "assistant" {
				if len(entry.ToolCalls) != 1 {
					t.Fatalf("tool calls=%+v", entry.ToolCalls)
				}
				got = entry.ToolCalls[0].Function.Arguments
			}
			if !strings.Contains(got, `"`+tc.id+`":"`+tc.number+`"`) || !strings.Contains(got, `"self":"[Circular]"`) {
				t.Fatalf("wire value=%q, want decimal string and [Circular]", got)
			}
		})
	}
}
