package anthropic

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of cases of packages/anthropic/src/anthropic-language-model.test.ts.
// Idiom differences that apply to every case: an unset TS field (undefined) is
// a nil pointer or "" in Go, a thrown error is a returned error, and the TS
// test server is an httptest server (r88provaNewServer).

// TS inline snapshots of getModelCapabilities, one table row per case.
func TestTSPortGetModelCapabilities(t *testing.T) {
	type c = ModelCapabilities
	for _, tc := range []struct {
		name  string
		model string
		want  c
	}{
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-opus-4-8
		{"claude-opus-4-8", "claude-opus-4-8", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-fable-5
		{"claude-fable-5", "claude-fable-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, RejectsThinkingDisabled: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-fable-5-1
		{"claude-fable-5-1", "claude-fable-5-1", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsForcedToolUse: true, RejectsSamplingParameters: true, RejectsThinkingDisabled: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-fable-5-2
		{"claude-fable-5-2", "claude-fable-5-2", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsForcedToolUse: true, RejectsSamplingParameters: true, RejectsThinkingDisabled: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-opus-4-7
		{"claude-opus-4-7", "claude-opus-4-7", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-sonnet-5
		{"claude-sonnet-5", "claude-sonnet-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-opus-5
		{"claude-opus-5", "claude-opus-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return current-generation capabilities for an unknown Claude model
		{"unknown claude-future-9", "claude-future-9", c{MaxOutputTokens: 128000, RejectsSamplingParameters: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should match a known model before the forward-compatible fallback
		{"known claude-opus-4-5", "claude-opus-4-5", c{IsKnownModel: true, MaxOutputTokens: 64000, SupportsStructuredOutput: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: claude-opus-5-5 specific behavior > should return capabilities that always use adaptive thinking and reject forced tool use
		{"claude-opus-5-5", "claude-opus-5-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsForcedToolUse: true, RejectsSamplingParameters: true, RejectsThinkingDisabled: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: claude-sonnet-5-5 specific behavior > should return capabilities that reject disabled thinking and forced tool use
		{"claude-sonnet-5-5", "claude-sonnet-5-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsForcedToolUse: true, RejectsSamplingParameters: true, RejectsThinkingDisabled: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsBetweenToolsThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: claude-haiku-5-5 specific behavior > should return known capabilities that allow disabling thinking up to high effort
		{"claude-haiku-5-5", "claude-haiku-5-5", c{IsKnownModel: true, MaxOutputTokens: 128000, RejectsBudgetThinking: true, RejectsSamplingParameters: true, RejectsThinkingDisabledAboveHighEffort: true, SupportsAdaptiveThinking: true, SupportsStructuredOutput: true, SupportsXHighEffort: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetModelCapabilities(tc.model); got != tc.want {
				t.Errorf("GetModelCapabilities(%q) = %+v, want %+v", tc.model, got, tc.want)
			}
		})
	}
}

// The two TS cases below assert only three flags; the rest of the snapshot is not part of them.
func TestTSPortGetModelCapabilitiesFourSixFlags(t *testing.T) {
	for _, tc := range []struct{ name, model string }{
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-opus-4-6
		{"claude-opus-4-6", "claude-opus-4-6"},
		// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should return correct capabilities for claude-sonnet-4-6
		{"claude-sonnet-4-6", "claude-sonnet-4-6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps := GetModelCapabilities(tc.model)
			if caps.RejectsSamplingParameters || caps.SupportsXHighEffort || !caps.SupportsAdaptiveThinking {
				t.Errorf("caps = %+v, want rejectsSamplingParameters=false supportsXhighEffort=false supportsAdaptiveThinking=true", caps)
			}
		})
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: getModelCapabilities > should recognize the Vertex model ID %s
func TestTSPortGetModelCapabilitiesVertexIDs(t *testing.T) {
	for _, tc := range []struct {
		model string
		max   int
	}{{"claude-sonnet-4@20250514", 64000}, {"claude-opus-4@20250514", 32000}} {
		t.Run(tc.model, func(t *testing.T) {
			caps := GetModelCapabilities(tc.model)
			if !caps.IsKnownModel || caps.MaxOutputTokens != tc.max {
				t.Errorf("caps = %+v, want isKnownModel with maxOutputTokens %d", caps, tc.max)
			}
		})
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doGenerate > agent skills > should throw when a custom skill provider reference does not include anthropic
func TestTSPortCustomSkillReferenceWithoutAnthropic(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	_, err := r88provaModel(t, s, "claude-3-haiku-20240307").DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{r88provaUserHello()}},
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{
			"container": map[string]interface{}{"skills": []interface{}{
				map[string]interface{}{"type": "custom", "providerReference": map[string]interface{}{"openai": "skill_abc"}},
			}},
		}},
	})
	var refErr *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &refErr) {
		t.Fatalf("err = %v (%T), want *NoSuchProviderReferenceError", err, err)
	}
	if len(s.bodies) != 0 {
		t.Errorf("%d requests were sent", len(s.bodies))
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doGenerate > on-demand compaction > should reject compaction together with context management
func TestTSPortCompactionWithContextManagementRejected(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	_, err := r88provaModel(t, s, "claude-3-haiku-20240307").DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{r88provaUserHello()}},
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{
			"compaction":        map[string]interface{}{"type": "summarize"},
			"contextManagement": map[string]interface{}{"edits": []interface{}{map[string]interface{}{"type": "clear_tool_uses_20250919"}}},
		}},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "providerOptions" ||
		ia.Message != "Anthropic provider options `compaction` and `contextManagement` cannot be used together." {
		t.Fatalf("err = %#v", err)
	}
	if len(s.bodies) != 0 {
		t.Errorf("%d requests were sent", len(s.bodies))
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doGenerate > reasoning (thinking disabled) > should not strip temperature / topP / topK when thinking is disabled
func TestTSPortThinkingDisabledKeepsSamplingParameters(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	temp, maxTok, topK := 0.5, 100, 5 // TS passes topK 0.1; Go TopK is an int, so 5 stands in and the top_k value 0.1 is not asserted
	res, err := r88provaModel(t, s, "claude-sonnet-4-5").DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:      types.Prompt{Messages: []types.Message{r88provaUserHello()}},
		Temperature: &temp, MaxTokens: &maxTok, TopK: &topK,
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"thinking": map[string]interface{}{"type": "disabled"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := s.bodies[0]
	if r88provaJSON(body["thinking"]) != `{"type":"disabled"}` || body["temperature"] != 0.5 || body["top_k"] != float64(5) {
		t.Errorf("body = %v", body)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doGenerate > should send the model id and settings
func TestTSPortSendsModelIDAndSettings(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	temp, maxTok, topK, fp := 0.5, 100, 5, 0.15 // topK: TS 0.1, Go int 5 (top_k 0.1 is not asserted)
	res, err := r88provaModel(t, s, "claude-3-haiku-20240307").DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:      types.Prompt{Messages: []types.Message{r88provaUserHello()}},
		Temperature: &temp, MaxTokens: &maxTok, TopK: &topK, StopSequences: []string{"abc", "def"}, FrequencyPenalty: &fp,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"max_tokens":100,"messages":[{"content":[{"text":"Hello","type":"text"}],"role":"user"}],"model":"claude-3-haiku-20240307","stop_sequences":["abc","def"],"temperature":0.5,"top_k":5}`
	if got := r88provaJSON(s.bodies[0]); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Type != "unsupported" || res.Warnings[0].Feature != "frequencyPenalty" {
		t.Errorf("warnings = %+v", res.Warnings)
	}
}

type tsTransformSpy struct {
	mu      sync.Mutex
	bodies  []map[string]interface{}
	streams []bool
}

func (s *tsTransformSpy) fn(body map[string]interface{}, stream bool) map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies = append(s.bodies, body)
	s.streams = append(s.streams, stream)
	out := map[string]interface{}{}
	for k, v := range body {
		out[k] = v
	}
	out["custom_field"] = "added-by-transform"
	return out
}

func tsTransformCheck(t *testing.T, spy *tsTransformSpy, srv *r88provaServer, wantStream bool) {
	t.Helper()
	// The TS second argument is a Set of betas; Go passes the stream flag.
	if len(spy.bodies) != 1 || spy.streams[0] != wantStream {
		t.Fatalf("transform called %d times (stream=%v)", len(spy.bodies), spy.streams)
	}
	b := spy.bodies[0]
	if b["model"] != "claude-3-haiku-20240307" || r88provaJSON(b["messages"]) != `[{"content":[{"text":"Hello","type":"text"}],"role":"user"}]` {
		t.Errorf("transform input = %v", b)
	}
	if wantStream && b["stream"] != true {
		t.Errorf("transform input stream = %v", b["stream"])
	}
	if len(srv.bodies) != 1 || srv.bodies[0]["custom_field"] != "added-by-transform" {
		t.Errorf("sent body = %v", srv.bodies)
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > transformRequestBody > should transform request body in doGenerate when transformRequestBody is provided
func TestTSPortTransformRequestBodyDoGenerate(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	spy := &tsTransformSpy{}
	m, err := New(Config{APIKey: "k", BaseURL: s.srv.URL, TransformRequestBody: spy.fn}).LanguageModel("claude-3-haiku-20240307")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{r88provaUserHello()}}}); err != nil {
		t.Fatal(err)
	}
	tsTransformCheck(t, spy, s, false)
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > transformRequestBody > should transform request body in doStream when transformRequestBody is provided
func TestTSPortTransformRequestBodyDoStream(t *testing.T) {
	s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
	spy := &tsTransformSpy{}
	m, err := New(Config{APIKey: "k", BaseURL: s.srv.URL, TransformRequestBody: spy.fn}).LanguageModel("claude-3-haiku-20240307")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{r88provaUserHello()}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r88provaDrain(stream); err != nil {
		t.Fatal(err)
	}
	tsTransformCheck(t, spy, s, true)
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > named tool choice with inline tools (%s) > $name > should reject conflicting additions before sending a request for $modelId via $source
func TestTSPortInlineToolConflictingAdditionsRejected(t *testing.T) {
	selectedMap := map[string]interface{}{"type": "function", "name": "selected", "inputSchema": map[string]interface{}{"type": "object"}}
	selectedTool := types.Tool{Name: "selected", Parameters: map[string]interface{}{"type": "object"}}
	thinking := map[string]interface{}{"type": "enabled", "budgetTokens": 1024}
	inlineTools := []map[string]interface{}{
		r88provaCopyMap(selectedMap, map[string]interface{}{"name": "other"}),
		{"type": "provider", "id": "anthropic.web_search_20250305", "name": "web_search", "args": map[string]interface{}{}},
		{"type": "provider", "id": "anthropic.web_fetch_20250910", "name": "web_fetch", "args": map[string]interface{}{}},
		{"type": "provider", "id": "anthropic.web_search_20250305", "name": "selected", "args": map[string]interface{}{}},
	}
	for _, method := range []string{"generate", "stream"} {
		for _, inline := range inlineTools {
			for _, tc := range []struct{ model, source string }{
				{"claude-haiku-4-5", "providerOptions"}, {"claude-haiku-4-5", "reasoning"}, {"claude-opus-5-5", "model"}, {"claude-haiku-4-5", "inlineOnly"},
			} {
				name := method + "/" + inline["name"].(string) + "/" + tc.model + "/" + tc.source
				t.Run(name, func(t *testing.T) {
					msgs := []types.Message{r88provaUserHello(), r88provaInlineChange(inline)}
					if tc.source != "providerOptions" {
						msgs = append(msgs, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "OK."}}}, r88provaUserHello())
					}
					opts := &provider.GenerateOptions{Prompt: types.Prompt{Messages: msgs}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "selected"}}
					if tc.source != "inlineOnly" {
						opts.Tools = []types.Tool{selectedTool}
					}
					switch tc.source {
					case "reasoning":
						low := types.ReasoningLow
						opts.Reasoning = &low
					case "model":
					default:
						opts.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"thinking": thinking}}
					}
					body, err := r88provaRequestBody(t, tc.model, method, opts)
					var ia *providererrors.InvalidArgumentError
					if !errors.As(err, &ia) {
						t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
					}
					if body != nil {
						t.Error("a request was sent")
					}
				})
			}
		}
	}
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > named tool choice with inline tools (%s) > JSON response tool (thinking %s) > should reject conflicting inline tools with $choice choice, providerAlias=$providerAlias and reuseSelectedName=$reuseSelectedName before sending a request
func TestTSPortInlineToolJSONResponseToolConflictsRejected(t *testing.T) {
	selectedTool := types.Tool{Name: "selected", Parameters: map[string]interface{}{"type": "object"}}
	thinking := map[string]interface{}{"type": "enabled", "budgetTokens": 1024}
	providerTool := map[string]interface{}{"type": "provider", "id": "anthropic.web_fetch_20250910", "name": "selected", "args": map[string]interface{}{}}
	format := &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
	for _, method := range []string{"generate", "stream"} {
		for _, useThinking := range []bool{false, true} {
			for _, tc := range []struct {
				choice                   string
				providerAlias, reuseName bool
			}{{"tool", false, false}, {"none", false, false}, {"tool", true, false}, {"tool", false, true}, {"tool", true, true}} {
				name := strings.Join([]string{method, map[bool]string{false: "nothinking", true: "thinking"}[useThinking], tc.choice, map[bool]string{false: "noalias", true: "alias"}[tc.providerAlias], map[bool]string{false: "newname", true: "reuse"}[tc.reuseName]}, "/")
				t.Run(name, func(t *testing.T) {
					inline := r88provaCopyMap(providerTool, nil)
					switch {
					case tc.reuseName:
						inline["id"], inline["name"] = "anthropic.web_search_20250305", "selected"
					case tc.providerAlias:
						inline["name"] = "other"
					default:
						inline["name"] = "web_fetch"
					}
					declared := selectedTool
					if tc.providerAlias {
						declared = types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_fetch_20250910", Name: "selected", ProviderArgs: map[string]interface{}{}}
					}
					choice := types.ToolChoice{Type: types.ToolChoiceType(tc.choice)}
					if tc.choice == "tool" {
						choice.ToolName = "selected"
					}
					po := map[string]interface{}{"structuredOutputMode": "jsonTool"}
					if useThinking {
						po["thinking"] = thinking
					}
					body, err := r88provaRequestBody(t, "claude-opus-4-6", method, &provider.GenerateOptions{
						Prompt: types.Prompt{Messages: []types.Message{r88provaUserHello(), r88provaInlineChange(inline)}},
						Tools:  []types.Tool{declared}, ToolChoice: choice, ResponseFormat: format,
						ProviderOptions: map[string]interface{}{"anthropic": po},
					})
					var ia *providererrors.InvalidArgumentError
					if !errors.As(err, &ia) {
						t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
					}
					if body != nil {
						t.Error("a request was sent")
					}
				})
			}
		}
	}
}
