package zai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdBody(t *testing.T, po map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	m := NewLanguageModel(New(Config{APIKey: "k"}), "glm-5.3")
	body, _, err := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}, false)
	return body, err
}

// Class A: typed nil pointers, nil maps and nil slices read as absent.
func TestR102clsdZaiTypedNilOptionsAreAbsent(t *testing.T) {
	base, err := r102clsdBody(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{
		"typed nil pointer": (*LanguageModelChatOptions)(nil),
		"nil map":           map[string]interface{}(nil),
		"nil string map":    map[string]string(nil),
		"nil slice":         []string(nil),
		"nil interface":     nil,
	} {
		for _, key := range []string{"zai", "openaiCompatible", "openai-compatible"} {
			got, err := r102clsdBody(t, map[string]interface{}{key: v})
			if err != nil {
				t.Errorf("%s under %q: %v", name, key, err)
				continue
			}
			if !reflect.DeepEqual(got, base) {
				t.Errorf("%s under %q: body %#v, want %#v", name, key, got, base)
			}
		}
	}
	got, err := r102clsdBody(t, map[string]interface{}{"zai": &LanguageModelChatOptions{}})
	if err != nil || !reflect.DeepEqual(got, base) {
		t.Errorf("pointer to zero struct: %#v, %v", got, err)
	}
}

// Class C: the typed struct and the equivalent map give the same body and the
// same validation error.
func TestR102clsdZaiTypedStructMatchesMap(t *testing.T) {
	yes := true
	typed := &LanguageModelChatOptions{
		DoSample:        &yes,
		Thinking:        &ThinkingConfig{Type: ThinkingEnabled, ClearThinking: &yes},
		ReasoningEffort: ReasoningEffortHigh,
		ToolStream:      &yes,
		RequestID:       "request-1",
		UserID:          "user-123",
	}
	asMap := map[string]interface{}{
		"doSample":        true,
		"thinking":        map[string]interface{}{"type": "enabled", "clearThinking": true},
		"reasoningEffort": "high",
		"toolStream":      true,
		"requestId":       "request-1",
		"userId":          "user-123",
	}
	a, errA := r102clsdBody(t, map[string]interface{}{"zai": typed})
	b, errB := r102clsdBody(t, map[string]interface{}{"zai": asMap})
	if errA != nil || errB != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("typed %#v (%v) != map %#v (%v)", a, errA, b, errB)
	}
	if a["do_sample"] != true || a["request_id"] != "request-1" || a["user_id"] != "user-123" || a["reasoning_effort"] != "high" {
		t.Errorf("fields not applied: %#v", a)
	}

	m := NewLanguageModel(New(Config{APIKey: "k"}), "glm-5.3")
	_, errTyped := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{"zai": &LanguageModelChatOptions{RequestID: "abc"}}})
	_, errMap := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{"zai": map[string]interface{}{"requestId": "abc"}}})
	if errTyped == nil || errMap == nil || errTyped.Error() != errMap.Error() {
		t.Errorf("validation errors differ: typed %v, map %v", errTyped, errMap)
	}
}

// Class B: option keys match exactly; zod strips the unknown spelling.
func TestR102clsdZaiOptionKeysAreCaseSensitive(t *testing.T) {
	got, err := r102clsdBody(t, map[string]interface{}{"zai": map[string]interface{}{"DOSAMPLE": true, "ToolStream": true, "REQUESTID": "r"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"do_sample", "tool_stream", "request_id"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s applied from a mis-cased key", k)
		}
	}
}

// TS zaiOptions are parsed from providerOptions.zai only: the deprecated
// openai-compatible keys do not carry doSample, thinking, toolStream, ...
func TestR102clsdZaiSpecificOptionsOnlyFromZaiKey(t *testing.T) {
	got, err := r102clsdBody(t, map[string]interface{}{"openaiCompatible": map[string]interface{}{
		"doSample": true, "thinking": map[string]interface{}{"type": "enabled"}, "toolStream": true, "requestId": "request-1", "userId": "user-123"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"do_sample", "thinking", "tool_stream", "request_id", "user_id"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s applied from openaiCompatible", k)
		}
	}
}
