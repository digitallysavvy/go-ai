package openresponses

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tpcWire(t *testing.T, msgs []types.Message) interface{} {
	t.Helper()
	input, _, _, err := ConvertToOpenResponsesInputForProvider(msgs, "", "openai")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var got interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func tpcWant(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func tpcJSONResult(t *testing.T, callID, name, value string) types.ToolResultContent {
	t.Helper()
	// jsonorder keeps the author's key order, as JSON.stringify does in TS.
	v, ok := jsonorder.Parse([]byte(value))
	if !ok {
		t.Fatalf("bad JSON %s", value)
	}
	return types.ToolResultContent{ToolCallID: callID, ToolName: name, Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: v}}
}

func tpcWeatherUser() types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather in Tokyo?"}}}
}

// TS: packages/open-responses/src/responses/convert-to-open-responses-input.test.ts :: convertToOpenResponsesInput > tool messages > should convert tool message with json output
func TestTSPortOpenResponsesConvertsToolMessageWithJSONOutput(t *testing.T) {
	msgs := []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{tpcJSONResult(t, "call_123", "get_weather", `{"temperature":72,"condition":"sunny"}`)}}}
	input, _, _, err := ConvertToOpenResponsesInputForProvider(msgs, "", "openai")
	if err != nil {
		t.Fatal(err)
	}
	items, _ := input.([]interface{})
	if len(items) != 1 {
		t.Fatalf("items = %#v", input)
	}
	out, ok := items[0].(FunctionCallOutputItem)
	if !ok || out.CallID != "call_123" || out.Output != `{"temperature":72,"condition":"sunny"}` || out.Type != "function_call_output" {
		t.Fatalf("item = %#v", items[0])
	}
}

// TS: packages/open-responses/src/responses/convert-to-open-responses-input.test.ts :: convertToOpenResponsesInput > message chains > should convert user - assistant (tool call) - tool message chain
func TestTSPortOpenResponsesConvertsToolCallChain(t *testing.T) {
	msgs := []types.Message{
		tpcWeatherUser(),
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_weather", ToolName: "get_weather", Input: `{"location":"Tokyo"}`}}},
		{Role: types.RoleTool, Content: []types.ContentPart{tpcJSONResult(t, "call_weather", "get_weather", `{"temperature":25,"condition":"cloudy"}`)}},
	}
	want := tpcWant(t, `[
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"What is the weather in Tokyo?"}]},
	  {"type":"function_call","call_id":"call_weather","name":"get_weather","arguments":"{\"location\":\"Tokyo\"}"},
	  {"type":"function_call_output","call_id":"call_weather","output":"{\"temperature\":25,\"condition\":\"cloudy\"}"}]`)
	if got := tpcWire(t, msgs); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// TS: packages/open-responses/src/responses/convert-to-open-responses-input.test.ts :: convertToOpenResponsesInput > message chains > should convert a tool roundtrip with follow-up assistant message
func TestTSPortOpenResponsesConvertsToolRoundtripWithFollowUp(t *testing.T) {
	msgs := []types.Message{
		tpcWeatherUser(),
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call_weather", ToolName: "get_weather", Input: `{"location":"Tokyo"}`}}},
		{Role: types.RoleTool, Content: []types.ContentPart{tpcJSONResult(t, "call_weather", "get_weather", `{"temperature":25,"condition":"cloudy"}`)}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "It is 25 C and cloudy in Tokyo."}}},
	}
	want := tpcWant(t, `[
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"What is the weather in Tokyo?"}]},
	  {"type":"function_call","call_id":"call_weather","name":"get_weather","arguments":"{\"location\":\"Tokyo\"}"},
	  {"type":"function_call_output","call_id":"call_weather","output":"{\"temperature\":25,\"condition\":\"cloudy\"}"},
	  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"It is 25 C and cloudy in Tokyo."}]}]`)
	if got := tpcWire(t, msgs); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
