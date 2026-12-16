package anthropic

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Ports of packages/anthropic/src/convert-to-anthropic-prompt.test.ts, using
// prompt.ConvertToAnthropicPrompt.
// Expected values are the TS fixtures with `undefined` fields removed (an
// absent key in the Go maps). Go idiom: warnings is the result's Warnings
// slice; the TS toolNameMapping default is a nil ToProviderToolName.

var ephemeral = map[string]interface{}{"type": "ephemeral"}

func anthropicOpt(kv ...interface{}) map[string]interface{} {
	inner := map[string]interface{}{}
	for i := 0; i+1 < len(kv); i += 2 {
		inner[kv[i].(string)] = kv[i+1]
	}
	return map[string]interface{}{"anthropic": inner}
}

// assertJSONEqual compares got (as JSON) with the wanted JSON text.
func assertJSONEqual(t *testing.T, label string, got interface{}, wantJSON string) {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal: %v", label, err)
	}
	var gotV, wantV interface{}
	_ = json.Unmarshal(gb, &gotV)
	if err := json.Unmarshal([]byte(wantJSON), &wantV); err != nil {
		t.Fatalf("%s: bad want JSON: %v", label, err)
	}
	if !reflect.DeepEqual(gotV, wantV) {
		t.Errorf("%s mismatch\n got: %s\nwant: %s", label, gb, wantJSON)
	}
}

