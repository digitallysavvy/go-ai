package prompt

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// coverage2UnknownBlock is a tool-result content block of a kind the Anthropic
// converter does not know (TS: the `default` of the content switch).
type coverage2UnknownBlock struct{}

func (coverage2UnknownBlock) ToolResultContentType() string { return "mystery" }

func coverage2ContentResult(id string, blocks ...types.ToolResultContentBlock) types.Message {
	return coverage2Tool(types.ToolResultContent{
		ToolCallID: id,
		ToolName:   "lookup",
		Output:     &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: blocks},
	})
}

func TestCoverage2AnthropicToolResultOutputs(t *testing.T) {
	png := coverage2PNG(t)
	cc := anthropicOpt("cacheControl", ephemeral)
	ccJSON := `{"type":"ephemeral"}`
	jsonOutput := &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"ok": true}}

	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "legacy result holding a ToolResultOutput value",
			messages: []types.Message{coverage2Tool(
				types.ToolResultContent{ToolCallID: "a", ToolName: "t", Result: *jsonOutput},
				types.ToolResultContent{ToolCallID: "b", ToolName: "t", Result: jsonOutput},
				types.ToolResultContent{ToolCallID: "c", ToolName: "t", Result: (*types.ToolResultOutput)(nil)},
			)},
			wantMessages: `[{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"a","content":"{\"ok\":true}"},
				{"type":"tool_result","tool_use_id":"b","content":"{\"ok\":true}"},
				{"type":"tool_result","tool_use_id":"c","content":"null"}]}]`,
		},
		{
			name: "output without a type is json",
			messages: []types.Message{coverage2Tool(
				types.ToolResultContent{ToolCallID: "a", ToolName: "t", Output: &types.ToolResultOutput{Value: []interface{}{1, "two"}}},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"[1,\"two\"]"}]}]`,
		},
		{
			name: "execution denied uses the reason, even an empty one, else the default text",
			messages: []types.Message{coverage2Tool(
				types.ToolResultContent{ToolCallID: "a", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "Not allowed"}},
				types.ToolResultContent{ToolCallID: "b", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, ReasonSet: true}},
				types.ToolResultContent{ToolCallID: "c", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}},
			)},
			wantMessages: `[{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"a","content":"Not allowed"},
				{"type":"tool_result","tool_use_id":"b","content":""},
				{"type":"tool_result","tool_use_id":"c","content":"Tool call execution denied."}]}]`,
		},
		{
			name: "content output takes the cache control of its first block with provider options",
			messages: []types.Message{coverage2ContentResult("a",
				types.TextContentBlock{Text: "plain"},
				types.ImageContentBlock{Data: png, MediaType: "image", ProviderOptions: cc},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[
				{"type":"text","text":"plain"},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + r86genPNGBase64 + `"}}],"cache_control":` + ccJSON + `}]}]`,
		},
		{
			name: "pointer blocks are converted and their options read, nil pointers skipped",
			messages: []types.Message{coverage2ContentResult("a",
				(*types.TextContentBlock)(nil),
				(*types.ImageContentBlock)(nil),
				(*types.FileContentBlock)(nil),
				(*types.CustomContentBlock)(nil),
				&types.TextContentBlock{Text: "t"},
				&types.ImageContentBlock{Data: png, MediaType: "image/png"},
				&types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.pdf"}, MediaType: "application/pdf", ProviderOptions: cc},
				&types.CustomContentBlock{ProviderOptions: anthropicOpt("type", "tool-reference", "toolName", "calc")},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[
				{"type":"text","text":"t"},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + r86genPNGBase64 + `"}},
				{"type":"document","source":{"type":"url","url":"https://example.com/a.pdf"}},
				{"type":"tool_reference","tool_name":"calc"}],"cache_control":` + ccJSON + `}]}]`,
		},
		{
			name: "pointer image and file blocks and a custom block carry the cache control",
			messages: []types.Message{
				coverage2ContentResult("i", &types.ImageContentBlock{Data: png, MediaType: "image/png", ProviderOptions: cc}),
				coverage2ContentResult("c", &types.CustomContentBlock{ProviderOptions: map[string]interface{}{
					"anthropic": map[string]interface{}{"type": "tool-reference", "toolName": "calc", "cacheControl": ephemeral},
				}}),
				coverage2ContentResult("t", &types.TextContentBlock{Text: "t", ProviderOptions: cc}),
			},
			wantMessages: `[{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"i","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + r86genPNGBase64 + `"}}],"cache_control":` + ccJSON + `},
				{"type":"tool_result","tool_use_id":"c","content":[{"type":"tool_reference","tool_name":"calc"}],"cache_control":` + ccJSON + `},
				{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"t"}],"cache_control":` + ccJSON + `}]}]`,
		},
		{
			name: "unknown and custom blocks are dropped with warnings",
			messages: []types.Message{coverage2ContentResult("a",
				coverage2UnknownBlock{},
				types.CustomContentBlock{ProviderOptions: anthropicOpt("type", "other")},
				types.TextContentBlock{Text: "kept"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"kept"}]}]}]`,
			wantWarnings: []string{"unsupported tool content part type: mystery", "unsupported custom tool content part"},
		},
		{
			name: "file blocks by url, data and unsupported kinds",
			messages: []types.Message{coverage2ContentResult("a",
				types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"},
				types.FileContentBlock{Data: []byte("plain"), MediaType: "text/plain"},
				types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeText, Text: "inline"}, MediaType: "text/plain"},
				types.FileContentBlock{Data: []byte("%PDF-1.4"), MediaType: "application/pdf"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[
				{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}},
				{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQ="}}]}]}]`,
			wantBetas:    []string{AnthropicBetaPDFs},
			wantWarnings: []string{"unsupported tool content part type: file with media type: text/plain", "unsupported tool content part type: file with data type: text"},
		},
		{
			name: "image block bytes that cannot be typed",
			messages: []types.Message{coverage2ContentResult("a",
				types.ImageContentBlock{Data: []byte("not an image"), MediaType: "image"},
			)},
			wantErr: `'file of media type "image" must specify subtype since it could not be auto-detected' functionality not supported.`,
		},
		{
			name: "image file block bytes that cannot be typed",
			messages: []types.Message{coverage2ContentResult("a",
				types.FileContentBlock{Data: []byte("not an image"), MediaType: "image"},
			)},
			wantErr: `'file of media type "image" must specify subtype since it could not be auto-detected' functionality not supported.`,
		},
		{
			name: "non-image file block bytes that cannot be typed",
			messages: []types.Message{coverage2ContentResult("a",
				types.FileContentBlock{Data: []byte("not typed"), MediaType: "application"},
			)},
			wantErr: `'file of media type "application" must specify subtype since it could not be auto-detected' functionality not supported.`,
		},
		{
			name: "file block with an invalid data URL",
			messages: []types.Message{coverage2ContentResult("a",
				types.FileContentBlock{URL: "data:text/plain;base64,@@@", MediaType: "text/plain"},
			)},
			wantErr: `invalid inline data URL "data:text/plain;base64,@@@": Invalid character`,
		},
	})
}

