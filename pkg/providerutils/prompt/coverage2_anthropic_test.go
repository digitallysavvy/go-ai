package prompt

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/atob"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// coverage2AnthropicCase is one ConvertToAnthropicPrompt call and the complete
// wire result (messages, system, betas, warning messages) or the exact error.
type coverage2AnthropicCase struct {
	name         string
	messages     []types.Message
	opts         AnthropicPromptOptions
	wantMessages string
	wantSystem   string // "" means no system
	wantBetas    []string
	wantWarnings []string
	wantErr      string // exact err.Error()
}

func coverage2RunAnthropic(t *testing.T, tests []coverage2AnthropicCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ConvertToAnthropicPrompt(tt.messages, tt.opts)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				if got != nil {
					t.Fatalf("prompt = %#v, want nil with an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ConvertToAnthropicPrompt: %v", err)
			}
			assertJSONEqual(t, "messages", got.Messages, tt.wantMessages)
			if tt.wantSystem == "" {
				if got.System != nil {
					t.Errorf("system = %#v, want nil", got.System)
				}
			} else {
				assertJSONEqual(t, "system", got.System, tt.wantSystem)
			}
			wantBetas := tt.wantBetas
			if wantBetas == nil {
				wantBetas = []string{}
			}
			gotBetas := got.Betas
			if gotBetas == nil {
				gotBetas = []string{}
			}
			if !reflect.DeepEqual(gotBetas, wantBetas) {
				t.Errorf("betas = %v, want %v", gotBetas, wantBetas)
			}
			wantWarnings := tt.wantWarnings
			if wantWarnings == nil {
				wantWarnings = []string{}
			}
			if gotWarnings := warningMessages(got.Warnings); !reflect.DeepEqual(gotWarnings, wantWarnings) {
				t.Errorf("warnings = %q, want %q", gotWarnings, wantWarnings)
			}
		})
	}
}

func coverage2Assistant(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleAssistant, Content: parts}
}

func coverage2User(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleUser, Content: parts}
}

func coverage2Tool(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleTool, Content: parts}
}

func coverage2ToolChanges(changes ...map[string]interface{}) map[string]interface{} {
	list := make([]interface{}, len(changes))
	for i, c := range changes {
		list[i] = c
	}
	return anthropicOpt("toolChanges", list)
}

// coverage2MidSystem builds a conversation whose last system message (after
// the first system, a user and an assistant message) carries providerOptions.
func coverage2MidSystem(text string, providerOptions map[string]interface{}) []types.Message {
	return []types.Message{
		systemText("initial", nil),
		userText("hi"),
		coverage2Assistant(types.TextContent{Text: "hello"}),
		systemText(text, providerOptions),
		userText("go"),
	}
}

const coverage2MidPrefix = `{"role":"user","content":[{"type":"text","text":"hi"}]},
	{"role":"assistant","content":[{"type":"text","text":"hello"}]}`

const coverage2MidSuffix = `{"role":"user","content":[{"type":"text","text":"go"}]}`

func TestCoverage2AnthropicCacheControlValidatorNamespaces(t *testing.T) {
	custom := map[string]interface{}{"type": "ephemeral", "ttl": "1h"}
	anthropic := map[string]interface{}{"type": "ephemeral"}
	both := map[string]interface{}{
		"custom":    map[string]interface{}{"cacheControl": custom},
		"anthropic": map[string]interface{}{"cache_control": anthropic},
	}
	onlyAnthropic := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": anthropic}}

	v := NewAnthropicCacheControlValidatorFor("custom")
	if got := v.GetCacheControl(both, "user message", true); !reflect.DeepEqual(got, custom) {
		t.Fatalf("both namespaces = %#v, want the custom namespace first", got)
	}
	if got := v.GetCacheControl(onlyAnthropic, "user message", true); !reflect.DeepEqual(got, anthropic) {
		t.Fatalf("anthropic only = %#v, want the canonical namespace as fallback", got)
	}
	if got := v.GetCacheControl(map[string]interface{}{"custom": map[string]interface{}{"title": "x"}}, "user message", true); got != nil {
		t.Fatalf("no cache control = %#v, want nil", got)
	}
	if len(v.Warnings()) != 0 {
		t.Fatalf("warnings = %#v", v.Warnings())
	}

	// A thread whose top-level cacheControl already uses 3 breakpoints leaves
	// room for one; the next one is ignored with the limit warning.
	limited := NewAnthropicCacheControlValidatorWithBreakpoints("custom", 3)
	if got := limited.GetCacheControl(both, "user message", true); !reflect.DeepEqual(got, custom) {
		t.Fatalf("4th breakpoint = %#v, want the custom value", got)
	}
	if got := limited.GetCacheControl(both, "user message", true); got != nil {
		t.Fatalf("5th breakpoint = %#v, want nil", got)
	}
	want := []types.Warning{{
		Type:    "unsupported",
		Feature: "cacheControl breakpoint limit",
		Details: "Maximum 4 cache breakpoints exceeded (found 5). This breakpoint will be ignored.",
	}}
	if !reflect.DeepEqual(limited.Warnings(), want) {
		t.Fatalf("warnings = %#v, want %#v", limited.Warnings(), want)
	}
}

