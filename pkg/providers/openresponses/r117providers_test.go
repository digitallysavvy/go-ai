package openresponses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r117providersBody(t *testing.T, po map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	p := New(Config{BaseURL: "http://127.0.0.1:1", APIKey: "k", Name: "openresponses"})
	lm, err := p.LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	tools := []types.Tool{
		{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "t2", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
	}
	body, _, err := lm.(*LanguageModel).buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools, ProviderOptions: po}, false)
	return body, err
}

// Round 117: allowedTools written under a family key that is not the first
// present one used to vanish and leave every tool allowed.
func TestR117providersAllowedToolsUnderAnyFamilyKey(t *testing.T) {
	allowed := map[string]interface{}{"allowedTools": map[string]interface{}{"toolNames": []interface{}{"t1"}, "mode": "required"}}
	for _, po := range []map[string]interface{}{
		{"openResponses": allowed},
		{"openai": map[string]interface{}{"user": "u"}, "openResponses": allowed},
		{"openai": map[string]interface{}{"user": "u"}, "open-responses": allowed},
		{"openresponses": map[string]interface{}{"user": "u"}, "openai": map[string]interface{}{"user": "u"}, "openResponses": allowed},
	} {
		body, err := r117providersBody(t, po)
		if err != nil {
			t.Fatalf("%v: %v", po, err)
		}
		choice, _ := body["tool_choice"].(map[string]interface{})
		if choice["type"] != "allowed_tools" || choice["mode"] != "required" {
			t.Errorf("%v: tool_choice = %v", po, body["tool_choice"])
		}
	}
	// a malformed value under a later key is still an error
	if _, err := r117providersBody(t, map[string]interface{}{"openai": map[string]interface{}{"user": "u"}, "openResponses": map[string]interface{}{"allowedTools": "t1"}}); err == nil {
		t.Error("malformed allowedTools under a later key accepted")
	}
}

// Round 117: the Go extras logprobs / textVerbosity of the wrong type failed
// silently.
func TestR117providersGoExtrasWrongType(t *testing.T) {
	for key, bad := range map[string][]interface{}{
		"logprobs":      {"x", []interface{}{}, map[string]interface{}{"a": "b"}},
		"textVerbosity": {true, float64(2), []interface{}{}, map[string]interface{}{"a": "b"}},
	} {
		for _, v := range bad {
			if _, err := r117providersBody(t, map[string]interface{}{"openResponses": map[string]interface{}{key: v}}); err == nil {
				t.Errorf("%s=%v accepted", key, v)
			}
		}
	}
	for key, v := range map[string]interface{}{"logprobs": true, "textVerbosity": "low"} {
		if _, err := r117providersBody(t, map[string]interface{}{"openResponses": map[string]interface{}{key: v}}); err != nil {
			t.Errorf("%s=%v: %v", key, v, err)
		}
	}
}
