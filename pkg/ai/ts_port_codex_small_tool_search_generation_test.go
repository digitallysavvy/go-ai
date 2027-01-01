package ai_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestTSPortCodexSmallToolSearchGeneration(t *testing.T) {
	const prompt = "Find the weather."
	emptySchema := map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false,
	}
	citySchema := map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}},
		"required":   []string{"city"}, "additionalProperties": false,
	}
	codeSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":  map[string]interface{}{"type": "string"},
			"input": map[string]interface{}{"type": "object", "propertyNames": map[string]interface{}{"type": "string"}, "additionalProperties": map[string]interface{}{}},
		},
		"required": []string{"name", "input"}, "additionalProperties": false,
	}
	modeNames := []string{"generateText", "streamText", "agent.generate", "agent.stream"}
	names := func(tools []types.Tool) []string {
		out := make([]string, 0, len(tools))
		for _, tool := range tools {
			out = append(out, tool.Name)
		}
		return out
	}
	marshal := func(t *testing.T, value interface{}) string {
		t.Helper()
		out, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	run := func(t *testing.T, mode string, early, custom, nested bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var mu sync.Mutex
		var calls []*provider.GenerateOptions
		var weatherInputs []map[string]interface{}
		var bindings [][]string
		searchConfig := ai.ToolSearchConfig{Name: "search"}
		if custom {
			searchConfig.Search = func(_ context.Context, _ string, candidates []ai.ToolSearchCandidate) ([]string, error) {
				var selected []string
				for _, candidate := range candidates {
					if candidate.Name == "getWeather" {
						selected = append(selected, candidate.Name)
					}
				}
				return selected, nil
			}
		}
		weather := types.Tool{
			Name: "getWeather", DeferLoading: true, Description: "Weather forecast", Parameters: citySchema,
			Execute: func(_ context.Context, input map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				mu.Lock()
				weatherInputs = append(weatherInputs, input)
				mu.Unlock()
				if nested {
					return "sunny", nil
				}
				return fmt.Sprintf("%s: sunny", input["city"]), nil
			},
		}
		tools := []types.Tool{
			ai.ToolSearch(searchConfig), weather,
			{Name: "unrelated", DeferLoading: true, Description: "Send email", Parameters: emptySchema},
		}
		var routing ai.ExperimentalToolCallers
		search := types.ToolCall{ID: "search", ToolName: "search", Arguments: map[string]interface{}{"query": "weather"}}
		getWeather := types.ToolCall{ID: "weather", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "Bangalore"}}
		if nested {
			tools[1].Parameters = emptySchema
			code := types.Tool{
				Name: "code", Type: types.ToolTypeFunction, Description: "Stable code tool.", Parameters: codeSchema,
				ExperimentalToolCaller: &types.ToolCallerDefinition{
					Type: types.ToolCallerTypeLocal,
					Bind: func(available []types.Tool) types.Tool {
						boundNames := names(available)
						mu.Lock()
						bindings = append(bindings, boundNames)
						mu.Unlock()
						return types.Tool{
							Name: "code", Description: "Bound to " + strings.Join(boundNames, ","), Parameters: codeSchema,
							Execute: func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
								for _, tool := range available {
									if tool.Name == input["name"] {
										arguments, _ := input["input"].(map[string]interface{})
										return tool.Execute(ctx, arguments, options)
									}
								}
								return nil, fmt.Errorf("missing nested tool %v", input["name"])
							},
						}
					},
					PrepareModelMessage: func(available []types.Tool) *string {
						text := "Catalog: " + strings.Join(names(available), ", ")
						return &text
					},
				},
			}
			tools = append([]types.Tool{code}, tools...)
			routing = ai.ExperimentalToolCallers{"search": {"code"}, "getWeather": {"code"}, "unrelated": {"code"}}
			search.ToolName = "code"
			search.Arguments = map[string]interface{}{"name": "search", "input": map[string]interface{}{"query": "weather"}}
			getWeather.ToolName = "code"
			getWeather.Arguments = map[string]interface{}{"name": "getWeather", "input": map[string]interface{}{}}
		}
		initial := []types.ToolCall{search}
		if early {
			earlyCall := getWeather
			earlyCall.ID = "too-early"
			initial = append(initial, earlyCall)
		}
		stepCalls := [][]types.ToolCall{initial, {getWeather}, nil}
		one := int64(1)
		usage := types.Usage{
			InputTokens: &one, InputDetails: &types.InputTokenDetails{NoCacheTokens: &one},
			OutputTokens: &one, OutputDetails: &types.OutputTokenDetails{TextTokens: &one},
		}
		step := func(opts *provider.GenerateOptions) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			n := len(calls)
			calls = append(calls, opts)
			if n >= len(stepCalls) {
				return 0, fmt.Errorf("unexpected model call %d", n)
			}
			if !nested && n == 1 && len(weatherInputs) != 0 {
				t.Errorf("weather executed before the second model call: %v", weatherInputs)
			}
			return n, nil
		}
		model := &testutil.MockLanguageModel{
			DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				n, err := step(opts)
				if err != nil {
					return nil, err
				}
				if n < 2 {
					return &types.GenerateResult{ToolCalls: stepCalls[n], Usage: usage, FinishReason: types.FinishReasonToolCalls}, nil
				}
				return &types.GenerateResult{Text: "sunny", Usage: usage, FinishReason: types.FinishReasonStop}, nil
			},
			DoStreamFunc: func(_ context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
				n, err := step(opts)
				if err != nil {
					return nil, err
				}
				chunks := []provider.StreamChunk{}
				finish := types.FinishReasonToolCalls
				for _, call := range stepCalls[n] {
					chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &call})
				}
				if n == 2 {
					finish = types.FinishReasonStop
					chunks = append(chunks,
						provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text"},
						provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text", Text: "sunny"},
						provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text"},
					)
				}
				chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, Usage: &usage, FinishReason: finish})
				return testutil.NewMockTextStream(chunks), nil
			},
		}
		stop := []ai.StopCondition{ai.IsStepCount(3)}
		var generated *ai.GenerateTextResult
		var streamed *ai.StreamTextResult
		var err error
		switch mode {
		case "generateText":
			generated, err = ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Prompt: prompt, Tools: tools, StopWhen: stop, ExperimentalToolCallers: routing})
		case "streamText":
			streamed, err = ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: prompt, Tools: tools, StopWhen: stop, ExperimentalToolCallers: routing})
		case "agent.generate", "agent.stream":
			loop := agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: tools, StopWhen: stop, ExperimentalToolCallers: routing})
			opts := agent.AgentGenerateOptions{Prompt: prompt}
			if mode == "agent.generate" {
				generated, err = loop.Generate(ctx, opts)
			} else {
				streamed, err = loop.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: opts})
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		var text string
		var steps []types.StepResult
		if streamed != nil {
			text, steps = streamed.Text(), streamed.Steps()
			if err := streamed.Err(); err != nil {
				t.Fatal(err)
			}
		} else {
			text, steps = generated.Text, generated.Steps
		}
		mu.Lock()
		defer mu.Unlock()
		if text != "sunny" || len(weatherInputs) != 1 {
			t.Errorf("text = %q, weather calls = %v, want sunny and one call", text, weatherInputs)
		}
		if len(calls) != 3 || len(steps) != 3 {
			t.Fatalf("%d model calls and %d steps, want three of each", len(calls), len(steps))
		}
		for _, call := range calls {
			if strings.Contains(marshal(t, call), "unrelated") {
				t.Error("model call mentioned unrelated tool")
			}
		}
		if nested {
			wantBindings := [][]string{{"search"}, {"search", "getWeather"}, {"search", "getWeather"}}
			if !reflect.DeepEqual(bindings, wantBindings) {
				t.Errorf("bindings = %v, want %v", bindings, wantBindings)
			}
			firstTools := marshal(t, calls[0].Tools)
			for i, call := range calls {
				if !slices.Equal(names(call.Tools), []string{"code"}) || marshal(t, call.Tools) != firstTools {
					t.Errorf("step %d definitions = %s, want stable code definition %s", i, marshal(t, call.Tools), firstTools)
				}
			}
			if strings.Contains(marshal(t, calls[0].Prompt), "getWeather") {
				t.Error("first prompt mentions deferred getWeather")
			}
			first, second := calls[0].Prompt.Messages, calls[1].Prompt.Messages
			catalog := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Catalog: search, getWeather"}}}
			if !slices.ContainsFunc(second, func(msg types.Message) bool { return reflect.DeepEqual(msg, catalog) }) {
				t.Errorf("second prompt is missing the discovery catalog: %s", marshal(t, calls[1].Prompt))
			}
			if len(second) < len(first) || !reflect.DeepEqual(second[:len(first)], first) {
				t.Errorf("first prompt did not persist at the start of the second: %s", marshal(t, calls[1].Prompt))
			}
			if got := strings.Count(marshal(t, calls[2].Prompt), "Catalog: search, getWeather"); got != 1 {
				t.Errorf("third prompt contains %d copies of discovery catalog, want 1", got)
			}
			return
		}
		if want := []map[string]interface{}{{"city": "Bangalore"}}; !reflect.DeepEqual(weatherInputs, want) {
			t.Errorf("weather inputs = %v, want %v", weatherInputs, want)
		}
		wantNames := [][]string{{"search"}, {"search", "getWeather"}, {"search", "getWeather"}}
		wantUser := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: prompt}}}}
		for i, call := range calls {
			if got := names(call.Tools); !slices.Equal(got, wantNames[i]) {
				t.Fatalf("step %d names = %v, want %v", i, got, wantNames[i])
			}
			var user []types.Message
			for _, msg := range call.Prompt.Messages {
				if msg.Role == types.RoleUser {
					user = append(user, msg)
				}
			}
			if !reflect.DeepEqual(user, wantUser) {
				t.Errorf("step %d user messages = %s, want %s", i, marshal(t, user), marshal(t, wantUser))
			}
		}
		discovered := calls[1].Tools[1]
		if cmp.Or(discovered.Type, types.ToolTypeFunction) != types.ToolTypeFunction || discovered.Name != "getWeather" ||
			!reflect.DeepEqual(discovered.Parameters, citySchema) {
			t.Errorf("discovered definition = %s", marshal(t, discovered))
		}
		if marshal(t, calls[0].Tools[0]) != marshal(t, calls[1].Tools[0]) {
			t.Error("search definition changed between steps")
		}
		wantSearch := map[string]interface{}{"tools": []map[string]interface{}{{"name": "getWeather", "description": "Weather forecast"}}}
		if len(steps[0].ToolResults) == 0 || !reflect.DeepEqual(steps[0].ToolResults[0].Result, wantSearch) {
			t.Errorf("first step tool results = %v, want first output %v", steps[0].ToolResults, wantSearch)
		}
		if len(steps[1].ToolResults) == 0 || steps[1].ToolResults[0].Result != "Bangalore: sunny" {
			t.Errorf("second step tool results = %v, want first output Bangalore: sunny", steps[1].ToolResults)
		}
		if early && !slices.ContainsFunc(steps[0].Content, func(part types.ContentPart) bool {
			err, ok := part.(types.ToolErrorContent)
			return ok && err.ToolCallID == "too-early"
		}) {
			t.Errorf("first step has no tool-error for too-early: %v", steps[0].Content)
		}
	}

	// TS: packages/ai/src/tool-search/tool-search.test.ts :: %s tool search > adds discovered definitions on the next step without injecting messages (early call: $callEarly, custom search: $customSearch)
	t.Run("DirectDiscovery", func(t *testing.T) {
		for _, mode := range modeNames {
			for _, early := range []bool{false, true} {
				for _, custom := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/early=%t/custom=%t", mode, early, custom), func(t *testing.T) {
						run(t, mode, early, custom, false)
					})
				}
			}
		}
	})

	// TS: packages/ai/src/tool-search/tool-search.test.ts :: %s tool search > discovers a nested tool, announces it on the next step, and executes it with a stable model definition
	t.Run("NestedDiscovery", func(t *testing.T) {
		for _, mode := range modeNames {
			t.Run(mode, func(t *testing.T) { run(t, mode, false, false, true) })
		}
	})
}
