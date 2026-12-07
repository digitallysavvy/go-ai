package subquadratic

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports TS packages/subquadratic/src/subquadratic-chat-language-model.test.ts
// (5af5999435) with its fixtures in testdata/. Request bodies are compared
// byte for byte (Go's encoder writes map keys sorted).

const (
	r112subqBodyHead = `{"messages":[{"content":"What is 17*23? Reply with only the number.","role":"user"}],"model":"subq-savant-1.4"`
	r112subqBodyBase = r112subqBodyHead + `}`
)

func r112subqTools() []types.Tool {
	var tools []types.Tool
	for _, name := range []string{"weather", "time"} {
		tools = append(tools, types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}})
	}
	return tools
}

func r112subqToolWire(name string) string {
	return `{"function":{"name":"` + name + `","parameters":{"properties":{},"type":"object"}},"type":"function"}`
}

// r112subqPrepare is the TS `prepare` helper: one generate call, the raw body
// and the warnings.
func r112subqPrepare(t *testing.T, opts *provider.GenerateOptions) (string, []types.Warning) {
	t.Helper()
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), opts)
	if err != nil {
		t.Fatal(err)
	}
	return s.only(t).raw, res.Warnings
}

// TS "request body > omits a temperature other than 1 with a warning and keeps 1".
func TestR112subqChatOmitsTemperatureOtherThanOne(t *testing.T) {
	body, warnings := r112subqPrepare(t, &provider.GenerateOptions{Temperature: r112subqFloat(0.2)})
	if body != r112subqBodyBase {
		t.Fatalf("body %s", body)
	}
	want := []types.Warning{{Type: "unsupported", Feature: "temperature", Details: "SubQ only supports a temperature of 1. temperature is omitted."}}
	if !reflect.DeepEqual(warnings, want) {
		t.Fatalf("warnings %+v", warnings)
	}

	body, warnings = r112subqPrepare(t, &provider.GenerateOptions{Temperature: r112subqFloat(1)})
	if body != r112subqBodyHead+`,"temperature":1}` || len(warnings) != 0 {
		t.Fatalf("kept: body %s warnings %+v", body, warnings)
	}
}

// TS "request body > maps reasoning %s to effort %s" (7 rows).
func TestR112subqChatMapsReasoningToEffort(t *testing.T) {
	for _, c := range []struct{ reasoning, effort string }{
		{"minimal", "low"}, {"low", "low"}, {"medium", "high"}, {"high", "high"},
		{"xhigh", "max"}, {"max", "max"}, {"none", "low"},
	} {
		t.Run(c.reasoning, func(t *testing.T) {
			body, warnings := r112subqPrepare(t, &provider.GenerateOptions{Reasoning: r112subqLevel(types.ReasoningLevel(c.reasoning))})
			if want := r112subqBodyHead + `,"reasoning_effort":"` + c.effort + `"}`; body != want {
				t.Fatalf("body %s", body)
			}
			var want []types.Warning
			if c.reasoning != c.effort {
				want = []types.Warning{{Type: "compatibility", Feature: "reasoning", Details: `reasoning "` + c.reasoning + `" is not directly supported by this model. mapped to effort "` + c.effort + `".`}}
			}
			if !reflect.DeepEqual(warnings, want) {
				t.Fatalf("warnings %+v", warnings)
			}
		})
	}
}