func TestCoverage2AnthropicToolChanges(t *testing.T) {
	ephemeralJSON := `{"type":"ephemeral"}`
	// The TS shape of a tool added by value (the Go struct form is not read:
	// provider options are normalized through JSON first).
	functionTool := map[string]interface{}{"type": "function", "name": "lookup", "inputSchema": map[string]interface{}{"type": "object"}}
	computerTool := map[string]interface{}{"type": "provider", "id": "anthropic.computer_20250124", "name": "computer", "args": map[string]interface{}{}}
	addByValue := func(tool interface{}) map[string]interface{} {
		return coverage2ToolChanges(map[string]interface{}{"type": "tool_addition", "tool": tool})
	}
	convertTo := func(definition map[string]interface{}, warnings []types.Warning, betas []string, err error) func(types.Tool) (map[string]interface{}, []types.Warning, []string, error) {
		return func(types.Tool) (map[string]interface{}, []types.Warning, []string, error) {
			return definition, warnings, betas, err
		}
	}

	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name:     "tool addition by value without a converter",
			messages: coverage2MidSystem("", addByValue(functionTool)),
			wantErr:  "'tool additions by value in mid-conversation tool changes' functionality not supported.",
		},
		{
			name:         "computer tool by value is ignored with a warning",
			messages:     coverage2MidSystem("", addByValue(computerTool)),
			opts:         AnthropicPromptOptions{ConvertInlineTool: convertTo(map[string]interface{}{"name": "unused"}, nil, nil, nil)},
			wantMessages: `[` + coverage2MidPrefix + `, ` + coverage2MidSuffix + `]`,
			wantSystem:   `[{"type":"text","text":"initial"}]`,
			wantBetas:    []string{AnthropicBetaMidConversationSystem},
			wantWarnings: []string{"The tool 'computer' cannot be added by value in a tool change. Declare it in the tools option and add it by reference with toolName. The tool change has been ignored."},
		},
		{
			name:     "converter error is returned",
			messages: coverage2MidSystem("", addByValue(functionTool)),
			opts:     AnthropicPromptOptions{ConvertInlineTool: convertTo(nil, nil, nil, errors.New("cannot convert lookup"))},
			wantErr:  "cannot convert lookup",
		},
		{
			name:         "converter without a definition skips the change but keeps its warnings and betas",
			messages:     coverage2MidSystem("", addByValue(functionTool)),
			opts:         AnthropicPromptOptions{ConvertInlineTool: convertTo(nil, []types.Warning{{Type: "other", Message: "lookup skipped"}}, []string{"beta-from-tool"}, nil)},
			wantMessages: `[` + coverage2MidPrefix + `, ` + coverage2MidSuffix + `]`,
			wantSystem:   `[{"type":"text","text":"initial"}]`,
			wantBetas:    []string{"beta-from-tool", AnthropicBetaMidConversationSystem},
			wantWarnings: []string{"lookup skipped"},
		},
		{
			name: "definition is sent as tool_addition with the inline tools beta and the message cache control on it",
			messages: coverage2MidSystem("", map[string]interface{}{"anthropic": map[string]interface{}{
				"cacheControl": map[string]interface{}{"type": "ephemeral"},
				"toolChanges": []interface{}{
					map[string]interface{}{"type": "tool_addition", "tool": functionTool},
				},
			}}),
			opts: AnthropicPromptOptions{ConvertInlineTool: convertTo(map[string]interface{}{"name": "lookup", "input_schema": map[string]interface{}{"type": "object"}}, nil, nil, nil)},
			wantMessages: `[` + coverage2MidPrefix + `,
				{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","input_schema":{"type":"object"}}},"cache_control":` + ephemeralJSON + `}]},
				` + coverage2MidSuffix + `]`,
			wantSystem: `[{"type":"text","text":"initial"}]`,
			wantBetas:  []string{AnthropicBetaMidConversationSystem, AnthropicBetaInlineTools},
		},
		{
			name: "definition with its own cache control keeps only that one",
			messages: coverage2MidSystem("", map[string]interface{}{"anthropic": map[string]interface{}{
				"cacheControl": map[string]interface{}{"type": "ephemeral"},
				"toolChanges":  []interface{}{map[string]interface{}{"type": "tool_addition", "tool": functionTool}},
			}}),
			opts: AnthropicPromptOptions{ConvertInlineTool: convertTo(map[string]interface{}{"name": "lookup", "cache_control": map[string]interface{}{"type": "ephemeral", "ttl": "1h"}}, nil, nil, nil)},
			wantMessages: `[` + coverage2MidPrefix + `,
				{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","cache_control":{"type":"ephemeral","ttl":"1h"}}}}]},
				` + coverage2MidSuffix + `]`,
			wantSystem: `[{"type":"text","text":"initial"}]`,
			wantBetas:  []string{AnthropicBetaMidConversationSystem, AnthropicBetaInlineTools},
		},
		{
			name: "reference changes map the tool name and use the tool changes beta",
			messages: coverage2MidSystem("", coverage2ToolChanges(
				map[string]interface{}{"type": "tool_addition", "toolName": "my_search"},
				map[string]interface{}{"type": "tool_removal", "toolName": "other"},
			)),
			opts: AnthropicPromptOptions{ToProviderToolName: func(name string) string {
				if name == "my_search" {
					return "web_search"
				}
				return name
			}},
			wantMessages: `[` + coverage2MidPrefix + `,
				{"role":"system","content":[
					{"type":"tool_addition","tool":{"type":"tool_reference","name":"web_search"}},
					{"type":"tool_removal","tool":{"type":"tool_reference","name":"other"}}]},
				` + coverage2MidSuffix + `]`,
			wantSystem: `[{"type":"text","text":"initial"}]`,
			wantBetas:  []string{AnthropicBetaMidConversationSystem, AnthropicBetaMidConversationToolChanges},
		},
	})
}

func TestCoverage2AnthropicSystemMessageOptionErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		opts  map[string]interface{}
		cause string
	}{
		{"null toolChanges", map[string]interface{}{"toolChanges": nil}, "toolChanges: invalid input, received null"},
		{"change is not an object", map[string]interface{}{"toolChanges": []interface{}{"weather"}}, "toolChanges[0]: invalid input, expected an object"},
		{"inline tool without a name", map[string]interface{}{"toolChanges": []interface{}{
			map[string]interface{}{"type": "tool_addition", "tool": map[string]interface{}{"type": "function"}},
		}}, "toolChanges[0].tool: invalid input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ConvertToAnthropicPrompt(coverage2MidSystem("", map[string]interface{}{"anthropic": tc.opts}), AnthropicPromptOptions{})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || err.Error() != "invalid anthropic provider options" || invalid.Cause == nil || invalid.Cause.Error() != tc.cause {
				t.Fatalf("error = %v (%#v), want invalid anthropic provider options caused by %q", err, invalid, tc.cause)
			}
		})
	}
}

type coverage2JSONTool struct {
	Name        string                 `json:"name"`
	Type        string                 `json:"type"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
}

func TestCoverage2AnthropicInlineTools(t *testing.T) {
	strict := true
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}}}
	system := func(changes ...interface{}) types.Message {
		return systemText("", map[string]interface{}{"anthropic": map[string]interface{}{
			"toolChanges": changes,
		}})
	}
	addition := func(tool interface{}) map[string]interface{} {
		return map[string]interface{}{"type": "tool_addition", "tool": tool}
	}
	valid := map[string]interface{}{"type": "function", "name": "valueTool", "inputSchema": schema}

	got, err := AnthropicInlineTools([]types.Message{
		userText("not a system message"),
		systemText("no options", nil),
		system(
			addition(valid),
			addition(map[string]interface{}{"type": "provider", "id": "anthropic.computer_20250124", "name": "computer", "args": map[string]interface{}{}}),
			map[string]interface{}{"type": "tool_removal", "toolName": "by-reference"},
			addition(map[string]interface{}{
				"type": "function", "name": "mapTool", "description": "maps", "inputSchema": schema, "strict": true,
				"inputExamples":   []interface{}{map[string]interface{}{"input": map[string]interface{}{"q": "x"}}},
				"providerOptions": map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": true}},
			}),
			addition(map[string]interface{}{"type": "provider", "id": "anthropic.web_search_20250305", "name": "search", "args": map[string]interface{}{"maxUses": 2.0}}),
			addition(coverage2JSONTool{Name: "structTool", Type: "function", Description: "from a struct", InputSchema: schema}),
		),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Tool{
		{Name: "valueTool", Type: types.ToolTypeFunction, Parameters: schema},
		{
			Name: "mapTool", Type: types.ToolTypeFunction, Description: "maps", Parameters: schema, Strict: &strict,
			InputExamples:   []types.ToolInputExample{{Input: map[string]interface{}{"q": "x"}}},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"deferLoading": true}},
		},
		{Name: "search", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20250305", ProviderArgs: map[string]interface{}{"maxUses": 2.0}},
		{Name: "structTool", Type: types.ToolTypeFunction, Description: "from a struct", Parameters: schema},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tools = %#v\nwant   %#v", got, want)
	}

	// Each malformed by-value tool is the "tool: invalid input" error.
	for name, bad := range map[string]interface{}{
		"unnamed map":              map[string]interface{}{"type": "function", "inputSchema": schema},
		"number":                   42,
		"function without schema":  map[string]interface{}{"type": "function", "name": "x"},
		"provider without args":    map[string]interface{}{"type": "provider", "id": "p.x", "name": "x"},
		"provider without id":      map[string]interface{}{"type": "provider", "args": map[string]interface{}{}, "name": "x"},
		"unknown type":             map[string]interface{}{"type": "other", "name": "x"},
		"description not a string": map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "description": 1},
		"options not an object":    map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "providerOptions": "o"},
		"strict not a boolean":     map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "strict": "yes"},
		"examples not a list":      map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "inputExamples": "e"},
		"example not an object":    map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "inputExamples": []interface{}{"e"}},
		"example without input":    map[string]interface{}{"type": "function", "name": "x", "inputSchema": schema, "inputExamples": []interface{}{map[string]interface{}{}}},
	} {
		t.Run(name, func(t *testing.T) {
			tools, err := AnthropicInlineTools([]types.Message{system(addition(bad))})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Cause == nil || invalid.Cause.Error() != "toolChanges[0].tool: invalid input" || tools != nil {
				t.Fatalf("tools = %#v, error = %v, want toolChanges[0].tool: invalid input", tools, err)
			}
		})
	}

	// A bad option set on any system message is the error of the call.
	_, err = AnthropicInlineTools([]types.Message{systemText("", anthropicOpt("effort", "ultra"))})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v, want InvalidArgumentError", err)
	}
	none, err := AnthropicInlineTools(nil)
	if err != nil || none != nil {
		t.Fatalf("no messages = %#v, %v", none, err)
	}
}

func TestCoverage2ToAnthropicMessages(t *testing.T) {
	got := ToAnthropicMessages([]types.Message{userText("hi")})
	assertJSONEqual(t, "messages", got, `[{"role":"user","content":[{"type":"text","text":"hi"}]}]`)

	// A part that cannot be converted empties the whole list, never nil.
	got = ToAnthropicMessages([]types.Message{
		userText("hi"),
		coverage2User(types.FileContent{Data: []byte("abc"), MediaType: "video/mp4"}),
	})
	if got == nil || len(got) != 0 {
		t.Fatalf("messages = %#v, want an empty non-nil list", got)
	}
}

func TestCoverage2AnthropicPointerSystemTextAndUserParts(t *testing.T) {
	png := coverage2PNG(t)
	var nilText *types.TextContent
	var nilFile *types.FileContent
	cc := anthropicOpt("cacheControl", ephemeral)
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "pointer text in a system message",
			messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{
				&types.TextContent{Text: "pointer "}, nilText, types.TextContent{Text: "system"},
			}}},
			wantMessages: `[]`,
			wantSystem:   `[{"type":"text","text":"pointer system"}]`,
		},
		{
			name: "pointer parts and an image url in a user message",
			messages: []types.Message{coverage2User(
				&types.TextContent{Text: "look", ProviderOptions: cc},
				nilText,
				nilFile,
				&types.FileContent{Data: png, MediaType: "image"},
				types.ImageContent{URL: "https://example.com/cat.png", MimeType: "image/png"},
			)},
			wantMessages: `[{"role":"user","content":[
				{"type":"text","text":"look","cache_control":{"type":"ephemeral"}},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + r86genPNGBase64 + `"}},
				{"type":"image","source":{"type":"url","url":"https://example.com/cat.png"}}]}]`,
		},
		{
			name: "tool message skips nil and non-result parts and keeps pointer results",
			messages: []types.Message{coverage2Tool(
				(*types.ToolResultContent)(nil),
				types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c0", Approved: true},
				&types.ToolResultContent{ToolCallID: "c1", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "done"}},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"done"}]}]`,
		},
		{
			name: "image part that cannot be typed",
			messages: []types.Message{coverage2User(
				types.ImageContent{Image: []byte("not an image"), MimeType: "image"},
			)},
			wantErr: `'file of media type "image" must specify subtype since it could not be auto-detected' functionality not supported.`,
		},
		{
			name: "pointer file part that cannot be typed",
			messages: []types.Message{coverage2User(
				&types.FileContent{Data: []byte("abc"), MediaType: "video/mp4"},
			)},
			wantErr: "'media type: video/mp4' functionality not supported.",
		},
		{
			name: "file part without any data is an empty text document",
			messages: []types.Message{coverage2User(
				types.FileContent{MediaType: "text/plain", Filename: "empty.txt"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"document","source":{"type":"text","media_type":"text/plain","data":""},"title":"empty.txt"}]}]`,
		},
	})
}

