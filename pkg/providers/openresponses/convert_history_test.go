package openresponses

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/stretchr/testify/require"
)

func TestConvertOpenResponsesHistoryExtensionToolResult(t *testing.T) {
	const prefix = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Before"}]}`
	const suffix = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"After"}]}`
	valid := ExtensionItem{
		"type": "lmstudio:code_execution", "id": "call_1", "status": "completed", "result": "42",
	}
	warning := []types.Warning{{Type: "unsupported", Feature: "provider-defined tool lmstudio.code_execution tool-result history"}}
	for _, tc := range []struct {
		name     string
		encoded  []ExtensionItem
		err      error
		want     string
		warnings []types.Warning
	}{
		{
			name:    "registered result between text items",
			encoded: []ExtensionItem{valid},
			want:    `[` + prefix + `,{"type":"lmstudio:code_execution","id":"call_1","status":"completed","result":"42"},` + suffix + `]`,
		},
		{
			name: "discard the entire batch when one type belongs to another extension",
			encoded: []ExtensionItem{valid, {
				"type": "other:output", "id": "call_1", "status": "completed",
			}},
			want: `[` + prefix + `,` + suffix + `]`, warnings: warning,
		},
		{
			name: "encoder error", err: errors.New("cannot encode result"),
			want: `[` + prefix + `,` + suffix + `]`, warnings: warning,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ext := codeExecutionExtension()
			tool := types.Tool{Name: "run_code", Type: "provider", ProviderID: ext.ID}
			result := types.ToolResultContent{ToolCallID: "call_1", ToolName: tool.Name, Result: "42"}
			calls := 0
			ext.EncodeInputItem = func(part types.ContentPart, gotTool types.Tool) ([]ExtensionItem, error) {
				calls++
				require.Equal(t, result, part)
				require.Equal(t, tool, gotTool)
				return tc.encoded, tc.err
			}
			registry, err := NewExtensionRegistry([]Extension{ext})
			require.NoError(t, err)

			input, instructions, warnings, err := ConvertToOpenResponsesInputForProviderStrict(
				[]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.TextContent{Text: "Before"}, result, types.TextContent{Text: "After"},
				}}}, "", "open-responses", false,
				openResponsesExtensionOptions{Registry: registry, Tools: []types.Tool{tool}},
			)
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Equal(t, tc.warnings, warnings)
			require.Equal(t, 1, calls)
			wire, err := json.Marshal(input)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(wire))
		})
	}
}

func TestConvertOpenResponsesHistoryExtensionMetadata(t *testing.T) {
	const providerName = "open-responses"
	const item = `{"type":"lmstudio:code_execution","id":"item_1","status":"completed","result":"42"}`
	const before = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Before"}]}`
	const after = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"After"}]}`
	const joined = `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Before"},{"type":"output_text","text":"After"}]}]`
	ref := json.RawMessage(`{"open-responses":{"openResponsesExtension":{"id":"lmstudio.code_execution","itemId":"item_1"}}}`)
	encode := json.RawMessage(`{"open-responses":{"openResponsesExtension":{"id":"lmstudio.code_execution"}}}`)
	carrier := types.CustomContent{Kind: extensionReplayKind, ProviderMetadata: json.RawMessage(
		`{"open-responses":{"openResponsesExtension":{"id":"lmstudio.code_execution","item":` + item + `}}}`,
	)}
	ext := codeExecutionExtension()
	for _, tc := range []struct {
		name        string
		parts       []types.ContentPart
		noRegistry  bool
		encodedType string
		want        string
	}{
		{
			name: "stored item survives after extension removal",
			parts: []types.ContentPart{
				carrier,
				types.ToolCallContent{ToolCallID: "item_1", ProviderExecuted: true, ProviderMetadata: ref},
				types.ToolResultContent{ToolCallID: "item_1", ProviderExecuted: true, ProviderMetadata: ref},
				types.GeneratedFileContent{ProviderMetadata: ref},
				types.ReasoningFileContent{ProviderMetadata: ref},
				types.SourceContent{ProviderMetadata: ref},
			},
			noRegistry: true,
			want:       `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name: "reference-only result skips encoding",
			parts: []types.ContentPart{
				carrier,
				types.ToolResultContent{ToolCallID: "item_1", ProviderExecuted: true, ProviderMetadata: ref},
				carrier,
			},
			want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name: "provider-executed tool call without original item",
			parts: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "item_1", ProviderExecuted: true, ProviderMetadata: encode},
			},
			encodedType: "tool-call", want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name: "provider-executed tool result without original item",
			parts: []types.ContentPart{
				types.ToolResultContent{ToolCallID: "item_1", ProviderExecuted: true, ProviderMetadata: encode},
			},
			encodedType: "tool-result", want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name: "ordinary assistant result does not replay",
			parts: []types.ContentPart{
				types.ToolResultContent{ToolCallID: "item_1", ProviderMetadata: encode},
			},
			want: joined,
		},
		{
			name:        "generated file without original item",
			parts:       []types.ContentPart{types.GeneratedFileContent{MediaType: "application/pdf", ProviderMetadata: encode}},
			encodedType: "file", want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name:        "reasoning file without original item",
			parts:       []types.ContentPart{types.ReasoningFileContent{MediaType: "application/pdf", ProviderMetadata: encode}},
			encodedType: "reasoning-file", want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name:        "source without original item",
			parts:       []types.ContentPart{types.SourceContent{SourceType: "url", URL: "https://example.com", ProviderMetadata: encode}},
			encodedType: "source", want: `[` + before + `,` + item + `,` + after + `]`,
		},
		{
			name: "ignore malformed extension position on a regular part",
			parts: []types.ContentPart{
				types.FileContent{ProviderMetadata: json.RawMessage(`{"open-responses":{"openResponsesExtension":{"id":7,"itemId":"item_1"}}}`)},
			},
			want: joined,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var encodedTypes []string
			ext.EncodeInputItem = func(part types.ContentPart, tool types.Tool) ([]ExtensionItem, error) {
				require.Empty(t, tool)
				encodedTypes = append(encodedTypes, part.ContentType())
				var result ExtensionItem
				require.NoError(t, json.Unmarshal([]byte(item), &result))
				return []ExtensionItem{result}, nil
			}
			opts := openResponsesExtensionOptions{}
			if !tc.noRegistry {
				var err error
				opts.Registry, err = NewExtensionRegistry([]Extension{ext})
				require.NoError(t, err)
			}
			parts := []types.ContentPart{types.TextContent{Text: "Before"}}
			parts = append(parts, tc.parts...)
			parts = append(parts, types.TextContent{Text: "After"})

			got, instructions, warnings, err := ConvertToOpenResponsesInputForProviderStrict(
				[]types.Message{{Role: types.RoleAssistant, Content: parts}}, "", providerName, false, opts,
			)
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Empty(t, warnings)
			if tc.encodedType == "" {
				require.Empty(t, encodedTypes)
			} else {
				require.Equal(t, []string{tc.encodedType}, encodedTypes)
			}
			wire, err := json.Marshal(got)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(wire))
		})
	}
}

func TestConvertOpenResponsesHistoryMalformedReasoning(t *testing.T) {
	for _, tc := range []struct {
		name            string
		line            string
		wantSummary     string
		wantContentJSON string
	}{
		{
			name:        "wrong part type discards reasoning content",
			line:        `{"reasoningContent":[{"type":"reasoning_text","text":"good"},{"type":"summary_text","text":"bad"}]}`,
			wantSummary: `[]`,
		},
		{
			name:        "wrong text type discards reasoning content and preserves summary",
			line:        `{"reasoningContent":[{"type":"reasoning_text","text":false}],"reasoningSummary":[{"type":"summary_text","text":"summary"}]}`,
			wantSummary: `[{"type":"summary_text","text":"summary"}]`,
		},
		{
			name:        "recorded content wins over plaintext",
			line:        `{"reasoningContent":[{"type":"reasoning_text","text":"recorded"}],"reasoningSummary":[{"type":"summary_text","text":0}]}`,
			wantSummary: `[]`, wantContentJSON: `,"content":[{"type":"reasoning_text","text":"recorded"}]`,
		},
		{
			name: "null recorded content disables plaintext fallback",
			line: `{"reasoningContent":null}`, wantSummary: `[]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			part := types.ReasoningContent{
				Text:             "plaintext",
				ProviderMetadata: json.RawMessage(`{"alternate":{"itemId":"other"},"openai":` + tc.line + `}`),
			}
			got, instructions, warnings, err := ConvertToOpenResponsesInputForProvider(
				[]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{part}}}, "", "test-provider",
			)
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Empty(t, warnings)
			wire, err := json.Marshal(got)
			require.NoError(t, err)
			require.JSONEq(t, `[{"type":"reasoning","summary":`+tc.wantSummary+tc.wantContentJSON+`}]`, string(wire))
		})
	}
}