func TestCoverage2AnthropicToolChangeCacheControlOnReference(t *testing.T) {
	cc := map[string]interface{}{"cacheControl": ephemeral, "toolChanges": []interface{}{
		map[string]interface{}{"type": "tool_addition", "toolName": "calc"},
	}}
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name:     "last change by reference takes the message cache control",
		messages: coverage2MidSystem("", map[string]interface{}{"anthropic": cc}),
		wantMessages: `[` + coverage2MidPrefix + `,
			{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_reference","name":"calc"},"cache_control":{"type":"ephemeral"}}]},
			` + coverage2MidSuffix + `]`,
		wantSystem: `[{"type":"text","text":"initial"}]`,
		wantBetas:  []string{AnthropicBetaMidConversationSystem, AnthropicBetaMidConversationToolChanges},
	}})
}

// TS evaluates the cache control of every assistant part before the switch, so
// a part that is not sent back (or whose block carries none) still uses one of
// the 4 breakpoints. Five cache controls in one message therefore leave the
// last text block without one and warn once, whatever the first part's type.
func TestCoverage2AnthropicAssistantPartsUseBreakpoints(t *testing.T) {
	cc := anthropicOpt("cacheControl", ephemeral)
	text := func(s string) types.ContentPart { return types.TextContent{Text: s, ProviderOptions: cc} }
	for name, first := range map[string]types.ContentPart{
		"text pointer":           &types.TextContent{Text: "first", ProviderOptions: cc},
		"reasoning value":        types.ReasoningContent{Text: "r", Signature: "sig", ProviderOptions: cc},
		"reasoning pointer":      &types.ReasoningContent{Text: "r", Signature: "sig", ProviderOptions: cc},
		"tool call pointer":      &types.ToolCallContent{ToolCallID: "c1", ToolName: "lookup", Arguments: map[string]interface{}{}, ProviderOptions: cc},
		"tool result pointer":    &types.ToolResultContent{ToolCallID: "c1", ToolName: "mystery_tool", ProviderOptions: cc, Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: 1}},
		"custom pointer":         &types.CustomContent{Kind: "anthropic.message_start", ProviderOptions: cc},
		"custom value":           types.CustomContent{Kind: "anthropic.message_start", ProviderOptions: cc},
		"file value":             types.FileContent{Data: []byte("x"), MediaType: "text/plain", ProviderOptions: cc},
		"file pointer":           &types.FileContent{Data: []byte("x"), MediaType: "text/plain", ProviderOptions: cc},
		"image value":            types.ImageContent{Image: []byte("x"), MimeType: "image/png", ProviderOptions: cc},
		"image pointer":          &types.ImageContent{Image: []byte("x"), MimeType: "image/png", ProviderOptions: cc},
		"generated file value":   types.GeneratedFileContent{Data: []byte("x"), MediaType: "image/png", ProviderOptions: cc},
		"generated file pointer": &types.GeneratedFileContent{Data: []byte("x"), MediaType: "image/png", ProviderOptions: cc},
		"reasoning file value":   types.ReasoningFileContent{Data: []byte("x"), MediaType: "image/png", ProviderOptions: cc},
		"reasoning file pointer": &types.ReasoningFileContent{Data: []byte("x"), MediaType: "image/png", ProviderOptions: cc},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ConvertToAnthropicPrompt([]types.Message{
				userText("go"),
				coverage2Assistant(first, text("a"), text("b"), text("c"), text("d")),
			}, AnthropicPromptOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var limit []types.Warning
			for _, w := range got.Warnings {
				if w.Feature == "cacheControl breakpoint limit" {
					limit = append(limit, w)
				}
			}
			if len(limit) != 1 || limit[0].Feature != "cacheControl breakpoint limit" ||
				limit[0].Details != "Maximum 4 cache breakpoints exceeded (found 5). This breakpoint will be ignored." {
				t.Fatalf("cache warnings = %#v, want the single breakpoint-limit warning", limit)
			}
			var texts []map[string]interface{}
			for _, block := range got.Messages[1]["content"].([]map[string]interface{}) {
				if block["type"] == "text" && block["text"] != "first" {
					texts = append(texts, block)
				}
			}
			if len(texts) != 4 {
				t.Fatalf("text blocks = %#v, want a, b, c, d", texts)
			}
			if last := texts[3]; last["text"] != "d" || last["cache_control"] != nil {
				t.Fatalf("last block = %#v, want text d without cache_control", last)
			}
			if prev := texts[2]; prev["text"] != "c" || prev["cache_control"] == nil {
				t.Fatalf("block before the last = %#v, want text c with cache_control", prev)
			}
		})
	}
}