// TS "request body > omits reasoning effort by default and sends the provider
// option unchanged".
func TestR112subqChatOmitsReasoningEffortByDefaultAndSendsProviderOption(t *testing.T) {
	body, _ := r112subqPrepare(t, &provider.GenerateOptions{})
	if body != r112subqBodyBase {
		t.Fatalf("default body %s", body)
	}
	body, warnings := r112subqPrepare(t, &provider.GenerateOptions{
		Reasoning:       r112subqLevel(types.ReasoningMax),
		ProviderOptions: map[string]interface{}{"subquadratic": map[string]interface{}{"reasoningEffort": "medium"}},
	})
	if body != r112subqBodyHead+`,"reasoning_effort":"medium"}` || len(warnings) != 0 {
		t.Fatalf("option body %s warnings %+v", body, warnings)
	}
	// The other compat options and unknown keys are forwarded unchanged.
	body, _ = r112subqPrepare(t, &provider.GenerateOptions{
		ProviderOptions: map[string]interface{}{"subquadratic": map[string]interface{}{"user": "u1", "textVerbosity": "low", "top_k": 5}},
	})
	if body != r112subqBodyHead+`,"top_k":5,"user":"u1","verbosity":"low"}` {
		t.Fatalf("options body %s", body)
	}
}

// TS "request body > keeps auto and none tool choice unchanged".
func TestR112subqChatKeepsAutoAndNoneToolChoice(t *testing.T) {
	for _, choice := range []types.ToolChoiceType{types.ToolChoiceAuto, types.ToolChoiceNone} {
		body, warnings := r112subqPrepare(t, &provider.GenerateOptions{Tools: r112subqTools(), ToolChoice: types.ToolChoice{Type: choice}})
		want := r112subqBodyHead + `,"tool_choice":"` + string(choice) + `","tools":[` + r112subqToolWire("weather") + `,` + r112subqToolWire("time") + `]}`
		if body != want || len(warnings) != 0 {
			t.Fatalf("%s: body %s warnings %+v", choice, body, warnings)
		}
	}
}

// TS "request body > sends required tool choice as auto with a warning".
func TestR112subqChatSendsRequiredToolChoiceAsAuto(t *testing.T) {
	body, warnings := r112subqPrepare(t, &provider.GenerateOptions{Tools: r112subqTools(), ToolChoice: types.ToolChoice{Type: types.ToolChoiceRequired}})
	want := r112subqBodyHead + `,"tool_choice":"auto","tools":[` + r112subqToolWire("weather") + `,` + r112subqToolWire("time") + `]}`
	if body != want {
		t.Fatalf("body %s", body)
	}
	wantWarnings := []types.Warning{{Type: "unsupported", Feature: "toolChoice", Details: "toolChoice 'required' is not supported by this model because it does not return forced tool calls as tool calls. " +
		"Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made."}}
	if !reflect.DeepEqual(warnings, wantWarnings) {
		t.Fatalf("warnings %+v", warnings)
	}
}

// TS "request body > sends only the named tool with auto tool choice and a warning".
func TestR112subqChatSendsOnlyNamedToolWithAuto(t *testing.T) {
	body, warnings := r112subqPrepare(t, &provider.GenerateOptions{Tools: r112subqTools(), ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "time"}})
	if want := r112subqBodyHead + `,"tool_choice":"auto","tools":[` + r112subqToolWire("time") + `]}`; body != want {
		t.Fatalf("body %s", body)
	}
	wantWarnings := []types.Warning{{Type: "unsupported", Feature: "toolChoice", Details: "toolChoice 'tool' is not supported by this model because it does not return forced tool calls as tool calls. " +
		"Only the 'time' tool is sent with 'auto' tool choice. Instruct the model to use the tool in the prompt and verify that a tool call was made."}}
	if !reflect.DeepEqual(warnings, wantWarnings) {
		t.Fatalf("warnings %+v", warnings)
	}
}

