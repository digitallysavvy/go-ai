package streaming

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The shared compat decoder left a non-nil empty Arguments map for tool-call
// arguments that were cut off; the text now stays in RawArguments only.
func TestR116crprovCompatResponseCutToolArguments(t *testing.T) {
	body := []byte(`{"id":"x","model":"m","choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":"}}]},"finish_reason":"tool_calls"}]}`)
	var r types.GenerateResult
	if err := ApplyOpenAICompatibleChatResponse(&r, body, nil, "p"); err != nil {
		t.Fatal(err)
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Arguments != nil || r.ToolCalls[0].RawArguments != `{"a":` {
		t.Fatalf("tool call = %#v", r.ToolCalls)
	}
}