func tsAnthropicConvert(t *testing.T, msgs []types.Message, opts prompt.AnthropicPromptOptions) *prompt.AnthropicPrompt {
	t.Helper()
	res, err := prompt.ConvertToAnthropicPrompt(msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var tsForeignNamespaces = []string{"google", "vertex", "googleVertex"}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: foreign provider history > preserves message cache control and trims prefill before empty %s text
func TestTSPortAnthropicPromptForeignEmptyTextKeepsMessageCacheControl(t *testing.T) {
	for _, ns := range tsForeignNamespaces {
		t.Run(ns, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{{
				Role: types.RoleAssistant, ProviderOptions: anthropicOpt("cacheControl", ephemeral),
				Content: []types.ContentPart{
					types.TextContent{Text: "Answer  "},
					types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
				},
			}}, prompt.AnthropicPromptOptions{})
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[{"type":"text","text":"Answer","cache_control":{"type":"ephemeral"}}]}]`)
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %v, want none", res.Warnings)
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: foreign provider history > omits empty %s signature text from assistant content
func TestTSPortAnthropicPromptForeignEmptySignatureTextOmitted(t *testing.T) {
	for _, ns := range tsForeignNamespaces {
		t.Run(ns, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{{
				Role: types.RoleAssistant,
				Content: []types.ContentPart{
					types.TextContent{Text: "A"},
					types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
					types.TextContent{Text: "B"},
				},
			}}, prompt.AnthropicPromptOptions{})
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[{"type":"text","text":"A"},{"type":"text","text":"B"}]}]`)
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: custom media conversion > converts the original file part and preserves %s cache control
func TestTSPortAnthropicPromptCustomMediaPreservesCacheControl(t *testing.T) {
	for _, location := range []string{"part", "message"} {
		t.Run(location, func(t *testing.T) {
			file := types.FileContent{
				MediaType: "video/mp4",
				FileData:  types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"custom": "video-id"}},
				ProviderOptions: map[string]interface{}{
					"custom": map[string]interface{}{"fps": 2},
				},
			}
			msg := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Describe."}, nil}}
			if location == "part" {
				file.ProviderOptions["anthropic"] = map[string]interface{}{"cacheControl": ephemeral}
			} else {
				msg.ProviderOptions = anthropicOpt("cacheControl", ephemeral)
			}
			msg.Content[1] = file
			var seen types.FileContent
			res := tsAnthropicConvert(t, []types.Message{msg}, prompt.AnthropicPromptOptions{
				SendReasoning: boolPtr(false),
				ConvertMediaPart: func(part types.FileContent) (map[string]interface{}, error) {
					seen = part
					return map[string]interface{}{"type": "video", "source": map[string]interface{}{"type": "url", "url": "https://example.com/video.mp4"}}, nil
				},
			})
			if seen.MediaType != "video/mp4" || seen.FileData.Reference["custom"] != "video-id" || seen.ProviderOptions["custom"] == nil {
				t.Errorf("converter received %+v, want the original file part", seen)
			}
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"user","content":[{"type":"text","text":"Describe."},{"type":"video","source":{"type":"url","url":"https://example.com/video.mp4"},"cache_control":{"type":"ephemeral"}}]}]`)
			if len(res.Betas) != 0 {
				t.Errorf("betas = %v, want none", res.Betas)
			}
		})
	}
}

func tsWarnTexts(ws []types.Warning) []string {
	out := []string{}
	for _, w := range ws {
		m := w.Message
		if m == "" {
			m = w.Details
		}
		out = append(out, m)
	}
	return out
}

func tsCaller(typ, toolID string) map[string]interface{} {
	return anthropicOpt("caller", map[string]interface{}{"type": typ, "toolId": toolID})
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: orphaned programmatic callers > should normalize historical %s callers without changing calls or results
func TestTSPortAnthropicPromptNormalizesHistoricalCallers(t *testing.T) {
	for _, callerType := range []string{"code_execution_20250825", "code_execution_20260120"} {
		t.Run(callerType, func(t *testing.T) {
			opts := anthropicOpt("caller", map[string]interface{}{"type": callerType, "toolId": "pruned-source"}, "cacheControl", ephemeral)
			msgs := []types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "lookup-call", ToolName: "lookup", Arguments: map[string]interface{}{"ticker": "AAPL"}, ProviderOptions: opts},
				}},
				{Role: types.RoleTool, Content: []types.ContentPart{
					types.ToolResultContent{ToolCallID: "lookup-call", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"price": 185.42}}},
				}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "The price is $185.42."}}},
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Now look up MSFT."}}},
			}
			before, _ := json.Marshal(msgs)
			res := tsAnthropicConvert(t, msgs, prompt.AnthropicPromptOptions{SendReasoning: boolPtr(false)})
			assertJSONEqual(t, "messages", res.Messages, `[
				{"role":"assistant","content":[{"type":"tool_use","id":"lookup-call","name":"lookup","input":{"ticker":"AAPL"},"cache_control":{"type":"ephemeral"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"lookup-call","content":"{\"price\":185.42}"}]},
				{"role":"assistant","content":[{"type":"text","text":"The price is $185.42."}]},
				{"role":"user","content":[{"type":"text","text":"Now look up MSFT."}]}]`)
			want := []string{"Omitted caller metadata for tool lookup-call because source code execution tool pruned-source is missing from the conversation history."}
			if got := tsWarnTexts(res.Warnings); !reflect.DeepEqual(got, want) {
				t.Errorf("warnings = %v, want %v", got, want)
			}
			if after, _ := json.Marshal(msgs); string(after) != string(before) {
				t.Errorf("the input prompt was modified")
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: orphaned programmatic callers > should preserve callers in an active continuation (source present: %s)
func TestTSPortAnthropicPromptPreservesCallersInActiveContinuation(t *testing.T) {
	for _, includeSource := range []bool{false, true} {
		name := map[bool]string{false: "false", true: "true"}[includeSource]
		t.Run(name, func(t *testing.T) {
			var assistant []types.ContentPart
			if includeSource {
				assistant = append(assistant, types.ToolCallContent{ToolCallID: "source-call", ToolName: "code_execution", ProviderExecuted: true,
					Arguments: map[string]interface{}{"type": "programmatic-tool-call", "code": "await lookup({})"}})
			}
			assistant = append(assistant, types.ToolCallContent{ToolCallID: "lookup-call", ToolName: "lookup", Arguments: map[string]interface{}{},
				ProviderOptions: tsCaller("code_execution_20260120", "source-call")})
			res := tsAnthropicConvert(t, []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Look up AAPL."}}},
				{Role: types.RoleAssistant, Content: assistant},
				{Role: types.RoleTool, Content: []types.ContentPart{
					types.ToolResultContent{ToolCallID: "lookup-call", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "185.42"}},
				}},
			}, prompt.AnthropicPromptOptions{SendReasoning: boolPtr(false)})
			content, _ := res.Messages[1]["content"].([]map[string]interface{})
			if len(content) == 0 {
				t.Fatalf("assistant content = %v", res.Messages[1]["content"])
			}
			last := content[len(content)-1]
			if last["type"] != "tool_use" || !jsonEqual(t, last["caller"], map[string]interface{}{"type": "code_execution_20260120", "tool_id": "source-call"}) {
				t.Errorf("last block = %v, want a tool_use keeping its caller", last)
			}
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %v, want none", tsWarnTexts(res.Warnings))
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: orphaned programmatic callers > should resolve historical sources from emitted code execution blocks: $toolName
func TestTSPortAnthropicPromptResolvesHistoricalSources(t *testing.T) {
	cases := []struct {
		toolName         string
		providerExecuted bool
		keepsCaller      bool
	}{
		{"run_code", true, true}, {"code_execution", false, false}, {"web_search", true, false}, {"unsupported", true, false},
	}
	for _, c := range cases {
		t.Run(c.toolName, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "source-call", ToolName: c.toolName, ProviderExecuted: c.providerExecuted,
						Arguments:       map[string]interface{}{"type": "programmatic-tool-call", "code": "await lookup({})"},
						ProviderOptions: anthropicOpt("caller", map[string]interface{}{"type": "direct"})},
				}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "lookup-call", ToolName: "lookup", Arguments: map[string]interface{}{},
						ProviderOptions: tsCaller("code_execution_20260120", "source-call")},
				}},
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue."}}},
			}, prompt.AnthropicPromptOptions{
				SendReasoning: boolPtr(false),
				// TS createToolNameMapping: provider tool anthropic.code_execution_20260120 named run_code.
				ToProviderToolName: func(name string) string {
					if name == "run_code" {
						return "code_execution"
					}
					return name
				},
			})
			content, _ := res.Messages[0]["content"].([]map[string]interface{})
			var lookup, source map[string]interface{}
			for _, part := range content {
				switch part["id"] {
				case "lookup-call":
					lookup = part
				case "source-call":
					source = part
				}
			}
			if lookup == nil || lookup["type"] != "tool_use" {
				t.Fatalf("lookup block = %v in %v", lookup, content)
			}
			missing := "Omitted caller metadata for tool lookup-call because source code execution tool source-call is missing from the conversation history."
			if c.keepsCaller {
				if !jsonEqual(t, lookup["caller"], map[string]interface{}{"type": "code_execution_20260120", "tool_id": "source-call"}) {
					t.Errorf("caller = %v", lookup["caller"])
				}
				if len(res.Warnings) != 0 {
					t.Errorf("warnings = %v", tsWarnTexts(res.Warnings))
				}
			} else {
				if _, has := lookup["caller"]; has {
					t.Errorf("caller kept: %v", lookup["caller"])
				}
				found := false
				for _, w := range tsWarnTexts(res.Warnings) {
					found = found || w == missing
				}
				if !found {
					t.Errorf("warnings = %v, want %q", tsWarnTexts(res.Warnings), missing)
				}
			}
			if c.toolName != "unsupported" {
				if source == nil || !jsonEqual(t, source["caller"], map[string]interface{}{"type": "direct"}) {
					t.Errorf("source block = %v, want caller direct", source)
				}
			}
		})
	}
}

func tsSystem(text string, po map[string]interface{}) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: text}}, ProviderOptions: po}
}

func tsUserHi() types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: system messages > effort-only system messages > should preserve initial effort messages $name
func TestTSPortAnthropicPromptPreservesInitialEffortMessages(t *testing.T) {
	low := func() types.Message { return tsSystem("", anthropicOpt("effort", "low")) }
	high := func() types.Message { return tsSystem("", anthropicOpt("effort", "high")) }
	instruction := func() types.Message { return tsSystem("initial", nil) }
	initialText := `[{"type":"text","text":"initial"}]`
	cases := []struct {
		name    string
		initial []types.Message
		system  string
		efforts []string
	}{
		{"alone", []types.Message{low()}, ``, []string{"low"}},
		{"after initial instructions", []types.Message{instruction(), low()}, initialText, []string{"low"}},
		{"before initial instructions", []types.Message{low(), instruction()}, initialText, []string{"low"}},
		{"consecutively", []types.Message{low(), high()}, ``, []string{"low", "high"}},
		{"around initial instructions", []types.Message{low(), instruction(), high()}, initialText, []string{"low", "high"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := tsAnthropicConvert(t, append(c.initial, tsUserHi()), prompt.AnthropicPromptOptions{})
			if c.system == "" {
				if len(res.System) != 0 {
					t.Errorf("system = %v, want none", res.System)
				}
			} else {
				assertJSONEqual(t, "system", res.System, c.system)
			}
			want := ""
			for _, e := range c.efforts {
				want += `{"role":"system","content":[],"output_config":{"effort":"` + e + `"}},`
			}
			want += `{"role":"user","content":[{"type":"text","text":"hi"}]}`
			assertJSONEqual(t, "messages", res.Messages, "["+want+"]")
			if !reflect.DeepEqual(res.Betas, []string{"mid-conversation-output-config-2026-07-01"}) {
				t.Errorf("betas = %v", res.Betas)
			}
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %v", tsWarnTexts(res.Warnings))
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: system messages > effort-only system messages > should warn and ignore unsupported initial system options: $options
func TestTSPortAnthropicPromptWarnsOnUnsupportedInitialSystemOptions(t *testing.T) {
	cases := []struct {
		name, content string
		options       map[string]interface{}
	}{
		{`{"effort":"low"}`, "initial", map[string]interface{}{"effort": "low"}},
		{`{"clearAt":"next_user_message"}`, "", map[string]interface{}{"clearAt": "next_user_message"}},
		{`{"clearAt":"next_user_message","effort":"low"}`, "", map[string]interface{}{"clearAt": "next_user_message", "effort": "low"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := tsAnthropicConvert(t, []types.Message{
				tsSystem(c.content, map[string]interface{}{"anthropic": c.options}), tsUserHi(),
			}, prompt.AnthropicPromptOptions{})
			assertJSONEqual(t, "messages", res.Messages, `[{"role":"user","content":[{"type":"text","text":"hi"}]}]`)
			if len(res.Betas) != 0 {
				t.Errorf("betas = %v, want none", res.Betas)
			}
			if got := res.Warnings; len(got) != 1 || got[0].Type != "other" || !strings.Contains(tsWarnTexts(got)[0], "These options have been ignored.") {
				t.Errorf("warnings = %+v, want one 'other' warning containing 'These options have been ignored.'", got)
			}
		})
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: system messages > should not emit an empty text block for a system message that only carries tool changes
func TestTSPortAnthropicPromptNoEmptyTextForToolChangesOnlySystemMessage(t *testing.T) {
	res := tsAnthropicConvert(t, []types.Message{
		tsSystem("initial", nil), tsUserHi(),
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "hello"}}},
		tsSystem("", anthropicOpt("toolChanges", []interface{}{map[string]interface{}{"type": "tool_removal", "toolName": "get_weather"}})),
	}, prompt.AnthropicPromptOptions{})
	found := false
	for _, m := range res.Messages {
		b, _ := json.Marshal(m)
		if string(b) == `{"content":[{"tool":{"name":"get_weather","type":"tool_reference"},"type":"tool_removal"}],"role":"system"}` {
			found = true
		}
	}
	if !found {
		b, _ := json.Marshal(res.Messages)
		t.Errorf("no system message carrying only the tool_removal in %s", b)
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: assistant messages > should convert $toolName $output.type error results
func TestTSPortAnthropicPromptToolSearchErrorResults(t *testing.T) {
	errText := `{"type":"tool_search_tool_result_error","errorCode":"invalid_tool_input"}`
	errJSON := map[string]interface{}{"type": "tool_search_tool_result_error", "errorCode": "invalid_tool_input"}
	cases := []struct {
		toolName string
		output   types.ToolResultOutput
	}{
		{"tool_search_tool_regex", types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: errText}},
		{"tool_search_tool_regex", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: errJSON}},
		{"tool_search_tool_bm25", types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: errText}},
		{"tool_search_tool_bm25", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: errJSON}},
	}
	for _, c := range cases {
		t.Run(c.toolName+" "+string(c.output.Type), func(t *testing.T) {
			id := "srvtoolu_" + c.toolName
			input := map[string]interface{}{"query": "weather"}
			if c.toolName == "tool_search_tool_regex" {
				input = map[string]interface{}{"pattern": "["}
			}
			out := c.output
			res := tsAnthropicConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: id, ToolName: c.toolName, ProviderExecuted: true, Arguments: input},
				types.ToolResultContent{ToolCallID: id, ToolName: c.toolName, Output: &out},
			}}}, prompt.AnthropicPromptOptions{SendReasoning: boolPtr(false)})
			content, _ := res.Messages[0]["content"].([]map[string]interface{})
			if len(content) != 2 {
				t.Fatalf("content = %v", res.Messages[0]["content"])
			}
			want := map[string]interface{}{
				"content":     map[string]interface{}{"error_code": "invalid_tool_input", "type": "tool_search_tool_result_error"},
				"tool_use_id": id,
				"type":        "tool_search_tool_result",
			}
			if !jsonEqual(t, content[1], want) {
				b, _ := json.Marshal(content[1])
				t.Errorf("block = %s", b)
			}
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %v", tsWarnTexts(res.Warnings))
			}
		})
	}
}

func tsServerCall(id, name string, input map[string]interface{}) types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: id, ToolName: name, ProviderExecuted: true, Arguments: input}
}

func tsJSONResult(id, name string, value interface{}) types.ToolResultContent {
	return types.ToolResultContent{ToolCallID: id, ToolName: name, Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: value}}
}

// tsCodeExecutionConvert is the shared code_execution 20250825 / 20260120 case.
func tsCodeExecutionConvert(t *testing.T) {
	t.Helper()
	res := tsAnthropicConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		tsServerCall("srvtoolu_01Hq9rR6fZwwDGHkTYRafn7k", "code_execution", map[string]interface{}{
			"type": "text_editor_code_execution", "command": "create", "path": "/tmp/fibonacci.py", "file_text": "def.."}),
		tsJSONResult("srvtoolu_01Hq9rR6fZwwDGHkTYRafn7k", "code_execution", map[string]interface{}{
			"type": "text_editor_code_execution_create_result", "is_file_update": false}),
		tsServerCall("srvtoolu_0193G3ttnkiTfZASwHQSKc2V", "code_execution", map[string]interface{}{
			"type": "bash_code_execution", "command": "python /tmp/fibonacci.py"}),
		tsJSONResult("srvtoolu_0193G3ttnkiTfZASwHQSKc2V", "code_execution", map[string]interface{}{
			"type": "bash_code_execution_result", "content": []interface{}{}, "stdout": "The 10th Fibonacci number is: 34\n", "stderr": "", "return_code": 0}),
	}}}, prompt.AnthropicPromptOptions{SendReasoning: boolPtr(false)})
	assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[
		{"type":"server_tool_use","id":"srvtoolu_01Hq9rR6fZwwDGHkTYRafn7k","name":"text_editor_code_execution","input":{"command":"create","file_text":"def..","path":"/tmp/fibonacci.py"}},
		{"type":"text_editor_code_execution_tool_result","tool_use_id":"srvtoolu_01Hq9rR6fZwwDGHkTYRafn7k","content":{"is_file_update":false,"type":"text_editor_code_execution_create_result"}},
		{"type":"server_tool_use","id":"srvtoolu_0193G3ttnkiTfZASwHQSKc2V","name":"bash_code_execution","input":{"command":"python /tmp/fibonacci.py"}},
		{"type":"bash_code_execution_tool_result","tool_use_id":"srvtoolu_0193G3ttnkiTfZASwHQSKc2V","content":{"content":[],"return_code":0,"stderr":"","stdout":"The 10th Fibonacci number is: 34\n","type":"bash_code_execution_result"}}]}]`)
	if res.System != nil || len(res.Betas) != 0 || len(res.Warnings) != 0 {
		t.Errorf("system = %v, betas = %v, warnings = %v, want none", res.System, res.Betas, tsWarnTexts(res.Warnings))
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: assistant messages > code_execution 20250522 > should convert anthropic code_execution tool call and result parts
func TestTSPortAnthropicPromptCodeExecution20250522(t *testing.T) {
	res := tsAnthropicConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		tsServerCall("srvtoolu_01XyZ1234567890", "code_execution", map[string]interface{}{"code": `print("Hello, world!")`}),
		tsJSONResult("srvtoolu_01XyZ1234567890", "code_execution", map[string]interface{}{
			"type": "code_execution_result", "stdout": "Hello, world!", "stderr": "", "return_code": 0}),
	}}}, prompt.AnthropicPromptOptions{SendReasoning: boolPtr(false)})
	assertJSONEqual(t, "messages", res.Messages, `[{"role":"assistant","content":[
		{"type":"server_tool_use","id":"srvtoolu_01XyZ1234567890","name":"code_execution","input":{"code":"print(\"Hello, world!\")"}},
		{"type":"code_execution_tool_result","tool_use_id":"srvtoolu_01XyZ1234567890","content":{"content":[],"return_code":0,"stderr":"","stdout":"Hello, world!","type":"code_execution_result"}}]}]`)
	if res.System != nil || len(res.Betas) != 0 || len(res.Warnings) != 0 {
		t.Errorf("system = %v, betas = %v, warnings = %v, want none", res.System, res.Betas, tsWarnTexts(res.Warnings))
	}
}

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: assistant messages > code_execution 20250825 > should convert anthropic code_execution tool call and result parts
func TestTSPortAnthropicPromptCodeExecution20250825(t *testing.T) { tsCodeExecutionConvert(t) }

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: assistant messages > code_execution 20260120 > should convert anthropic code_execution tool call and result parts
func TestTSPortAnthropicPromptCodeExecution20260120(t *testing.T) { tsCodeExecutionConvert(t) }

