package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tpcModel returns a chat model whose transport counts requests.
func tpcModel(t *testing.T, baseURL string) (*LanguageModel, *int32) {
	t.Helper()
	var calls int32
	cfg := Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: deepseekRoundTripper(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}}
	if baseURL != "" {
		cfg.BaseURL = baseURL
	}
	return NewLanguageModel(New(cfg), "deepseek-chat"), &calls
}

func tpcHello() types.Prompt { return types.Prompt{Text: "Hello"} }

func tpcPrefixAssistant() []types.Message {
	return []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "The answer is"}}, ProviderOptions: deepseekOpt("prefix", true)}}
}

// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > assistant prefix completion > should reject prefix completion on a non-assistant message
func TestTSPortConvertPrefixOnNonAssistant(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k", BaseURL: "https://api.deepseek.com/beta"}), "deepseek-chat")
	_, _, err := m.convertMessages([]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Complete this sentence."}}, ProviderOptions: deepseekOpt("prefix", true)}})
	var ip *providererrors.InvalidPromptError
	if !errors.As(err, &ip) {
		t.Fatalf("err = %#v, want InvalidPromptError", err)
	}
}

// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > assistant prefix completion > should reject prefix completion on a non-final assistant message
func TestTSPortConvertPrefixOnNonFinalAssistant(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k", BaseURL: "https://api.deepseek.com/beta"}), "deepseek-chat")
	msgs := append(tpcPrefixAssistant(), types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue."}}})
	_, _, err := m.convertMessages(msgs)
	var ip *providererrors.InvalidPromptError
	if !errors.As(err, &ip) {
		t.Fatalf("err = %#v, want InvalidPromptError", err)
	}
}

// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > assistant prefix completion > should reject prefix completion without a beta base URL capability
func TestTSPortConvertPrefixWithoutBeta(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k"}), "deepseek-chat")
	_, _, err := m.convertMessages(tpcPrefixAssistant())
	var uf *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &uf) {
		t.Fatalf("err = %#v, want UnsupportedFunctionalityError", err)
	}
}

// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > tool argument and output serialization resilience > preserves malformed argument replay: %s
func TestTSPortConvertMalformedArgumentReplay(t *testing.T) {
	for _, input := range []string{`{"query":`, `unparseable`} {
		t.Run(input, func(t *testing.T) {
			m := NewLanguageModel(New(Config{APIKey: "k"}), "deepseek-chat")
			msgs, _, err := m.convertMessages([]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Input: input},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			msg := msgs[0]
			if _, ok := msg["reasoning_content"]; ok || msg["role"] != "assistant" || msg["content"] != "" || len(msg) != 3 {
				t.Fatalf("message = %#v", msg)
			}
			calls, _ := msg["tool_calls"].([]map[string]interface{})
			if len(calls) != 1 {
				t.Fatalf("tool_calls = %#v", msg["tool_calls"])
			}
			fn, _ := calls[0]["function"].(map[string]interface{})
			want := `"` + strings.ReplaceAll(input, `"`, `\"`) + `"`
			if calls[0]["id"] != "call-1" || calls[0]["type"] != "function" || fn["name"] != "search" || fn["arguments"] != want || len(fn) != 2 {
				t.Fatalf("tool call = %#v, want arguments %s", calls[0], want)
			}
		})
	}
}

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > doGenerate > text > should reject strict tools on the standard endpoint before fetching
func TestTSPortStrictToolsRejectedStandardEndpoint(t *testing.T) {
	m, calls := tpcModel(t, "")
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tpcHello(), Tools: []types.Tool{{Name: "getWeather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}, Strict: types.BoolPtr(true)}}})
	if err == nil || !strings.Contains(err.Error(), "DeepSeek strict tool calls require a beta base URL ending in `/beta`.") || atomic.LoadInt32(calls) != 0 {
		t.Fatalf("err = %v, calls = %d", err, atomic.LoadInt32(calls))
	}
}

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > doGenerate > text > should reject mixed strict tools in streaming requests
func TestTSPortMixedStrictToolsRejectedStreaming(t *testing.T) {
	m, calls := tpcModel(t, "https://api.deepseek.com/beta")
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	_, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: tpcHello(), Tools: []types.Tool{
		{Name: "strictTool", Parameters: schema, Strict: types.BoolPtr(true)},
		{Name: "nonStrictTool", Parameters: schema},
	}})
	if err == nil || !strings.Contains(err.Error(), "DeepSeek strict mode requires every function tool in the request to set `strict: true`.") || atomic.LoadInt32(calls) != 0 {
		t.Fatalf("err = %v, calls = %d", err, atomic.LoadInt32(calls))
	}
}

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > doGenerate > text > should reject invalid userId %j before making an API request
func TestTSPortInvalidUserID(t *testing.T) {
	for _, tc := range []struct{ userID, msg string }{
		{"", "userId must match /^[a-zA-Z0-9_-]+$/"},
		{"contains space", "userId must match /^[a-zA-Z0-9_-]+$/"},
		{strings.Repeat("a", 513), "userId must be at most 512 characters long"},
	} {
		t.Run(tc.userID[:min(len(tc.userID), 14)], func(t *testing.T) {
			m, calls := tpcModel(t, "")
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tpcHello(), ProviderOptions: deepseekOpt("userId", tc.userID)})
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || ia.Field != "providerOptions" || ia.Message != "invalid deepseek provider options" || ia.Cause == nil || !strings.Contains(ia.Cause.Error(), tc.msg) {
				t.Fatalf("err = %#v", err)
			}
			if atomic.LoadInt32(calls) != 0 {
				t.Fatal("a request was sent")
			}
		})
	}
}

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > doGenerate > assistant prefix completion > should reject prefix completion with the default base URL
func TestTSPortPrefixRejectedDefaultBaseURL(t *testing.T) {
	m, calls := tpcModel(t, "")
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: tpcPrefixAssistant()}})
	if err == nil || !strings.Contains(err.Error(), "DeepSeek assistant prefix completion requires a beta base URL ending in `/beta`.") || atomic.LoadInt32(calls) != 0 {
		t.Fatalf("err = %v, calls = %d", err, atomic.LoadInt32(calls))
	}
}