func TestConvertOpenResponsesHistoryMalformedCitation(t *testing.T) {
	const valid = `{"type":"url_citation","start_index":0,"end_index":5,"url":"https://example.com","title":"Example"}`
	for _, tc := range []struct{ name, entry string }{
		{"wrong type", `{"type":"file_citation","start_index":0,"end_index":5,"url":"https://example.com","title":"Example"}`},
		{"start index is a string", `{"type":"url_citation","start_index":"0","end_index":5,"url":"https://example.com","title":"Example"}`},
		{"end index is missing", `{"type":"url_citation","start_index":0,"url":"https://example.com","title":"Example"}`},
		{"url is null", `{"type":"url_citation","start_index":0,"end_index":5,"url":null,"title":"Example"}`},
		{"title is a number", `{"type":"url_citation","start_index":0,"end_index":5,"url":"https://example.com","title":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			part := types.TextContent{
				Text:             "A citation",
				ProviderMetadata: json.RawMessage(fmt.Sprintf(`{"openai":{"itemId":"msg_1","annotations":[%s,%s]}}`, valid, tc.entry)),
			}
			messages := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{part}}}
			for _, mode := range []struct {
				name   string
				strict bool
				want   string
			}{
				{"non-strict omits annotations", false, `[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"A citation"}]}]`},
				{"strict sends required empty arrays", true, `[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"A citation","annotations":[],"logprobs":[]}]}]`},
			} {
				t.Run(mode.name, func(t *testing.T) {
					got, instructions, warnings, err := ConvertToOpenResponsesInputForProviderStrict(messages, "", "openai", mode.strict)
					require.NoError(t, err)
					require.Empty(t, instructions)
					require.Empty(t, warnings)
					wire, err := json.Marshal(got)
					require.NoError(t, err)
					require.JSONEq(t, mode.want, string(wire))
				})
			}
		})
	}
}