// TS: packages/anthropic/src/convert-to-anthropic-prompt.test.ts :: toolsets > should retain malformed toolset calls and their existing error results: %j
func TestTSPortAnthropicPromptRetainsMalformedToolsetCalls(t *testing.T) {
	cases := []struct {
		name     string
		call     types.ToolCallContent
		toolName string
		input    string
	}{
		{`{"input":{"coordinate":[1,2]},"toolName":"computer"}`, types.ToolCallContent{Arguments: map[string]interface{}{"coordinate": []interface{}{1, 2}}}, "computer", `{"coordinate":[1,2]}`},
		{`{"input":{"action":null,"coordinate":[1,2]},"toolName":"computer"}`, types.ToolCallContent{Arguments: map[string]interface{}{"action": nil, "coordinate": []interface{}{1, 2}}}, "computer", `{"action":null,"coordinate":[1,2]}`},
		{`{"input":"invalid JSON","toolName":"computer"}`, types.ToolCallContent{Input: "invalid JSON"}, "computer", `{"rawInvalidInput":"invalid JSON"}`},
		{`{"input":{"action":null},"toolName":"desktop"}`, types.ToolCallContent{Arguments: map[string]interface{}{"action": nil}}, "desktop", `{"action":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			call := c.call
			call.ToolCallID, call.ToolName = "toolu_bad", c.toolName
			res := tsAnthropicConvert(t, []types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{call}},
				{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
					ToolCallID: "toolu_bad", ToolName: c.toolName,
					Output: &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "Invalid input for tool computer"},
				}}},
			}, prompt.AnthropicPromptOptions{
				// TS toolsetToolNameMapping: the provider tool computer_toolset_20260801 named computer.
				ToProviderToolName: func(name string) string { return name },
				ToolsetNames:       map[string]string{c.toolName: "computer"},
			})
			assertJSONEqual(t, "messages", res.Messages, `[
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_bad","name":"computer","toolset_name":"computer","input":`+c.input+`}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bad","toolset_name":"computer","content":"Invalid input for tool computer","is_error":true}]}]`)
			want := []string{"toolset tool call for tool " + c.toolName + " is missing the action"}
			if got := tsWarnTexts(res.Warnings); !reflect.DeepEqual(got, want) {
				t.Errorf("warnings = %v, want %v", got, want)
			}
		})
	}
}