// TS "request body > sends a strict JSON schema response format".
func TestR112subqChatSendsStrictJSONSchemaResponseFormat(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"number"}},"required":["answer"],"additionalProperties":false}`)
	body, _ := r112subqPrepare(t, &provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: schema}})
	want := r112subqBodyHead + `,"response_format":{"json_schema":{"name":"response","schema":{"type":"object","properties":{"answer":{"type":"number"}},"required":["answer"],"additionalProperties":false},"strict":true},"type":"json_schema"}}`
	if body != want {
		t.Fatalf("body %s", body)
	}
}

// TS "response > returns content, reasoning, and usage from a generate response".
func TestR112subqChatReturnsContentReasoningAndUsage(t *testing.T) {
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "391" || len(res.Content) != 1 {
		t.Fatalf("text %q content %+v", res.Text, res.Content)
	}
	if r, ok := res.Content[0].(types.ReasoningContent); !ok || r.Text != "17*23 = 391." || len(r.ProviderMetadata) != 0 {
		t.Fatalf("reasoning %+v", res.Content[0])
	}
	if res.FinishReason != types.FinishReasonStop {
		t.Fatalf("finish %v", res.FinishReason)
	}
	u := res.Usage
	if *u.InputTokens != 114 || u.InputDetails == nil || *u.InputDetails.NoCacheTokens != 114 || *u.InputDetails.CacheReadTokens != 0 ||
		*u.OutputTokens != 10 || *u.OutputDetails.TextTokens != 3 || *u.OutputDetails.ReasoningTokens != 7 {
		t.Fatalf("usage %+v %+v %+v", u, u.InputDetails, u.OutputDetails)
	}
	if want := r112subqFixtureJSON(t, "chat-completion.json")["usage"]; !reflect.DeepEqual(u.Raw, want) {
		t.Fatalf("raw usage %v", u.Raw)
	}
}

// TS "response > counts cached tokens as part of the prompt tokens".
func TestR112subqChatCountsCachedTokensInPromptTokens(t *testing.T) {
	fixture := r112subqFixtureJSON(t, "chat-completion.json")
	fixture["usage"] = map[string]interface{}{
		"prompt_tokens": 7242, "completion_tokens": 25, "total_tokens": 7267,
		"prompt_tokens_details":     map[string]interface{}{"cached_tokens": 7168},
		"completion_tokens_details": map[string]interface{}{"reasoning_tokens": 22},
	}
	s := r112subqChatServer(t, r112subqJSONString(t, fixture))
	res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	u := res.Usage
	if *u.InputTokens != 7242 || *u.InputDetails.NoCacheTokens != 74 || *u.InputDetails.CacheReadTokens != 7168 ||
		*u.OutputTokens != 25 || *u.OutputDetails.TextTokens != 3 || *u.OutputDetails.ReasoningTokens != 22 {
		t.Fatalf("usage %+v %+v %+v", u, u.InputDetails, u.OutputDetails)
	}
}

// TS "response > streams reasoning, text, and usage and requests stream usage".
func TestR112subqChatStreamsReasoningTextAndUsage(t *testing.T) {
	s := r112subqStreamServer(t, string(r112subqFixture(t, "chat-completion-stream.txt")))
	stream, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt(r112subqQuestion)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	chunks := r112subqDrain(t, stream)

	if want := r112subqBodyHead + `,"stream":true,"stream_options":{"include_usage":true}}`; s.only(t).raw != want {
		t.Fatalf("body %s", s.only(t).raw)
	}
	var deltas [][2]string
	var finish *provider.StreamChunk
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeReasoning:
			deltas = append(deltas, [2]string{"reasoning-delta", c.Reasoning})
		case provider.ChunkTypeText:
			deltas = append(deltas, [2]string{"text-delta", c.Text})
		case provider.ChunkTypeFinish:
			finish = c
		}
	}
	if want := [][2]string{{"reasoning-delta", "17*23 = 391."}, {"text-delta", "391"}}; !reflect.DeepEqual(deltas, want) {
		t.Fatalf("deltas %v", deltas)
	}
	if finish == nil || finish.FinishReason != types.FinishReasonStop {
		t.Fatalf("finish %+v", finish)
	}
	u := finish.Usage
	if u == nil || *u.InputTokens != 113 || *u.InputDetails.NoCacheTokens != 113 || *u.InputDetails.CacheReadTokens != 0 ||
		*u.OutputTokens != 10 || *u.OutputDetails.TextTokens != 3 || *u.OutputDetails.ReasoningTokens != 7 {
		t.Fatalf("usage %+v", u)
	}
}

func r112subqEncryptedTrace(t *testing.T) string {
	t.Helper()
	m := r112subqFixtureJSON(t, "chat-completion-encrypted-reasoning.json")
	return m["choices"].([]interface{})[0].(map[string]interface{})["message"].(map[string]interface{})["reasoning"].(string)
}

// TS "response > returns an encrypted reasoning trace as provider metadata".
func TestR112subqChatReturnsEncryptedReasoningAsProviderMetadata(t *testing.T) {
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion-encrypted-reasoning.json")))
	res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "391" || len(res.Content) != 1 {
		t.Fatalf("text %q content %+v", res.Text, res.Content)
	}
	r, ok := res.Content[0].(types.ReasoningContent)
	if !ok || r.Text != "" {
		t.Fatalf("reasoning %+v", res.Content[0])
	}
	if want := `{"subquadratic":{"encryptedContent":"` + r112subqEncryptedTrace(t) + `"}}`; string(r.ProviderMetadata) != want {
		t.Fatalf("metadata %s", r.ProviderMetadata)
	}
	if u := res.Usage; *u.OutputTokens != 10 || *u.OutputDetails.TextTokens != 3 || *u.OutputDetails.ReasoningTokens != 7 {
		t.Fatalf("usage %+v", u.OutputDetails)
	}
}

// TS "response > streams an encrypted reasoning trace %s as provider metadata".
func TestR112subqChatStreamsEncryptedReasoningAsProviderMetadata(t *testing.T) {
	fixture := string(r112subqFixture(t, "chat-completion-encrypted-reasoning-stream.txt"))
	i := strings.Index(fixture, `"reasoning":"rt1.`)
	j := i + len(`"reasoning":"`)
	trace := fixture[j : j+strings.Index(fixture[j:], `"`)]
	split := strings.Replace(fixture,
		`"delta":{"content":"391","reasoning":"`+trace+`"},"finish_reason":"stop"`,
		`"delta":{"reasoning":"`+trace[:9]+`"},"finish_reason":null,"logprobs":null}]}`+"\n\n"+
			`data: {"id":"chatcmpl-split","object":"chat.completion.chunk","created":1796072231,"model":"subq-savant-1.4","choices":[{"index":0,"delta":{"content":"391","reasoning":"`+trace[9:]+`"},"finish_reason":"stop"`, 1)
	for _, c := range []struct {
		name   string
		chunks int
		body   string
	}{{"in one chunk", 1, fixture}, {"split across chunks", 2, split}} {
		t.Run(c.name, func(t *testing.T) {
			if n := strings.Count(c.body, `"reasoning":"`); n != c.chunks {
				t.Fatalf("fixture has %d reasoning chunks, want %d", n, c.chunks)
			}
			s := r112subqStreamServer(t, c.body)
			stream, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt(r112subqQuestion)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			var reasoning []string
			var texts []string
			for _, chunk := range r112subqDrain(t, stream) {
				switch chunk.Type {
				case provider.ChunkTypeReasoningStart:
					reasoning = append(reasoning, "start "+chunk.ID+" "+string(chunk.ProviderMetadata))
				case provider.ChunkTypeReasoning:
					reasoning = append(reasoning, "delta "+chunk.Reasoning)
				case provider.ChunkTypeReasoningEnd:
					reasoning = append(reasoning, "end "+chunk.ID+" "+string(chunk.ProviderMetadata))
				case provider.ChunkTypeText:
					texts = append(texts, chunk.Text)
				}
			}
			want := []string{"start reasoning-0 ", `end reasoning-0 {"subquadratic":{"encryptedContent":"` + trace + `"}}`}
			if !reflect.DeepEqual(reasoning, want) {
				t.Fatalf("reasoning parts %q", reasoning)
			}
			if !reflect.DeepEqual(texts, []string{"391"}) {
				t.Fatalf("text deltas %q", texts)
			}
		})
	}
}

