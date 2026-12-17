package moonshot

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type tpcServer struct {
	srv   *httptest.Server
	calls atomic.Int32
	auth  chan http.Header
}

func newTPCServer(t *testing.T) *tpcServer {
	t.Helper()
	s := &tpcServer{auth: make(chan http.Header, 4)}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		s.auth <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *tpcServer) model(t *testing.T, id string) provider.LanguageModel {
	t.Helper()
	m, err := New(Config{APIKey: "k", BaseURL: s.srv.URL}).LanguageModel(id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func tpcHello() types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}
}

func tpcInvalidOptions(t *testing.T, err error) {
	t.Helper()
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "providerOptions" || ia.Message != "invalid moonshotai provider options" {
		t.Fatalf("err = %#v, want InvalidArgumentError providerOptions \"invalid moonshotai provider options\"", err)
	}
}

// TS: packages/moonshotai/src/moonshotai-chat-language-model.test.ts :: doGenerate > Partial Mode > should reject Partial Mode with JSON object response format before the API call
func TestTSPortMoonshotPartialJSONObjectRejectedBeforeCall(t *testing.T) {
	s := newTPCServer(t)
	_, err := s.model(t, "kimi-k3").DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "{"}},
			ProviderOptions: map[string]interface{}{"moonshotai": map[string]interface{}{"partial": true}}}}},
		ResponseFormat: &provider.ResponseFormat{Type: "json"},
	})
	if err == nil || !strings.Contains(err.Error(), "Moonshot AI Partial Mode cannot be combined with JSON object response format.") || s.calls.Load() != 0 {
		t.Fatalf("err = %v, calls = %d", err, s.calls.Load())
	}
}

// TS: packages/moonshotai/src/moonshotai-chat-language-model.test.ts :: doGenerate > provider options passthrough > should reject invalid predicted content before making a request
func TestTSPortMoonshotRejectsInvalidPrediction(t *testing.T) {
	for _, prediction := range []map[string]interface{}{
		{"type": "text", "content": "Hello, world!"},
		{"type": "content", "content": []interface{}{map[string]interface{}{"type": "image", "text": "Hello, world!"}}},
		{"type": "content", "content": 123},
	} {
		s := newTPCServer(t)
		_, err := s.model(t, "kimi-k3").DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          tpcHello(),
			ProviderOptions: map[string]interface{}{"moonshotai": map[string]interface{}{"prediction": prediction}},
		})
		tpcInvalidOptions(t, err)
		if s.calls.Load() != 0 {
			t.Fatalf("prediction %v sent %d requests", prediction, s.calls.Load())
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-chat-language-model.test.ts :: doGenerate > logprobs > should reject invalid topLogprobs value %s
func TestTSPortMoonshotRejectsInvalidTopLogprobs(t *testing.T) {
	for _, v := range []float64{-1, 1.5, 21} {
		s := newTPCServer(t)
		_, err := s.model(t, "moonshot-v1-8k").DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          tpcHello(),
			ProviderOptions: map[string]interface{}{"moonshotai": map[string]interface{}{"topLogprobs": v}},
		})
		tpcInvalidOptions(t, err)
		if s.calls.Load() != 0 {
			t.Fatalf("topLogprobs %v sent %d requests", v, s.calls.Load())
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-chat-language-model.test.ts :: doGenerate > supportedUrls > should natively support ms:// file references
func TestTSPortMoonshotSupportedURLsMsReferences(t *testing.T) {
	s := newTPCServer(t)
	got := s.model(t, "kimi-k3").(*LanguageModel).SupportedURLs()
	want := map[string][]string{"image/*": {`^ms://`}, "video/*": {`^ms://`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("supported urls = %v", got)
	}
}

// TS: packages/moonshotai/src/moonshotai-chat-language-model.test.ts :: doGenerate > errors > should reject unsupported media before sending a request
func TestTSPortMoonshotRejectsUnsupportedMediaBeforeRequest(t *testing.T) {
	s := newTPCServer(t)
	_, err := s.model(t, "kimi-k3").DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{MediaType: "image/svg+xml", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("<svg></svg>")}}}},
	}}})
	if !providererrors.IsUnsupportedFunctionalityError(err) || s.calls.Load() != 0 {
		t.Fatalf("err = %v, calls = %d", err, s.calls.Load())
	}
}

