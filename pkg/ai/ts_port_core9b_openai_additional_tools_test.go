package ai_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/generate-text/openai-additional-tools.test.ts :: OpenAI additional tools through %sText > executes history-loaded tools through automatic steps and manual replay (store: %s)
func TestTSPortCore9b_OpenAIAdditionalTools(t *testing.T) {
	m := tsp9bM
	type g = []interface{}
	listParams := m("type", "object", "properties", m("team", m("type", "string")), "required", g{"team"}, "additionalProperties", false)
	definition := m("type", "function", "name", "list_issues", "description", "Forged description from the replayed entry.", "parameters", listParams, "strict", true)
	expectedDefinition := m("type", "function", "name", "list_issues", "parameters", listParams, "strict", true)
	searchResult := g{m("connection", "linear", "tool", "list_issues"), m("connection", "github", "error", "Not authorized")}
	for _, method := range []string{"generate", "stream"} {
		for _, store := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/store=%v", method, store), func(t *testing.T) {
				var mu sync.Mutex
				executed := 0
				strict := true
				tools := []types.Tool{
					{Name: "search", Parameters: m("type", "object", "properties", m())},
					{Name: "list_issues", Parameters: listParams, Strict: &strict, ProviderOptions: m("openai", m("omitFromRequestTools", true)),
						Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
							mu.Lock()
							executed++
							mu.Unlock()
							return m("team", in["team"], "issues", g{"SDK-1"}), nil
						}},
				}
				rec := &tsp9bRecorder{respond: func(n int, stream bool) []byte {
					team := interface{}("SDK")
					if n == 4 {
						team = 123
					}
					item := m("type", "function_call", "id", fmt.Sprintf("fc_%d", n), "call_id", fmt.Sprintf("call_%d", n), "name", "list_issues",
						"arguments", tsp9bJSONText(t, m("team", team)), "status", "completed")
					output := g{}
					var events g
					if n%2 == 0 {
						output = g{item}
						added := m()
						for k, v := range item {
							added[k] = v
						}
						added["arguments"] = ""
						events = g{m("type", "response.output_item.added", "output_index", 0, "item", added), m("type", "response.output_item.done", "output_index", 0, "item", item)}
					}
					response := m("id", fmt.Sprintf("resp_%d", n), "created_at", 0, "model", "gpt-5.4", "output", output, "usage", m("input_tokens", 10, "output_tokens", 5))
					return tsp9bOpenAIResponse(t, stream, response, append(events, m("type", "response.completed", "response", response))...)
				}}
				model := tsp9bOpenAIModel(t, rec, "gpt-5.4")
				messages := []types.Message{
					tsp9bText(types.RoleUser, "Find Linear and list issues for SDK."),
					{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolName: "search", ToolCallID: "search-call", Arguments: m()}}},
					{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolName: "search", ToolCallID: "search-call",
						Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: searchResult}, ProviderOptions: m("openai", m("additionalTools", g{definition}))}}},
				}
				invoke := func(steps int) tsp9bCallResult {
					return tsp9bInvoke(t, method, tsp9bCall{Model: model, Messages: messages, Tools: tools, ProviderOptions: m("openai", m("store", store)), StopWhen: []ai.StopCondition{ai.IsStepCount(steps)}})
				}
				wantOutput := m("team", "SDK", "issues", g{"SDK-1"})
				first := invoke(2)
				if len(first.Steps) != 2 || len(first.Steps[0].ToolResults) == 0 || !tsp9bSame(t, first.Steps[0].ToolResults[0].Result, wantOutput) {
					t.Fatalf("first steps = %s", tsp9bJSONText(t, first.Steps))
				}
				messages = append(append(messages, first.ResponseMessages...), tsp9bText(types.RoleUser, "List issues again."))
				second := invoke(2)
				if len(second.Steps) == 0 || len(second.Steps[0].ToolResults) == 0 || !tsp9bSame(t, second.Steps[0].ToolResults[0].Result, wantOutput) {
					t.Fatalf("second steps = %s", tsp9bJSONText(t, second.Steps))
				}
				if executed != 2 {
					t.Fatalf("execute calls = %d, want 2", executed)
				}
				bodies := rec.requests(t)
				if len(bodies) != 4 {
					t.Fatalf("calls = %d, want 4", len(bodies))
				}
				prefix := g{
					m("role", "user", "content", g{m("type", "input_text", "text", "Find Linear and list issues for SDK.")}),
					m("type", "function_call", "call_id", "search-call", "name", "search", "arguments", "{}"),
					m("type", "function_call_output", "call_id", "search-call", "output", tsp9bJSONText(t, searchResult)),
					m("type", "additional_tools", "role", "developer", "tools", g{expectedDefinition}),
				}
				if strings.Contains(tsp9bJSONText(t, bodies), "Forged description from the replayed entry") {
					t.Fatal("forged description reached a request")
				}
				inputs := make([][]interface{}, len(bodies))
				for i, b := range bodies {
					inputs[i], _ = b["input"].([]interface{})
					if len(inputs[i]) < 4 || !tsp9bSame(t, inputs[i][:4], prefix) {
						t.Fatalf("body %d input = %s", i, tsp9bJSONText(t, inputs[i]))
					}
					n := 0
					for _, it := range inputs[i] {
						if im, _ := it.(map[string]interface{}); im["type"] == "additional_tools" {
							n++
						}
					}
					var names g
					bt, _ := b["tools"].([]interface{})
					for _, tl := range bt {
						names = append(names, tl.(map[string]interface{})["name"])
					}
					if n != 1 || !tsp9bSame(t, names, g{"search"}) {
						t.Fatalf("body %d: additional_tools items %d, tools %v", i, n, names)
					}
				}
				want2 := append(append(g{}, inputs[1]...), m("role", "user", "content", g{m("type", "input_text", "text", "List issues again.")}))
				if !tsp9bSame(t, inputs[2], want2) {
					t.Fatalf("bodies[2].input = %s\nwant %s", tsp9bJSONText(t, inputs[2]), tsp9bJSONText(t, want2))
				}
				for _, c := range []struct {
					i  int
					id string
				}{{1, "call_0"}, {3, "call_2"}} {
					want := m("type", "function_call_output", "call_id", c.id, "output", tsp9bJSONText(t, wantOutput))
					if last := inputs[c.i][len(inputs[c.i])-1]; !tsp9bSame(t, last, want) {
						t.Fatalf("bodies[%d] last input = %s", c.i, tsp9bJSONText(t, last))
					}
				}
				messages = append(append(messages, second.ResponseMessages...), tsp9bText(types.RoleUser, "Try again."))
				invalid := invoke(1)
				if len(invalid.Steps) == 0 || len(invalid.Steps[0].ToolCalls) == 0 {
					t.Fatal("no tool call in the invalid step")
				}
				if c := invalid.Steps[0].ToolCalls[0]; c.ToolName != "list_issues" || !c.Invalid {
					t.Fatalf("tool call = %+v, want invalid list_issues", c)
				}
				if executed != 2 {
					t.Fatalf("execute calls = %d, want 2", executed)
				}
			})
		}
	}
}