func TestCoverage2AnthropicToolResultErrorsStopTheConversion(t *testing.T) {
	_, err := ConvertToAnthropicPrompt([]types.Message{coverage2Tool(
		types.ToolResultContent{ToolCallID: "c1", ToolName: "lookup", Output: &types.ToolResultOutput{
			Type: types.ToolResultOutputContent,
			Content: []types.ToolResultContentBlock{
				types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-1"}}, MediaType: "application/pdf"},
			},
		}},
	)}, AnthropicPromptOptions{})
	if err == nil || !strings.Contains(err.Error(), "anthropic") {
		t.Fatalf("error = %v, want the missing anthropic reference error", err)
	}
}

func TestCoverage2AnthropicDataURLFileParts(t *testing.T) {
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "data URL keeps the declared bare type and detects the subtype",
			messages: []types.Message{coverage2User(
				types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:image/png;base64," + r86genPNGBase64}, MediaType: "image"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + r86genPNGBase64 + `"}}]}]`,
		},
		{
			name: "data URL media type is used when none is declared",
			messages: []types.Message{coverage2User(
				types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:application/pdf;base64,JVBERi0="}},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0="}}]}]`,
			wantBetas:    []string{AnthropicBetaPDFs},
		},
		{
			name: "invalid data URL body",
			messages: []types.Message{coverage2User(
				types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:image/png;base64,@@@"}},
			)},
			wantErr: `invalid inline data URL "data:image/png;base64,@@@": Invalid character`,
		},
	})
}