func tpcTools() []types.Tool {
	return []types.Tool{{Name: "testFunction", Description: "Test function", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}}
}

// TS: packages/moonshotai/src/moonshotai-prepare-tools.test.ts :: prepareTools > should omit required tool choice and warn for %s
func TestTSPortMoonshotOmitsRequiredToolChoice(t *testing.T) {
	for _, id := range []string{"kimi-k2.6", "kimi-k2.7-code", "kimi-k2.7-code-highspeed"} {
		_, choice, warnings, err := prepareMoonshotTools(tpcTools(), types.ToolChoice{Type: types.ToolChoiceRequired}, true, id)
		if err != nil || choice != nil {
			t.Fatalf("%s: choice = %v err = %v", id, choice, err)
		}
		details := `Moonshot AI rejects required tool choice for this model. The setting has been omitted; use "auto" or select a specific tool instead.`
		if len(warnings) != 1 || warnings[0].Type != "unsupported" || warnings[0].Feature != `tool choice "required" for model "`+id+`"` || warnings[0].Details != details {
			t.Fatalf("%s: warnings = %+v", id, warnings)
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-prepare-tools.test.ts :: prepareTools > should preserve required tool choice for %s
func TestTSPortMoonshotPreservesRequiredToolChoice(t *testing.T) {
	for _, id := range []string{"kimi-k3", "custom-kimi-model"} {
		_, choice, warnings, err := prepareMoonshotTools(tpcTools(), types.ToolChoice{Type: types.ToolChoiceRequired}, true, id)
		if err != nil || choice != "required" || len(warnings) != 0 {
			t.Fatalf("%s: choice = %v warnings = %+v err = %v", id, choice, warnings, err)
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-prepare-tools.test.ts :: prepareTools > should preserve tool choice %j for unsupported required-tool-choice models
func TestTSPortMoonshotPreservesOtherToolChoices(t *testing.T) {
	cases := []struct {
		in   types.ToolChoice
		want interface{}
	}{
		{types.ToolChoice{Type: types.ToolChoiceAuto}, "auto"},
		{types.ToolChoice{Type: types.ToolChoiceNone}, "none"},
		{types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "testFunction"}, map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": "testFunction"}}},
	}
	for _, c := range cases {
		_, choice, warnings, err := prepareMoonshotTools(tpcTools(), c.in, true, "kimi-k2.6")
		if err != nil || !reflect.DeepEqual(choice, c.want) || len(warnings) != 0 {
			t.Fatalf("%v: choice = %v warnings = %+v err = %v", c.in, choice, warnings, err)
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > createMoonshotAI > should create a MoonshotAIProvider instance with default options
func TestTSPortMoonshotDefaultsKeyFromEnv(t *testing.T) {
	// Go adaptation: the vi.mock'd loadApiKey call is observed as the bearer
	// token of a request, which is read from MOONSHOT_API_KEY at call time.
	t.Setenv("MOONSHOT_API_KEY", "env-moonshot-key")
	s := newTPCServer(t)
	m, err := New(Config{BaseURL: s.srv.URL}).LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tpcHello()}); err != nil {
		t.Fatal(err)
	}
	if got := (<-s.auth).Get("Authorization"); got != "Bearer env-moonshot-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > createMoonshotAI > should create a MoonshotAIProvider instance with custom options
func TestTSPortMoonshotCustomOptions(t *testing.T) {
	t.Setenv("MOONSHOT_API_KEY", "env-moonshot-key")
	s := newTPCServer(t)
	m, err := New(Config{APIKey: "custom-key", BaseURL: s.srv.URL, Headers: map[string]string{"Custom-Header": "value"}}).LanguageModel("model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tpcHello()}); err != nil {
		t.Fatal(err)
	}
	h := <-s.auth
	if h.Get("Authorization") != "Bearer custom-key" || h.Get("Custom-Header") != "value" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > createMoonshotAI > should return a chat model when called as a function
func TestTSPortMoonshotProviderReturnsChatModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("kimi-k2.5")
	if lm, ok := m.(*LanguageModel); err != nil || !ok || lm.ModelID() != "kimi-k2.5" {
		t.Fatalf("model = %#v err = %v", m, err)
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > createMoonshotAI > should create a model for official model ID %s
func TestTSPortMoonshotOfficialModelIDs(t *testing.T) {
	for _, id := range []string{"moonshot-v1-auto", "moonshot-v1-8k-vision-preview", "moonshot-v1-32k-vision-preview", "moonshot-v1-128k-vision-preview"} {
		m, err := New(Config{APIKey: "k"}).LanguageModel(id)
		if err != nil || m.ModelID() != id {
			t.Fatalf("%s: model id = %v err = %v", id, m, err)
		}
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > chatModel > should construct a chat model with correct configuration
func TestTSPortMoonshotChatModelConstruct(t *testing.T) {
	// Go has one entry point (LanguageModel) for both the chatModel and
	// languageModel accessors; it builds the chat model with the given id and
	// the provider name moonshot.
	m, err := New(Config{APIKey: "k"}).LanguageModel("moonshot-v1-8k")
	if lm, ok := m.(*LanguageModel); err != nil || !ok || lm.ModelID() != "moonshot-v1-8k" || lm.Provider() == "" {
		t.Fatalf("model = %#v err = %v", m, err)
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: MoonshotAIProvider > languageModel > should construct a language model with correct configuration
func TestTSPortMoonshotLanguageModelConstruct(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("moonshot-v1-32k")
	if lm, ok := m.(*LanguageModel); err != nil || !ok || lm.ModelID() != "moonshot-v1-32k" {
		t.Fatalf("model = %#v err = %v", m, err)
	}
}

// TS: packages/moonshotai/src/moonshotai-provider.test.ts :: getMoonshotAILanguageModelCapabilities > supportsStructuredOutputs for %s is %s
func TestTSPortMoonshotSupportsStructuredOutputs(t *testing.T) {
	for _, id := range []string{"kimi-k2.5", "kimi-k2.6", "kimi-k2.7-code", "kimi-k3", "moonshot-v1-8k", "moonshot-v1-32k", "moonshot-v1-128k",
		"moonshot-v1-auto", "moonshot-v1-8k-vision-preview", "moonshot-v1-32k-vision-preview", "moonshot-v1-128k-vision-preview", "moonshot-v1-custom", "custom-model-id"} {
		m, err := New(Config{APIKey: "k"}).LanguageModel(id)
		if err != nil || !m.SupportsStructuredOutput() {
			t.Fatalf("%s: SupportsStructuredOutput = false (err %v)", id, err)
		}
	}
}

// TS: packages/moonshotai/src/normalize-json-schema-for-mfjs.test.ts :: schema traversal > normalizes nested array children once (tuple items: %s)
func TestTSPortMoonshotNormalizesNestedArrayChildren(t *testing.T) {
	// The TS test also counts Object.entries calls (a JS runtime probe with
	// no Go equivalent); the result and the no-mutation assertions are kept.
	for _, tuple := range []bool{false, true} {
		leaf := func() map[string]interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
				"label": map[string]interface{}{"type": "string", "anyOf": []interface{}{map[string]interface{}{"minLength": float64(1)}, map[string]interface{}{"const": ""}}},
			}}
		}
		row := map[string]interface{}{"type": "array", "items": leaf()}
		var rowsItems interface{} = row
		if tuple {
			rowsItems = []interface{}{row}
		}
		schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"rows": map[string]interface{}{"type": "array", "items": rowsItems}}}
		before := tpmPlain(t, schema)

		got, err := NormalizeJSONSchemaForMFJS(schema)
		if err != nil {
			t.Fatal(err)
		}
		normalizedRow := map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"label": map[string]interface{}{"anyOf": []interface{}{
				map[string]interface{}{"type": "string", "minLength": float64(1)},
				map[string]interface{}{"type": "string", "const": ""},
			}},
		}}}
		rows := map[string]interface{}{"type": "array"}
		if tuple {
			rows["prefixItems"] = []interface{}{normalizedRow}
		} else {
			rows["items"] = normalizedRow
		}
		want := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"rows": rows}}
		if !reflect.DeepEqual(tpmPlain(t, got), tpmPlain(t, want)) {
			t.Fatalf("tuple=%v: got %v\nwant %v", tuple, tpmPlain(t, got), want)
		}
		if !reflect.DeepEqual(tpmPlain(t, schema), before) {
			t.Fatalf("tuple=%v: input schema was mutated", tuple)
		}
	}
}
