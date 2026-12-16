package agent

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Agent path of the class check in pkg/ai ts_port_core19_tool_call_fields_test.go
// (TS tool-loop-agent delegates to generateText: step content and toolCalls
// carry title/dynamic/invalid/error/providerExecuted/providerMetadata, the
// assistant response message carries only providerExecuted and providerOptions).
func TestTSPortCore19AgentToolCallFields(t *testing.T) {
	weather := types.Tool{Name: "weather", Title: "Weather", Parameters: map[string]interface{}{"type": "object"}}
	meta := map[string]interface{}{"p": map[string]interface{}{"k": "v"}}
	cases := []struct {
		name                           string
		call                           types.ToolCall
		title                          string
		dynamic, invalid, providerExec bool
		respPE                         bool
	}{
		{"static", types.ToolCall{ID: "c1", ToolName: "weather", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderMetadata: meta}, "Weather", false, false, false, false},
		{"invalid unknown tool", types.ToolCall{ID: "c2", ToolName: "nope", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderMetadata: meta}, "", true, true, false, false},
		{"provider-executed dynamic", types.ToolCall{ID: "c3", ToolName: "remote", Title: "provider title", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderExecuted: true, Dynamic: true, ProviderMetadata: meta}, "", true, false, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := NewToolLoopAgent(AgentConfig{
				Model: &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{c.call}}, nil
				}},
				Tools: []types.Tool{weather},
			})
			res, err := a.Generate(context.Background(), AgentGenerateOptions{Prompt: "x"})
			if err != nil {
				t.Fatal(err)
			}
			step := res.Steps[0]
			var content *types.ToolCallContent
			for _, p := range step.Content {
				switch v := p.(type) {
				case types.ToolCallContent:
					content = &v
				case *types.ToolCallContent:
					content = v
				}
			}
			if content == nil {
				t.Fatalf("no tool-call content in %+v", step.Content)
			}
			if content.Title != c.title || content.Dynamic != c.dynamic || content.Invalid != c.invalid || (content.Error != nil) != c.invalid ||
				content.ProviderExecuted != c.providerExec || len(content.ProviderMetadata) == 0 {
				t.Errorf("step content = %+v", *content)
			}
			if len(step.ToolCalls) != 1 || step.ToolCalls[0].Title != c.title || step.ToolCalls[0].Dynamic != c.dynamic || step.ToolCalls[0].Invalid != c.invalid {
				t.Errorf("step toolCalls = %+v", step.ToolCalls)
			}
			var resp *types.ToolCallContent
			for _, m := range res.FinalStep.Response.Messages {
				for _, p := range m.Content {
					switch v := p.(type) {
					case types.ToolCallContent:
						resp = &v
					case *types.ToolCallContent:
						resp = v
					}
				}
			}
			if resp == nil {
				t.Fatalf("no tool-call part in response messages %+v", res.FinalStep.Response.Messages)
			}
			if resp.Title != "" || resp.Dynamic || resp.Invalid || resp.Error != nil || resp.ProviderExecuted != c.respPE || len(resp.ProviderOptions) == 0 {
				t.Errorf("response tool call = %+v", *resp)
			}
		})
	}
}