func TestCoverage2ResolveAnthropicFilePart(t *testing.T) {
	png := coverage2PNG(t)

	part, err := ResolveAnthropicFilePart(types.FileContent{Data: png, MimeType: "image"})
	if err != nil {
		t.Fatal(err)
	}
	full, err := part.FullMediaType()
	if err != nil || full != "image/png" || part.TopLevelMediaType() != "image" || part.MediaType != "image" || part.Kind != types.FileDataTypeData || !reflect.DeepEqual(part.Data, png) {
		t.Fatalf("part = %#v, full = %q, %v", part, full, err)
	}

	// A URL cannot be sniffed: a bare type stays unresolved.
	url, err := ResolveAnthropicFilePart(types.FileContent{URL: "https://example.com/x", MediaType: "image"})
	if err != nil || url.Kind != types.FileDataTypeURL || url.URL != "https://example.com/x" {
		t.Fatalf("url part = %#v, %v", url, err)
	}
	_, err = url.FullMediaType()
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) || err.Error() != `'file of media type "image" must specify subtype since it is not passed as inline bytes' functionality not supported.` {
		t.Fatalf("FullMediaType error = %T %v", err, err)
	}

	// A base64 string payload that is not base64 fails the resolution (the
	// bytes are needed), and so does a data URL with a bad body.
	_, err = ResolveAnthropicFilePart(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "!!!"}, MediaType: "image/png"})
	var invalid *atob.InvalidCharacterError
	if !errors.As(err, &invalid) || invalid.Message != "Invalid character" {
		t.Fatalf("string payload error = %T %v", err, err)
	}
	_, err = ResolveAnthropicFilePart(types.FileContent{URL: "data:text/plain;base64,@@@"})
	var inline *InvalidInlineDataURLError
	if !errors.As(err, &inline) {
		t.Fatalf("data URL error = %T %v", err, err)
	}
}