func TestCoverage2AnthropicAssistantPointerParts(t *testing.T) {
	var nilText *types.TextContent
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "pointer parts are converted, empty and nil text dropped, legacy calls deduplicated",
			messages: []types.Message{
				userText("go"),
				{
					Role: types.RoleAssistant,
					Content: []types.ContentPart{
						nilText,
						&types.TextContent{Text: ""},
						&types.TextContent{Text: "answer"},
						&types.ReasoningContent{Text: "thinking", Signature: "sig-1"},
						&types.ToolCallContent{ToolCallID: "call-a", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"}},
						&types.ToolResultContent{ToolCallID: "srv-1", ToolName: "web_search", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: []interface{}{}}},
					},
					ToolCalls: []types.ToolCall{
						{ID: "call-a", ToolName: "lookup", Arguments: map[string]interface{}{"q": "dup"}},
						{ID: "call-b", ToolName: "other", Arguments: map[string]interface{}{"n": 1}},
					},
				},
			},
			wantMessages: `[
				{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[
					{"type":"text","text":"answer"},
					{"type":"thinking","thinking":"thinking","signature":"sig-1"},
					{"type":"web_search_tool_result","tool_use_id":"srv-1","content":[]},
					{"type":"tool_use","id":"call-a","name":"lookup","input":{"q":"x"}},
					{"type":"tool_use","id":"call-b","name":"other","input":{"n":1}}]}]`,
		},
		{
			name: "invalid reasoning options through a pointer",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(&types.ReasoningContent{Text: "t", ProviderOptions: map[string]interface{}{"anthropic": "oops"}}),
			},
			wantErr: "invalid anthropic provider options",
		},
		{
			name: "provider tool result errors stop the conversion through a pointer",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(&types.ToolResultContent{ToolCallID: "s", ToolName: "web_search", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"url": "x"}}}),
			},
			wantErr: `Type validation failed: Value: {"url":"x"}.
Error message: [
  {
    "expected": "array",
    "code": "invalid_type",
    "path": [],
    "message": "Invalid input: expected array, received object"
  }
]`,
		},
	})
}

