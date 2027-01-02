package deepseek

import (
	"errors"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexTailDeepSeekCyclicToolValues(t *testing.T) {
	cases := []struct{ name, role, id, number string }{
		{"arguments", "assistant", "id", "12345678901234567890"},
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
			var requests int
			p := newDeepseekProviderWithTransport(t, func(*http.Request) (*http.Response, error) {
				requests++
				return nil, errors.New("unexpected request")
			})
			m, err := p.LanguageModel("deepseek-chat")
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{msg}}})
			callID, part := "call-2", "tool call arguments"
			if tc.role == "tool" {
				callID, part = "call-3", "tool result output value (json)"
			}
			if requests != 0 || err == nil || !strings.Contains(err.Error(), "messages[0]") || !strings.Contains(err.Error(), callID) || !strings.Contains(err.Error(), part) || !strings.Contains(err.Error(), "cycle") {
				t.Fatalf("requests=%d error=%v; want pre-request cycle error naming message index, call ID and part", requests, err)
			}
		})
	}
}