func TestCoverage2AnthropicFilePartOptionAndMediaConverterErrors(t *testing.T) {
	referenceFile := func(opts map[string]interface{}) types.FileContent {
		return types.FileContent{
			FileData:        types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"anthropic": "file_abc"}},
			MediaType:       "application/pdf",
			ProviderOptions: opts,
		}
	}
	for name, tc := range map[string]struct {
		part  types.FileContent
		cause string
	}{
		"containerUpload not a boolean": {referenceFile(anthropicOpt("containerUpload", "yes")), "containerUpload: invalid input, expected boolean"},
		"pdf title not a string":        {types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", ProviderOptions: anthropicOpt("title", 5)}, "title: invalid input, expected string"},
		"text file title not a string":  {types.FileContent{Data: []byte("hi"), MediaType: "text/plain", ProviderOptions: anthropicOpt("title", 5)}, "title: invalid input, expected string"},
		"text part title not a string":  {types.FileContent{FileData: types.FileData{Type: types.FileDataTypeText, Text: "hi"}, ProviderOptions: anthropicOpt("title", 5)}, "title: invalid input, expected string"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ConvertToAnthropicPrompt([]types.Message{coverage2User(tc.part)}, AnthropicPromptOptions{})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Cause == nil || invalid.Cause.Error() != tc.cause {
				t.Fatalf("error = %v, want invalid argument caused by %q", err, tc.cause)
			}
		})
	}

	// A text/plain string payload that is not base64 reports the option error
	// first, then the decode error (TS parses the options before decoding).
	badText := func(opts map[string]interface{}) types.FileContent {
		return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "!!!"}, MediaType: "text/plain", ProviderOptions: opts}
	}
	_, err := ConvertToAnthropicPrompt([]types.Message{coverage2User(badText(anthropicOpt("title", 5)))}, AnthropicPromptOptions{})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) {
		t.Fatalf("bad options error = %v", err)
	}
	_, err = ConvertToAnthropicPrompt([]types.Message{coverage2User(badText(nil))}, AnthropicPromptOptions{})
	var atobErr *atob.InvalidCharacterError
	if !errors.As(err, &atobErr) {
		t.Fatalf("decode error = %v", err)
	}

	// text/plain by URL is a url document source.
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name:         "text/plain URL document",
			messages:     []types.Message{coverage2User(types.FileContent{URL: "https://example.com/notes.txt", MediaType: "text/plain", Filename: "notes.txt"})},
			wantMessages: `[{"role":"user","content":[{"type":"document","source":{"type":"url","url":"https://example.com/notes.txt"},"title":"notes.txt"}]}]`,
		},
		{
			name: "media converter output gets the part cache control",
			messages: []types.Message{coverage2User(
				types.FileContent{Data: []byte("video"), MediaType: "video/mp4", ProviderOptions: anthropicOpt("cacheControl", ephemeral)},
			)},
			opts: AnthropicPromptOptions{ConvertMediaPart: func(p types.FileContent) (map[string]interface{}, error) {
				return map[string]interface{}{"type": "video", "source": map[string]interface{}{"type": "base64"}}, nil
			}},
			wantMessages: `[{"role":"user","content":[{"type":"video","source":{"type":"base64"},"cache_control":{"type":"ephemeral"}}]}]`,
		},
		{
			name: "media converter error",
			messages: []types.Message{coverage2User(
				types.FileContent{Data: []byte("video"), MediaType: "video/mp4"},
			)},
			opts: AnthropicPromptOptions{ConvertMediaPart: func(types.FileContent) (map[string]interface{}, error) {
				return nil, errors.New("converter failed")
			}},
			wantErr: "converter failed",
		},
		{
			name: "media converter declining falls back to the default conversion",
			messages: []types.Message{coverage2User(
				types.FileContent{Data: []byte("hi"), MediaType: "text/plain"},
			)},
			opts: AnthropicPromptOptions{ConvertMediaPart: func(types.FileContent) (map[string]interface{}, error) { return nil, nil }},
			wantMessages: `[{"role":"user","content":[
				{"type":"document","source":{"type":"text","media_type":"text/plain","data":"hi"}}]}]`,
		},
	})
}
