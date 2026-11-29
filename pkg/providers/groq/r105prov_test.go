package groq

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r105provTier string

type r105provFlag bool

// Every option TS groqLanguageModelChatOptions declares reaches the wire with
// its TS wire name; a named string / bool type passes the schema check, so it
// must be sent, not dropped. Unknown keys are stripped (not sent).
func TestR105provGroqEveryOptionReachesTheWire(t *testing.T) {
	build := func(model string, groq interface{}, stream bool) map[string]interface{} {
		opts := &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"groq": groq},
			ResponseFormat:  &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}},
		}
		body, _ := NewLanguageModel(New(Config{APIKey: "k"}), model).buildRequestBodyWithWarnings(opts, stream)
		return body
	}
	for _, stream := range []bool{false, true} {
		for name, groq := range map[string]interface{}{
			"map": map[string]interface{}{
				"serviceTier": "auto", "parallelToolCalls": true, "reasoningFormat": "raw", "reasoningEffort": "medium",
				"user": "u", "structuredOutputs": false, "strictJsonSchema": false, "extra": "x",
			},
			"named": map[string]interface{}{
				"serviceTier": r105provTier("auto"), "parallelToolCalls": r105provFlag(true), "reasoningFormat": r105provTier("raw"),
				"reasoningEffort": r105provTier("medium"), "user": r105provTier("u"), "structuredOutputs": r105provFlag(false), "strictJsonSchema": r105provFlag(false),
			},
		} {
			body := build("openai/gpt-oss-20b", groq, stream)
			for k, v := range map[string]interface{}{"service_tier": "auto", "parallel_tool_calls": true, "reasoning_format": "raw", "reasoning_effort": "medium", "user": "u"} {
				if body[k] != v {
					t.Errorf("%s stream=%v: %s = %v, want %v", name, stream, k, body[k], v)
				}
			}
			if rf, _ := body["response_format"].(map[string]interface{}); rf["type"] != "json_object" {
				t.Errorf("%s stream=%v: structuredOutputs=false: response_format = %v", name, stream, body["response_format"])
			}
			if _, ok := body["extra"]; ok {
				t.Errorf("%s: unknown key sent", name)
			}
		}
	}
	// A typed nil namespace is absent.
	body := build("openai/gpt-oss-20b", (*r104utilGroqOptions)(nil), false)
	if _, ok := body["service_tier"]; ok {
		t.Errorf("typed nil namespace sent %v", body)
	}
}