func TestCoverage2AnthropicProviderExecutedCalls(t *testing.T) {
	serverNameMissing := anthropicOpt("type", "mcp-tool-use")
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "mcp tool use without a server name",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolCallContent{ToolCallID: "mcp-1", ToolName: "mcp_tool", ProviderExecuted: true, Arguments: map[string]interface{}{}, ProviderOptions: serverNameMissing}),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]}]`,
			wantWarnings: []string{"mcp tool use server name is required and must be a string"},
		},
		{
			name: "mcp result for a call without a server name must be json",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(
					types.ToolCallContent{ToolCallID: "mcp-1", ToolName: "mcp_tool", ProviderExecuted: true, Arguments: map[string]interface{}{}, ProviderOptions: serverNameMissing},
					types.ToolResultContent{ToolCallID: "mcp-1", ToolName: "mcp_tool", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "plain"}},
				),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]}]`,
			wantWarnings: []string{
				"mcp tool use server name is required and must be a string",
				"provider executed tool result output type text for tool mcp_tool is not supported",
			},
		},
		{
			name: "mcp result of the code execution tool is sent and then reported as unsupported",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(
					types.ToolCallContent{ToolCallID: "mcp-2", ToolName: "code_execution", ProviderExecuted: true, Arguments: map[string]interface{}{"a": 1}, ProviderOptions: anthropicOpt("type", "mcp-tool-use", "serverName", "srv")},
					types.ToolResultContent{ToolCallID: "mcp-2", ToolName: "code_execution", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: "done"}},
				),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[
					{"type":"mcp_tool_use","id":"mcp-2","name":"code_execution","input":{"a":1},"server_name":"srv"},
					{"type":"mcp_tool_result","tool_use_id":"mcp-2","is_error":false,"content":"done"}]}]`,
			wantWarnings: []string{"provider executed tool result for tool code_execution is not supported"},
		},
		{
			name: "provider executed call of an unknown tool",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolCallContent{ToolCallID: "x-1", ToolName: "mystery_tool", ProviderExecuted: true, Arguments: map[string]interface{}{}}),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]}]`,
			wantWarnings: []string{"provider executed tool call for tool mystery_tool is not supported"},
		},
		{
			name: "web search call without input sends an empty object",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolCallContent{ToolCallID: "ws-1", ToolName: "web_search", ProviderExecuted: true}),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"server_tool_use","id":"ws-1","name":"web_search","input":{}}]}]`,
		},
		{
			name: "toolset call keeps its caller",
			opts: AnthropicPromptOptions{ToolsetNames: map[string]string{"computer": "computer"}},
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolCallContent{
					ToolCallID: "tc-1", ToolName: "computer", Arguments: map[string]interface{}{"action": "screenshot"},
					ProviderOptions: anthropicOpt("caller", map[string]interface{}{"type": "direct"}),
				}),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"tool_use","id":"tc-1","name":"screenshot","toolset_name":"computer","input":{"action":"screenshot"},"caller":{"type":"direct"}}]}]`,
		},
		{
			name: "caller and cache control of a tool call from invalid provider metadata are ignored",
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolCallContent{
					ToolCallID: "tc-2", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"},
					ProviderMetadata: json.RawMessage(`{"anthropic": not json`),
				}),
			},
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"tool_use","id":"tc-2","name":"lookup","input":{"q":"x"}}]}]`,
		},
	})
}

func TestCoverage2AnthropicToolCallInputs(t *testing.T) {
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name: "tool call inputs that are not objects",
		messages: []types.Message{
			userText("go"),
			coverage2Assistant(
				types.ToolCallContent{ToolCallID: "none", ToolName: "t"},
				types.ToolCallContent{ToolCallID: "number", ToolName: "t", Input: `5`},
				types.ToolCallContent{ToolCallID: "text", ToolName: "t", Input: `not json`},
				types.ToolCallContent{ToolCallID: "json-string", ToolName: "t", Input: `"{\"a\":1,\"b\":2}"`},
				types.ToolCallContent{ToolCallID: "proto", ToolName: "t", Input: `"{\"__proto__\":{\"x\":1}}"`},
				types.ToolCallContent{ToolCallID: "ctor", ToolName: "t", Input: `"{\"constructor\":{\"prototype\":{}}}"`},
			),
		},
		wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
			{"role":"assistant","content":[
				{"type":"tool_use","id":"none","name":"t","input":{}},
				{"type":"tool_use","id":"number","name":"t","input":{"rawInvalidInput":5}},
				{"type":"tool_use","id":"text","name":"t","input":{"rawInvalidInput":"not json"}},
				{"type":"tool_use","id":"json-string","name":"t","input":{"a":1,"b":2}},
				{"type":"tool_use","id":"proto","name":"t","input":{"rawInvalidInput":"{\"__proto__\":{\"x\":1}}"}},
				{"type":"tool_use","id":"ctor","name":"t","input":{"rawInvalidInput":"{\"constructor\":{\"prototype\":{}}}"}}]}]`,
	}})
}

