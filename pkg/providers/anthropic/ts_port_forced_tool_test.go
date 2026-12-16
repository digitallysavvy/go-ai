package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/anthropic/src/anthropic-forced-tool-structured-output.test.ts
// over the in-memory transport. createModel mirrors a provider adapter whose
// provider id is test-provider.messages, with the native structured output
// and strict tool flags set explicitly. doGenerate and doStream are subtests.

var tsForcedSchema = map[string]interface{}{
	"type":                 "object",
	"properties":           map[string]interface{}{"answer": map[string]interface{}{"type": "string"}},
	"required":             []interface{}{"answer"},
	"additionalProperties": false,
}

const tsForcedGenerateBody = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":20}}`

// tsForcedCall performs one call and returns the request body and headers.
func tsForcedCall(t *testing.T, method, modelID string, native, strict bool, opts *provider.GenerateOptions) (map[string]interface{}, http.Header) {
	t.Helper()
	f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
		if method == "doStream" {
			return 200, http.Header{"Content-Type": {"text/event-stream"}}, nil
		}
		return 200, http.Header{"Content-Type": {"application/json"}}, []byte(tsForcedGenerateBody)
	}}
	m, err := New(Config{
		Name: "test-provider.messages", BaseURL: tsFilesBase, Headers: map[string]string{"x-api-key": "test-api-key"},
		SupportsNativeStructuredOutput: &native, SupportsStrictTools: &strict, HTTPClient: &http.Client{Transport: f},
	}).LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	if method == "doStream" {
		s, err := m.DoStream(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
	} else if _, err := m.DoGenerate(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	var body map[string]interface{}
	if err := json.Unmarshal(f.calls[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	return body, f.calls[0].Header
}

func tsForcedToolNames(t *testing.T, body map[string]interface{}) []string {
	t.Helper()
	tools, _ := body["tools"].([]interface{})
	var names []string
	for _, tool := range tools {
		names = append(names, tool.(map[string]interface{})["name"].(string))
	}
	return names
}

func tsForcedJSONCall(schema map[string]interface{}) *provider.GenerateOptions {
	return &provider.GenerateOptions{
		Prompt:         types.Prompt{Messages: []types.Message{r88provaUserHello()}},
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema},
	}
}

// TS: packages/anthropic/src/anthropic-forced-tool-structured-output.test.ts :: structured outputs for models that reject forced tool use > %s with native support enabled > fallback tool restrictions for %s > preserves caller tool choice %j
func TestTSPortForcedToolPreservesCallerToolChoice(t *testing.T) {
	cases := []struct {
		name   string
		choice types.ToolChoice
		want   []string
	}{
		{`{"type":"none"}`, types.ToolChoice{Type: types.ToolChoiceNone}, []string{"json"}},
		{`{"type":"tool","toolName":"lookup"}`, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "lookup"}, []string{"lookup", "json"}},
		{`{"type":"auto"}`, types.ToolChoice{Type: types.ToolChoiceAuto}, []string{"lookup", "unused", "web_search", "json"}},
		{`{"type":"required"}`, types.ToolChoice{Type: types.ToolChoiceRequired}, []string{"lookup", "unused", "web_search", "json"}},
	}
	for _, method := range []string{"doGenerate", "doStream"} {
		for _, modelID := range []string{"claude-sonnet-4-5", "claude-sonnet-5-5"} {
			for _, c := range cases {
				t.Run(method+" "+modelID+" "+c.name, func(t *testing.T) {
					opts := tsForcedJSONCall(map[string]interface{}{"type": "object", "additionalProperties": true})
					opts.ToolChoice = c.choice
					opts.Tools = []types.Tool{
						{Name: "lookup", Parameters: tsForcedSchema},
						{Name: "unused", Parameters: tsForcedSchema},
						{Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20250305", Name: "web_search", ProviderArgs: map[string]interface{}{}},
					}
					body, _ := tsForcedCall(t, method, modelID, true, false, opts)
					if _, has := body["output_config"]; has {
						t.Errorf("output_config = %v, want absent", body["output_config"])
					}
					if got := tsForcedToolNames(t, body); !reflect.DeepEqual(got, c.want) {
						t.Errorf("tool names = %v, want %v", got, c.want)
					}
				})
			}
		}
	}
}

// TS: packages/anthropic/src/anthropic-forced-tool-structured-output.test.ts :: structured outputs for models that reject forced tool use > %s with native support enabled > preserves an open schema using the JSON tool for %s
func TestTSPortForcedToolOpenSchemaUsesJSONTool(t *testing.T) {
	for _, method := range []string{"doGenerate", "doStream"} {
		for _, modelID := range []string{"claude-sonnet-4-5", "claude-sonnet-5-5"} {
			t.Run(method+" "+modelID, func(t *testing.T) {
				schema := map[string]interface{}{"type": "object", "additionalProperties": true}
				body, _ := tsForcedCall(t, method, modelID, true, false, tsForcedJSONCall(schema))
				if _, has := body["output_config"]; has {
					t.Errorf("output_config = %v, want absent", body["output_config"])
				}
				tools, _ := body["tools"].([]interface{})
				if len(tools) != 1 {
					t.Fatalf("tools = %v", body["tools"])
				}
				tool := tools[0].(map[string]interface{})
				if tool["name"] != "json" || !jsonEqual(t, tool["input_schema"], schema) {
					t.Errorf("tool = %v, want name json with input_schema %v", tool, schema)
				}
				want := "auto"
				if modelID == "claude-sonnet-4-5" {
					want = "any"
				}
				if tc, _ := body["tool_choice"].(map[string]interface{}); tc["type"] != want {
					t.Errorf("tool_choice = %v, want type %s", body["tool_choice"], want)
				}
			})
		}
	}
}

// TS: packages/anthropic/src/anthropic-forced-tool-structured-output.test.ts :: structured outputs for models that reject forced tool use > %s with native support enabled > only sends the strict-tool beta with explicit outputFormat when supported (%s)
func TestTSPortForcedToolStrictBetaOnlyWhenSupported(t *testing.T) {
	for _, method := range []string{"doGenerate", "doStream"} {
		for _, strict := range []bool{false, true} {
			t.Run(method+" strict="+map[bool]string{false: "false", true: "true"}[strict], func(t *testing.T) {
				opts := tsForcedJSONCall(map[string]interface{}{"type": "object", "additionalProperties": true})
				opts.Tools = []types.Tool{{Name: "lookup", Parameters: tsForcedSchema}}
				opts.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"structuredOutputMode": "outputFormat"}}
				body, header := tsForcedCall(t, method, "claude-sonnet-4-5", true, strict, opts)
				oc, _ := body["output_config"].(map[string]interface{})
				if oc == nil || oc["format"] == nil {
					t.Errorf("output_config.format missing: %v", body["output_config"])
				}
				got := header.Values("anthropic-beta")
				if strict {
					if !reflect.DeepEqual(got, []string{"structured-outputs-2025-11-13"}) {
						t.Errorf("anthropic-beta = %v, want exactly structured-outputs-2025-11-13", got)
					}
				} else if len(got) != 0 {
					t.Errorf("anthropic-beta = %v, want none", got)
				}
			})
		}
	}
}
