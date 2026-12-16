package google

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of three google-interactions-language-model.test.ts doGenerate cases.

// TS: packages/google/src/interactions/google-interactions-language-model.test.ts :: GoogleInteractionsLanguageModel.doGenerate > labels > rejects labels with non-string values before sending a request
func TestTSPortInteractionsRejectsNonStringLabelsBeforeSending(t *testing.T) {
	srv := &gbServer{routes: map[string]gbResponse{}}
	p := New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: srv}})
	model, err := p.Interactions("gemini-2.5-flash")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, how are you?"}}}}},
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"labels": map[string]interface{}{"invalid": 42}}},
	})
	if err == nil {
		t.Fatal("expected an error for a non-string label value")
	}
	if len(srv.calls) != 0 {
		t.Fatalf("requests sent = %d, want 0", len(srv.calls))
	}
}

// TS: packages/google/src/interactions/google-interactions-language-model.test.ts :: GoogleInteractionsLanguageModel.doGenerate > abort signal > rejects when the abort signal is aborted before the request is dispatched
//
// Go idiom: the AbortSignal is a context cancelled before the call.
func TestTSPortInteractionsRejectsWhenAbortedBeforeDispatch(t *testing.T) {
	srv := &gbServer{routes: map[string]gbResponse{}}
	p := New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: srv}})
	model, err := p.Interactions("gemini-2.5-flash")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = model.DoGenerate(ctx, &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, how are you?"}}}}},
	})
	if err == nil {
		t.Fatal("expected an error for a cancelled context")
	}
}

// TS: packages/google/src/interactions/google-interactions-language-model.test.ts :: GoogleInteractionsLanguageModel.doGenerate > tool calling (multi-step flow) > round-trips an assistant tool-call + tool-result message pair through the request body (step 2)
//
// A Go map has no insertion order, so the TS JSON output value (keys location,
// condition, temperature) is given as a json.RawMessage to keep its key order,
// which the stringified function_result carries.
func TestTSPortInteractionsRoundTripsToolCallAndResultThroughRequestBody(t *testing.T) {
	weather := types.Tool{Name: "getWeather", Description: "Get the current weather in a location", Parameters: map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"location": map[string]interface{}{"type": "string", "description": "The location to get the weather for"},
		},
		"required": []interface{}{"location"},
	}}
	text := func(s string) []types.ContentPart { return []types.ContentPart{types.TextContent{Text: s}} }
	var body map[string]interface{}
	interactionsGenerate(t, "tool-call-step2.json", &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: text("What is the weather in San Francisco right now?")},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ReasoningContent{Text: "", ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"signature": "sig-abc"}}},
				types.ToolCallContent{ToolCallID: "r7b1dyif", ToolName: "getWeather", Input: `{"location":"San Francisco"}`},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
				ToolCallID: "r7b1dyif", ToolName: "getWeather",
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: json.RawMessage(`{"location":"San Francisco","condition":"sunny","temperature":16}`)},
			}}},
		}},
		Tools: []types.Tool{weather},
	}, &body)
	rtWantEqual(t, body, `{
	  "input": [
	    {"content": [{"text": "What is the weather in San Francisco right now?", "type": "text"}], "type": "user_input"},
	    {"signature": "sig-abc", "type": "thought"},
	    {"arguments": {"location": "San Francisco"}, "id": "r7b1dyif", "name": "getWeather", "type": "function_call"},
	    {"call_id": "r7b1dyif", "name": "getWeather", "result": "{\"location\":\"San Francisco\",\"condition\":\"sunny\",\"temperature\":16}", "type": "function_result"}
	  ],
	  "model": "gemini-2.5-flash",
	  "tools": [{
	    "description": "Get the current weather in a location",
	    "name": "getWeather",
	    "parameters": {
	      "properties": {"location": {"description": "The location to get the weather for", "type": "string"}},
	      "required": ["location"],
	      "type": "object"
	    },
	    "type": "function"
	  }]
	}`)
}