// TS secureJsonParse: JSON.parse that throws on a "__proto__" key or a
// "constructor" with a "prototype" member, at any depth.
func TestCoverage2SecureJSONParse(t *testing.T) {
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{`{"a":[1,{"b":null}]}`, true},
		{`{"constructor":"text"}`, true},
		{`{"constructor":{"other":1}}`, true},
		{`{"__proto__":1}`, false},
		{`[{"deep":{"__proto__":{}}}]`, false},
		{`{"constructor":{"prototype":null}}`, false},
		{`{"a":[{"constructor":{"prototype":{}}}]}`, false},
		{`not json`, false},
	} {
		if _, ok := SecureJSONParse(tc.text); ok != tc.ok {
			t.Errorf("SecureJSONParse(%s) ok = %v, want %v", tc.text, ok, tc.ok)
		}
	}
}

func TestCoverage2AnthropicProviderToolResults(t *testing.T) {
	text := &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "plain"}
	asJSON := func(v interface{}) *types.ToolResultOutput {
		return &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: v}
	}
	result := func(tool string, output *types.ToolResultOutput) types.Message {
		return coverage2Assistant(types.ToolResultContent{ToolCallID: "srv-1", ToolName: tool, Output: output})
	}
	history := func(m types.Message) []types.Message { return []types.Message{userText("go"), m} }
	onlyUser := `[{"role":"user","content":[{"type":"text","text":"go"}]}]`
	unsupported := func(tool string) []string {
		return []string{"provider executed tool result output type text for tool " + tool + " is not supported"}
	}

	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{name: "web_fetch with a text output", messages: history(result("web_fetch", text)), wantMessages: onlyUser, wantWarnings: unsupported("web_fetch")},
		{name: "web_search with a text output", messages: history(result("web_search", text)), wantMessages: onlyUser, wantWarnings: unsupported("web_search")},
		{name: "tool search with a text output", messages: history(result("tool_search_tool_regex", text)), wantMessages: onlyUser, wantWarnings: unsupported("tool_search_tool_regex")},
		{name: "advisor with a text output", messages: history(result("advisor", text)), wantMessages: onlyUser, wantWarnings: unsupported("advisor")},
		{name: "code execution with a text output", messages: history(result("code_execution", text)), wantMessages: onlyUser, wantWarnings: unsupported("code_execution")},
		{
			name: "mcp result with a text output",
			messages: history(coverage2Assistant(
				types.ToolCallContent{ToolCallID: "srv-1", ToolName: "mcp_tool", ProviderExecuted: true, Arguments: map[string]interface{}{}, ProviderOptions: anthropicOpt("type", "mcp-tool-use", "serverName", "s")},
				types.ToolResultContent{ToolCallID: "srv-1", ToolName: "mcp_tool", Output: text},
			)),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"mcp_tool_use","id":"srv-1","name":"mcp_tool","input":{},"server_name":"s"}]}]`,
			wantWarnings: unsupported("mcp_tool"),
		},
		{
			name: "advisor redacted result with a stop reason",
			messages: history(result("advisor", asJSON(map[string]interface{}{
				"type": "advisor_redacted_result", "encryptedContent": "enc", "stopReason": "end_turn",
			}))),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"advisor_tool_result","tool_use_id":"srv-1","content":{"type":"advisor_redacted_result","encrypted_content":"enc","stop_reason":"end_turn"}}]}]`,
		},
		{
			name: "advisor error result",
			messages: history(result("advisor", &types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{
				"type": "advisor_tool_result_error", "errorCode": "overloaded",
			}})),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"advisor_tool_result","tool_use_id":"srv-1","content":{"type":"advisor_tool_result_error","error_code":"overloaded"}}]}]`,
		},
		{
			name: "code execution 20250522 result with output files",
			messages: history(result("code_execution", asJSON(map[string]interface{}{
				"type": "code_execution_result", "stdout": "42\n", "stderr": "", "return_code": 0,
				"content": []interface{}{map[string]interface{}{"type": "code_execution_output", "file_id": "file_1", "extra": "dropped"}},
			}))),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"code_execution_tool_result","tool_use_id":"srv-1","content":{"type":"code_execution_result","stdout":"42\n","stderr":"","return_code":0,"content":[{"type":"code_execution_output","file_id":"file_1"}]}}]}]`,
		},
		{
			name: "code execution result without output files has an empty list",
			messages: history(result("code_execution", asJSON(map[string]interface{}{
				"type": "code_execution_result", "stdout": "", "stderr": "", "return_code": 1,
			}))),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"code_execution_tool_result","tool_use_id":"srv-1","content":{"type":"code_execution_result","stdout":"","stderr":"","return_code":1,"content":[]}}]}]`,
		},
		{
			name: "bash execution error result",
			messages: history(result("code_execution", asJSON(map[string]interface{}{
				"type": "bash_code_execution_tool_result_error", "error_code": "unavailable", "extra": "dropped",
			}))),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"bash_code_execution_tool_result","tool_use_id":"srv-1","content":{"type":"bash_code_execution_tool_result_error","error_code":"unavailable"}}]}]`,
		},
		{
			name: "code execution result given as a typed value",
			messages: history(result("code_execution", asJSON(struct {
				Type       string `json:"type"`
				Stdout     string `json:"stdout"`
				Stderr     string `json:"stderr"`
				ReturnCode int    `json:"return_code"`
			}{"code_execution_result", "ok", "", 0}))),
			wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
				{"role":"assistant","content":[{"type":"code_execution_tool_result","tool_use_id":"srv-1","content":{"type":"code_execution_result","stdout":"ok","stderr":"","return_code":0,"content":[]}}]}]`,
		},
		{
			name:         "code execution value without a type",
			messages:     history(result("code_execution", asJSON(map[string]interface{}{"stdout": "x"}))),
			wantMessages: onlyUser,
			wantWarnings: []string{"provider executed tool result output value is not a valid code execution result for tool code_execution"},
		},
		{
			name:         "code execution value that is not an object",
			messages:     history(result("code_execution", asJSON("just text"))),
			wantMessages: onlyUser,
			wantWarnings: []string{"provider executed tool result output value is not a valid code execution result for tool code_execution"},
		},
		{
			name: "code execution error value that parses to null",
			messages: history(result("code_execution", &types.ToolResultOutput{
				Type: types.ToolResultOutputErrorText, Value: "null",
			})),
			wantErr: "Cannot read properties of null (reading 'type')",
		},
		{
			name: "web fetch error value that parses to null",
			messages: history(result("web_fetch", &types.ToolResultOutput{
				Type: types.ToolResultOutputErrorJSON, Value: "null",
			})),
			wantErr: "Cannot read properties of null (reading 'errorCode')",
		},
	})
}

// A provider tool output that cannot be encoded fails the call before any
// block is built (tool results that hold a func or chan still fail the call).
func TestCoverage2AnthropicProviderToolResultUnencodableValue(t *testing.T) {
	var cases []coverage2AnthropicCase
	for _, tool := range []string{"web_search", "code_execution"} {
		cases = append(cases, coverage2AnthropicCase{
			name: tool,
			messages: []types.Message{
				userText("go"),
				coverage2Assistant(types.ToolResultContent{ToolCallID: "s", ToolName: tool, Output: &types.ToolResultOutput{
					Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"type": "code_execution_result", "bad": make(chan int)},
				}}),
			},
			wantErr: `messages[1]: the tool result output value (json) of tool call "s" (tool "` + tool + `") cannot be encoded as JSON, so it cannot be sent to the model: json: unsupported type: chan int`,
		})
	}
	coverage2RunAnthropic(t, cases)
}

// A programmatic caller whose source code execution call is still in the
// history, and a direct caller, are replayed unchanged (TS 8373a22603
// only drops callers whose source is missing).
func TestCoverage2AnthropicKeepsCallersWithSource(t *testing.T) {
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name: "callers with a source or direct before the last user message",
		messages: []types.Message{
			userText("go"),
			coverage2Assistant(
				types.ToolCallContent{ToolCallID: "ce-1", ToolName: "code_execution", ProviderExecuted: true, Arguments: map[string]interface{}{"code": "await lookup()"},
					ProviderOptions: anthropicOpt("caller", map[string]interface{}{"type": "direct"})},
				types.ToolCallContent{ToolCallID: "lookup-1", ToolName: "lookup", Arguments: map[string]interface{}{"q": "x"},
					ProviderOptions: anthropicOpt("caller", map[string]interface{}{"type": "code_execution_20260120", "toolId": "ce-1"})},
				types.ToolCallContent{ToolCallID: "lookup-2", ToolName: "lookup", Arguments: map[string]interface{}{"q": "y"},
					ProviderOptions: anthropicOpt("caller", map[string]interface{}{"type": "direct"})},
			),
			coverage2Tool(
				types.ToolResultContent{ToolCallID: "lookup-1", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "a"}},
				types.ToolResultContent{ToolCallID: "lookup-2", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "b"}},
			),
			userText("next"),
		},
		wantMessages: `[
			{"role":"user","content":[{"type":"text","text":"go"}]},
			{"role":"assistant","content":[
				{"type":"server_tool_use","id":"ce-1","name":"code_execution","input":{"code":"await lookup()"},"caller":{"type":"direct"}},
				{"type":"tool_use","id":"lookup-1","name":"lookup","input":{"q":"x"},"caller":{"type":"code_execution_20260120","tool_id":"ce-1"}},
				{"type":"tool_use","id":"lookup-2","name":"lookup","input":{"q":"y"},"caller":{"type":"direct"}}]},
			{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"lookup-1","content":"a"},
				{"type":"tool_result","tool_use_id":"lookup-2","content":"b"},
				{"type":"text","text":"next"}]}]`,
	}})
}

// TS getAnthropicCaller: a programmatic caller needs a truthy toolId and an
// unknown caller type sends nothing.
func TestCoverage2AnthropicCallerNeedsToolIDOrDirect(t *testing.T) {
	call := func(id string, caller map[string]interface{}) types.ContentPart {
		return types.ToolCallContent{ToolCallID: id, ToolName: "lookup", Arguments: map[string]interface{}{},
			ProviderOptions: anthropicOpt("caller", caller)}
	}
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name: "callers that send nothing",
		messages: []types.Message{
			userText("go"),
			coverage2Assistant(
				call("no-id", map[string]interface{}{"type": "code_execution_20250825"}),
				call("empty-id", map[string]interface{}{"type": "code_execution_20260120", "toolId": ""}),
				call("unknown", map[string]interface{}{"type": "something_else", "toolId": "x"}),
			),
		},
		wantMessages: `[
			{"role":"user","content":[{"type":"text","text":"go"}]},
			{"role":"assistant","content":[
				{"type":"tool_use","id":"no-id","name":"lookup","input":{}},
				{"type":"tool_use","id":"empty-id","name":"lookup","input":{}},
				{"type":"tool_use","id":"unknown","name":"lookup","input":{}}]}]`,
	}})
}

func TestCoverage2AnthropicAssistantIgnoresUnknownParts(t *testing.T) {
	cc := anthropicOpt("cacheControl", ephemeral)
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name: "approval request part is not sent and uses no breakpoint",
		messages: []types.Message{
			userText("go"),
			coverage2Assistant(
				types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1"},
				types.TextContent{Text: "answer", ProviderOptions: cc},
			),
		},
		wantMessages: `[{"role":"user","content":[{"type":"text","text":"go"}]},
			{"role":"assistant","content":[{"type":"text","text":"answer","cache_control":{"type":"ephemeral"}}]}]`,
	}})
}

func TestCoverage2AnthropicTextOutputOfAnyValue(t *testing.T) {
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name: "text and error-text outputs holding other values are sent as JSON",
		messages: []types.Message{coverage2Tool(
			types.ToolResultContent{ToolCallID: "a", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: 42}},
			types.ToolResultContent{ToolCallID: "b", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: map[string]interface{}{"why": "x"}}},
		)},
		wantMessages: `[{"role":"user","content":[
			{"type":"tool_result","tool_use_id":"a","content":"42"},
			{"type":"tool_result","tool_use_id":"b","content":"{\"why\":\"x\"}","is_error":true}]}]`,
	}})
}
