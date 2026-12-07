package anthropic

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// The one rule, generated over every tool shape of EVERY Anthropic constructor
// (r73provaAllTools: all 23): a tool is sent as the Anthropic provider tool,
// and its name mapped in the response and in history, if and only if its Type
// is "provider" (TS tool.type === 'provider'; anthropic-prepare-tools.ts:92,
// 153). Any other Type is a function tool under its own name whatever the name
// or ProviderID looks like, in the request, in the response (generate and
// stream: a client tool_use and a server_tool_use keep the name the API sent)
// and in the history name mapping.
func TestToolDecisionGenerated(t *testing.T) {
	bases := r73provaAllTools()
	known := map[string]bool{}
	for _, b := range bases {
		known[toolshapes.IDOf(b)] = true
	}
	for id := range anthropicBuiltinToolTypes {
		if !known[id] {
			t.Errorf("builtin id %q has no constructor in r73provaAllTools", id)
		}
	}
	cells := 0
	for _, sh := range toolshapes.GenerateAll(bases) {
		cells++
		wire := prompt.AnthropicProviderToolName(sh.ID)
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			got := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
			if got.err != nil {
				t.Fatalf("err: %v", got.err)
			}
			names := newAnthropicToolNames([]types.Tool{tool})
			model := NewLanguageModel(New(Config{APIKey: "test-key"}), "claude-sonnet-4-6", nil)
			clientCall := anthropicResponse{
				Content:    []anthropicContent{{Type: "tool_use", ID: "toolu_1", Name: tool.Name, Input: map[string]interface{}{"q": "x"}}},
				StopReason: "tool_use",
			}
			serverCall := anthropicResponse{
				Content:    []anthropicContent{{Type: "server_tool_use", ID: "srvtoolu_1", Name: "web_search", Input: map[string]interface{}{"query": "x"}}},
				StopReason: "end_turn",
			}
			switch {
			case sh.Hosted:
				if len(got.tools) != 1 || got.tools[0]["type"] == nil || got.tools[0]["input_schema"] != nil {
					t.Fatalf("want the hosted tool, got %v (warnings %v)", got.tools, got.warnings)
				}
				if tool.Name != "" && names.customNames()[wire] != tool.Name {
					t.Errorf("response name %q maps to %q, want %q", wire, names.customNames()[wire], tool.Name)
				}
				if tool.Name != "" && names.providerName(tool.Name) != wire {
					t.Errorf("history name %q maps to %q, want %q", tool.Name, names.providerName(tool.Name), wire)
				}
			case sh.ProviderTypeUnknownID:
				// A Type "provider" tool with an id the table does not know is
				// unsupported, unless it serializes itself (typed config).
				if _, selfSerializing := tool.ProviderOptions.(anthropicAPIMapper); selfSerializing {
					if len(got.tools) != 1 || got.tools[0]["input_schema"] != nil {
						t.Fatalf("self-serializing provider tool: got %v / %v", got.tools, got.warnings)
					}
				} else if len(got.tools) != 0 || len(got.warnings) != 1 {
					t.Fatalf("want one unsupported warning and no tool, got %v / %v", got.tools, got.warnings)
				}
			default:
				if len(got.warnings) != 0 || len(got.tools) != 1 {
					t.Fatalf("function tool dropped or warned: %v / %v", got.tools, got.warnings)
				}
				if got.tools[0]["name"] != tool.Name || got.tools[0]["input_schema"] == nil || got.tools[0]["type"] != nil {
					b, _ := json.Marshal(got.tools)
					t.Fatalf("want a function tool named %q, got %s", tool.Name, b)
				}
				if len(got.betas) != 0 {
					t.Errorf("function tool added betas %v", got.betas)
				}
				if m := names.customNames(); m != nil {
					t.Errorf("function tool mapped a response name: %v", m)
				}
				if names.providerName(tool.Name) != tool.Name {
					t.Errorf("history name %q mapped to %q", tool.Name, names.providerName(tool.Name))
				}
				if tool.Name != "" && forcedToolWireName([]types.Tool{tool}, tool.Name) != tool.Name {
					t.Errorf("forced tool choice %q sent as %q", tool.Name, forcedToolWireName([]types.Tool{tool}, tool.Name))
				}
				// history: a provider-executed call named like the id (or the wire name)
				// is hosted only through the request's typed tools; with a function
				// tool (or none) it is not a server_tool_use, with the request's
				// mapping and with none at all.
				if tool.Name != "" {
					for _, opts := range []prompt.AnthropicPromptOptions{{}, {ToProviderToolName: names.providerName}} {
						conv, err := prompt.ConvertToAnthropicPrompt([]types.Message{
							{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
							{Role: types.RoleAssistant, Content: []types.ContentPart{
								types.ToolCallContent{ToolCallID: "srvtoolu_1", ToolName: tool.Name, ProviderExecuted: true, Arguments: map[string]interface{}{"query": "x"}},
							}},
						}, opts)
						if err != nil {
							t.Fatalf("history: %v", err)
						}
						if b, _ := json.Marshal(conv.Messages); strings.Contains(string(b), "server_tool_use") {
							t.Errorf("history call named %q became a server_tool_use: %s", tool.Name, b)
						}
					}
				}
				// response, generate: the client call keeps the name; a server call
				// (provider-executed) is not mapped to the function tool either
				if res := model.convertResponse(clientCall, false, []types.Tool{tool}); len(res.ToolCalls) != 1 || res.ToolCalls[0].ToolName != tool.Name {
					t.Errorf("generate: client tool_use surfaced as %#v, want %q", res.ToolCalls, tool.Name)
				}
				res := model.convertResponse(serverCall, false, []types.Tool{tool})
				for _, c := range res.ToolCalls {
					if c.ToolName == tool.Name && tool.Name != "web_search" {
						t.Errorf("generate: a server call was mapped to the function tool %q", tool.Name)
					}
				}
				// response, stream
				body := sseBody([]sseEntry{
					{event: "content_block_start", data: `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":` + decisionQuote(tool.Name) + `,"input":{}}}`},
					{event: "content_block_delta", data: `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"q\":\"x\"}"}}`},
					{event: "content_block_stop", data: `{"type":"content_block_stop","index":0}`},
				})
				stream := newAnthropicStream(body, false, []types.Tool{tool})
				var call *types.ToolCall
				for {
					chunk, err := stream.Next()
					if err == io.EOF || err != nil {
						break
					}
					if chunk.Type == provider.ChunkTypeToolCall {
						call = chunk.ToolCall
					}
				}
				if call == nil || call.ToolName != tool.Name {
					t.Errorf("stream: client tool_use surfaced as %#v, want %q", call, tool.Name)
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

func decisionQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
