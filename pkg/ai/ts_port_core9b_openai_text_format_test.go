package ai_test

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TS: packages/ai/src/generate-text/openai-text-format-update.test.ts :: OpenAI format updates through %sText > preserves controls, validates Output, and replays history (store: %s)
func TestTSPortCore9b_OpenAITextFormatUpdate(t *testing.T) {
	m := tsp9bM
	format := m("type", "json_schema", "name", "crate_count", "strict", true, "schema", m("type", "object",
		"properties", m("total", m("type", "number")), "required", []interface{}{"total"}, "additionalProperties", false))
	for _, method := range []string{"generate", "stream"} {
		for _, store := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/store=%v", method, store), func(t *testing.T) {
				rec := &tsp9bRecorder{respond: func(n int, stream bool) []byte {
					text := "There are 43 crates."
					if n == 1 {
						text = `{"total":43}`
					}
					item := m("id", fmt.Sprintf("msg_%d", n), "type", "message", "role", "assistant", "phase", "final_answer",
						"content", []interface{}{m("type", "output_text", "text", text, "annotations", []interface{}{})})
					response := m("id", fmt.Sprintf("resp_%d", n), "created_at", 0, "model", "gpt-6-astra", "output", []interface{}{item},
						"usage", m("input_tokens", 20, "output_tokens", 10), "prompt_cache_diagnostics", m("type", "cache_hit"))
					return tsp9bOpenAIResponse(t, stream, response,
						m("type", "response.created", "response", response),
						m("type", "response.output_item.added", "output_index", 0, "item", item),
						m("type", "response.output_text.delta", "item_id", item["id"], "output_index", 0, "content_index", 0, "delta", text),
						m("type", "response.output_item.done", "output_index", 0, "item", item),
						m("type", "response.completed", "response", response))
				}}
				model := tsp9bOpenAIModel(t, rec, "gpt-6-astra")
				openaiOpts := func(extra ...interface{}) map[string]interface{} {
					o := m("store", store, "textFormat", m("type", "text"))
					for k, v := range m(extra...) {
						o[k] = v
					}
					return m("openai", o)
				}
				messages := []types.Message{tsp9bText(types.RoleUser, "There are 17 red and 26 blue crates.")}
				first := tsp9bInvoke(t, method, tsp9bCall{Model: model, Messages: messages, ProviderOptions: openaiOpts()})
				messages = append(append(messages, first.ResponseMessages...), tsp9bSystemUpdate("textFormatUpdate", format), tsp9bText(types.RoleUser, "Count all the crates."))
				second := tsp9bInvoke(t, method, tsp9bCall{Model: model, Messages: messages,
					Output:          ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(m("type", "object", "properties", m("total", m("type", "number")), "required", []interface{}{"total"}))}),
					ProviderOptions: openaiOpts("promptCacheOptions", m("comparisonResponseId", first.ResponseID))})
				if !tsp9bSame(t, second.Output, m("total", 43)) {
					t.Fatalf("output = %#v, want {total: 43}", second.Output)
				}
				md, _ := second.ProviderMetadata.(map[string]interface{})
				oa, _ := tsp9bDecode(t, tsp9bJSONText(t, md["openai"])).(map[string]interface{})
				if !tsp9bSame(t, oa["promptCacheDiagnostics"], m("type", "cache_hit")) {
					t.Fatalf("providerMetadata.openai = %v", md["openai"])
				}
				messages = append(append(messages, second.ResponseMessages...), tsp9bSystemUpdate("textFormatUpdate", m("type", "text")), tsp9bText(types.RoleUser, "Say it in plain text."))
				third := tsp9bInvoke(t, method, tsp9bCall{Model: model, Messages: messages, ProviderOptions: openaiOpts()})
				if third.Text != "There are 43 crates." {
					t.Fatalf("third text = %q", third.Text)
				}
				bodies := rec.requests(t)
				if len(bodies) != 3 {
					t.Fatalf("calls = %d, want 3", len(bodies))
				}
				for i, b := range bodies {
					if tf, _ := b["text"].(map[string]interface{}); !tsp9bSame(t, tf["format"], m("type", "text")) {
						t.Fatalf("body %d text.format = %v", i, b["text"])
					}
				}
				in1, _ := bodies[1]["input"].([]interface{})
				in2, _ := bodies[2]["input"].([]interface{})
				if len(in1) < 3 || !tsp9bSame(t, in1[2], m("type", "configuration_update", "text", m("format", format))) {
					t.Fatalf("bodies[1].input = %s", tsp9bJSONText(t, in1))
				}
				if len(in2) < len(in1) || !tsp9bSame(t, in2[:len(in1)], in1) {
					t.Fatalf("bodies[2].input does not start with bodies[1].input:\n%s\n%s", tsp9bJSONText(t, in2), tsp9bJSONText(t, in1))
				}
				if len(in2) < 6 || !tsp9bSame(t, in2[5], m("type", "configuration_update", "text", m("format", m("type", "text")))) {
					t.Fatalf("bodies[2].input = %s", tsp9bJSONText(t, in2))
				}
				if !tsp9bSame(t, bodies[1]["prompt_cache_options"], m("comparison_response_id", "resp_0")) {
					t.Fatalf("prompt_cache_options = %v", bodies[1]["prompt_cache_options"])
				}
			})
		}
	}
}
