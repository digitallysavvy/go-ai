package ai_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	_ "github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

func TestR121JSONDoorDeathHarnessAndModels(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "harness-MarshalTagged-StartFrame-toolschema-self", Run: func(t *testing.T) {
			_, err := harness.MarshalTagged("start", &claudecode.StartFrame{StartBase: bridge.StartBase{Tools: []harness.ToolSpec{{Name: "t", InputSchema: map[string]any{"x": vSelf()}}}}})
			t.Logf("err=%v", err)
		}},
		{Name: "jsonstr-TurnSettings-toolschema-self", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(harness.TurnSettings{Tools: []harness.ToolSpec{{Name: "t", InputSchema: vSelf()}}})
			t.Logf("err=%v", err)
		}},
		{Name: "policy-HTTPPolicyClient-Evaluate-self", Run: func(t *testing.T) {
			_, err := policy.HTTPPolicyClient("http://127.0.0.1:1").Evaluate(context.Background(), "p", map[string]any{"x": vSelf()})
			t.Logf("err=%v", err)
		}},
		{Name: "ValidateUIMessages-metadata-self", Run: func(t *testing.T) {
			_, err := ai.ValidateUIMessages(context.Background(), ai.ValidateUIMessagesOptions{Messages: []any{map[string]any{"id": "1", "role": "user", "parts": []any{}, "metadata": vSelf()}}})
			t.Logf("err=%v", err)
		}},
		{Name: "ValidateUIMessages-metadata-ptrrecv", Run: func(t *testing.T) {
			_, err := ai.ValidateUIMessages(context.Background(), ai.ValidateUIMessagesOptions{Messages: []any{map[string]any{"id": "1", "role": "user", "parts": []any{}, "metadata": map[string]any{"m": vPtrRecv{X: vSelf()}}}}})
			t.Logf("err=%v", err)
		}},
		{Name: "anthropic-Serialize-thinking-self", Run: func(t *testing.T) {
			p := anthropic.New(anthropic.Config{APIKey: "k"})
			m, err := p.LanguageModelWithOptions("claude-x", &anthropic.ModelOptions{Fallbacks: []anthropic.FallbackConfig{{Thinking: map[string]interface{}{"x": vSelf()}}}})
			if err != nil {
				t.Fatal(err)
			}
			_ = m.(*anthropic.LanguageModel).Serialize()
		}},
		{Name: "provider-DeserializeModel-config-self", Run: func(t *testing.T) {
			_, err := provider.DeserializeModel(provider.SerializedModel{Provider: "openai", ModelID: "m", Config: map[string]interface{}{"apiKey": "k", "x": vSelf()}})
			t.Logf("err=%v", err)
		}},
		{Name: "jsonstr-SemConvPart-self", Run: func(t *testing.T) {
			_, err := jsonstr.Marshal(telemetry.SemConvPart{"type": "tool_call_response", "response": vSelf()})
			t.Logf("err=%v", err)
		}},
	})
}