// TS "response > sends an encrypted reasoning trace back as reasoning_content".
func TestR112subqChatSendsEncryptedReasoningBackAsReasoningContent(t *testing.T) {
	trace := r112subqEncryptedTrace(t)
	prompt := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: r112subqQuestion}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ReasoningContent{Text: "", ProviderOptions: map[string]interface{}{"subquadratic": map[string]interface{}{"encryptedContent": trace}}},
			types.TextContent{Text: "391"},
		}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "And 17*24?"}}},
	}}
	body, _ := r112subqPrepare(t, &provider.GenerateOptions{Prompt: prompt})
	want := `{"messages":[{"content":"What is 17*23? Reply with only the number.","role":"user"},` +
		`{"content":"391","reasoning_content":"` + trace + `","role":"assistant"},` +
		`{"content":"And 17*24?","role":"user"}],"model":"subq-savant-1.4"}`
	if body != want {
		t.Fatalf("body %s", body)
	}
	// The caller's prompt is not modified.
	if rc := prompt.Messages[1].Content[0].(types.ReasoningContent); rc.Text != "" {
		t.Fatalf("caller reasoning text changed to %q", rc.Text)
	}
}

// TS "response > restores the endpoint, authentication, and request transforms
// across workflow serialization". The Go API key is not serialized (known
// difference), so the restored model reads SUBQUADRATIC_API_KEY again.
func TestR112subqChatRestoresAcrossSerialization(t *testing.T) {
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	cfg := Config{BaseURL: s.URL, APIKey: r112subqKey, Headers: map[string]string{"x-custom": "value", "Authorization": "Bearer from-header"}}
	model, err := New(cfg).LanguageModel("subq-savant-1.4")
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := provider.SerializeModel(model)
	if err != nil {
		t.Fatal(err)
	}
	if serialized.Provider != "subquadratic.chat" || serialized.ModelID != "subq-savant-1.4" {
		t.Fatalf("serialized %+v", serialized)
	}
	encoded := r112subqJSONString(t, serialized)
	if strings.Contains(encoded, r112subqKey) || strings.Contains(encoded, "from-header") || strings.Contains(strings.ToLower(encoded), "apikey") {
		t.Fatalf("credential serialized: %s", encoded)
	}
	if serialized.Config["baseURL"] != s.URL {
		t.Fatalf("config %v", serialized.Config)
	}

	t.Setenv("SUBQUADRATIC_API_KEY", "env-key")
	restored, err := provider.DeserializeModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Provider() != "subquadratic.chat" || restored.ModelID() != "subq-savant-1.4" {
		t.Fatalf("restored %s %s", restored.Provider(), restored.ModelID())
	}
	res, err := r112subqGenerate(t, restored, &provider.GenerateOptions{Temperature: r112subqFloat(0.2), Reasoning: r112subqLevel(types.ReasoningMedium)})
	if err != nil {
		t.Fatal(err)
	}
	req := s.only(t)
	if req.path != "/chat/completions" || req.headers.Get("Authorization") != "Bearer env-key" || req.headers.Get("x-custom") != "value" {
		t.Fatalf("restored request %s %v", req.path, req.headers)
	}
	if want := r112subqBodyHead + `,"reasoning_effort":"high"}`; req.raw != want {
		t.Fatalf("body %s", req.raw)
	}
	if *res.Usage.InputTokens != 114 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

// TS "response > surfaces OpenAI-style error messages".
func TestR112subqChatSurfacesOpenAIStyleErrorMessages(t *testing.T) {
	s := r112subqNewServer(t, 400, "application/json", `{"error":{"message":"'temperature' must be 1.","type":"invalid_request_error","code":"unsupported_value","param":"temperature"}}`)
	_, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{})
	var apiErr *providererrors.ProviderError
	if !errors.As(err, &apiErr) || apiErr.Message != "'temperature' must be 1." || apiErr.StatusCode != 400 {
		t.Fatalf("err %#v", err)
	}
}