// TS: packages/deepseek/src/chat/deepseek-prepare-tools.test.ts :: prepareTools > should accept all-strict tools on the beta endpoint
func TestTSPortPrepareToolsAllStrictBeta(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k", BaseURL: "https://api.deepseek.com/beta"}), "deepseek-v4")
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	tools, _, _, err := m.prepareDeepSeekTools([]types.Tool{
		{Name: "firstStrictTool", Parameters: schema, Strict: types.BoolPtr(true)},
		{Name: "secondStrictTool", Parameters: schema, Strict: types.BoolPtr(true)},
	}, types.ToolChoice{})
	if err != nil || len(tools) != 2 {
		t.Fatalf("tools = %#v, err = %v", tools, err)
	}
	for _, tl := range tools {
		if tl["function"].(map[string]interface{})["strict"] != true {
			t.Fatalf("tool = %#v", tl)
		}
	}
}

// TS: packages/deepseek/src/chat/is-deepseek-v4-model.test.ts :: isDeepSeekV4Model > should treat %s as V4
func TestTSPortIsV4ModelAllRows(t *testing.T) {
	for _, id := range []string{"deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4-flash", "deepseek-v4-flash-0731", "deepseek-v4-flash-vision-exp", "deepseek-flash", "deepseek-pro", "deepseek-v5-pro", "deepseek-v10-flash", "deepseek-next", "provider/deepseek-v5-pro"} {
		if !isDeepSeekV4Model(id) {
			t.Errorf("isDeepSeekV4Model(%q) = false", id)
		}
	}
}

// TS: packages/deepseek/src/chat/convert-to-deepseek-chat-messages.test.ts :: convertToDeepSeekChatMessages > preserves prior-turn reasoning and fills absent reasoning for %s
func TestTSPortConvertPreservesPriorTurnReasoning(t *testing.T) {
	for _, modelID := range []string{"deepseek-v5-pro", "deepseek-v10-flash", "deepseek-next"} {
		t.Run(modelID, func(t *testing.T) {
			m := NewLanguageModel(New(Config{APIKey: "k"}), modelID)
			text := func(s string) []types.ContentPart { return []types.ContentPart{types.TextContent{Text: s}} }
			msgs, warnings, err := m.convertMessages([]types.Message{
				{Role: types.RoleUser, Content: text("Hello")},
				{Role: types.RoleAssistant, Content: []types.ContentPart{types.ReasoningContent{Text: "Prior-turn reasoning."}, types.TextContent{Text: "Hi"}}},
				{Role: types.RoleUser, Content: text("Again")},
				{Role: types.RoleAssistant, Content: text("Hello again")},
				{Role: types.RoleUser, Content: text("Continue")},
			})
			if err != nil {
				t.Fatal(err)
			}
			if msgs[1]["reasoning_content"] != "Prior-turn reasoning." || msgs[3]["reasoning_content"] != "" || len(warnings) != 0 {
				t.Fatalf("messages = %#v, warnings = %#v", msgs, warnings)
			}
			if _, ok := msgs[3]["reasoning_content"]; !ok {
				t.Fatal("reasoning_content missing on the second assistant message")
			}
		})
	}
}

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > doGenerate > tool call > json response format > should send correct request body with schema
func TestTSPortChatJSONSchemaRequestBody(t *testing.T) {
	var body map[string]interface{}
	cfg := Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: deepseekRoundTripper(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"x","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"{}"}}]}`))}, nil
	})}}
	m := NewLanguageModel(New(cfg), "deepseek-reasoner")
	schema := `{"type":"object","properties":{"elements":{"type":"array","items":{"type":"object","properties":{"location":{"type":"string"},"temperature":{"type":"number"},"condition":{"type":"string"}},"required":["location","temperature","condition"],"additionalProperties":false}}},"required":["elements"],"additionalProperties":false,"$schema":"http://json-schema.org/draft-07/schema#"}`
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:         tpcHello(),
		ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: json.RawMessage(schema)},
		Tools: []types.Tool{{Name: "weather", Parameters: map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}},
			"required": []interface{}{"location"}, "additionalProperties": false, "$schema": "http://json-schema.org/draft-07/schema#",
		}}},
		ProviderOptions: deepseekOpt("thinking", map[string]interface{}{"type": "enabled"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"messages": []interface{}{
			map[string]interface{}{"role": "system", "content": "Return JSON that conforms to the following schema: " + schema},
			map[string]interface{}{"role": "user", "content": "Hello"},
		},
		"model":           "deepseek-reasoner",
		"response_format": map[string]interface{}{"type": "json_object"},
		"thinking":        map[string]interface{}{"type": "enabled"},
		"tools": []interface{}{map[string]interface{}{"type": "function", "function": map[string]interface{}{
			"name": "weather",
			"parameters": map[string]interface{}{
				"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false,
				"properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}},
				"required":   []interface{}{"location"}, "type": "object",
			},
		}}},
	}
	if !reflect.DeepEqual(body, want) {
		got, _ := json.MarshalIndent(body, "", " ")
		t.Fatalf("body = %s", got)
	}
}
