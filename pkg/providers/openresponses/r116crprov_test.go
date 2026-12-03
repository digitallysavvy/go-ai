package openresponses

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116crprovAllowedBody(t *testing.T, allowed interface{}) (map[string]interface{}, error) {
	t.Helper()
	model := NewLanguageModel(New(Config{BaseURL: "http://localhost:1234/v1"}), "m")
	body, _, err := model.buildRequestBody(&provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"},
		Tools:  []types.Tool{{Name: "a", Description: "a", Parameters: map[string]interface{}{"type": "object"}}},
		ProviderOptions: map[string]interface{}{
			"openResponses": map[string]interface{}{"allowedTools": allowed},
		},
	}, false)
	return body, err
}

// A malformed allowedTools used to send no tool_choice restriction at all.
func TestR116crprovAllowedToolsMalformedIsAnError(t *testing.T) {
	for name, v := range map[string]interface{}{
		"string":       "x",
		"array":        []interface{}{"a"},
		"namesString":  map[string]interface{}{"toolNames": "a"},
		"namesEmpty":   map[string]interface{}{"toolNames": []interface{}{}},
		"namesNumber":  map[string]interface{}{"toolNames": []interface{}{1}},
		"namesBlank":   map[string]interface{}{"toolNames": []interface{}{""}},
		"modeUnknown":  map[string]interface{}{"toolNames": []interface{}{"a"}, "mode": "Required"},
		"modeNumber":   map[string]interface{}{"toolNames": []interface{}{"a"}, "mode": 1},
		"snakeCaseKey": map[string]interface{}{"tool_names": []interface{}{"a"}},
	} {
		if _, err := r116crprovAllowedBody(t, v); err == nil {
			t.Errorf("%s: want an error, got none", name)
		}
	}
}

func TestR116crprovAllowedToolsWellFormed(t *testing.T) {
	body, err := r116crprovAllowedBody(t, map[string]interface{}{"toolNames": []interface{}{"a"}, "mode": "required"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(body["tool_choice"])
	if want := `{"mode":"required","tools":[{"name":"a","type":"function"}],"type":"allowed_tools"}`; string(got) != want {
		t.Fatalf("tool_choice = %s, want %s", got, want)
	}
	if body, err = r116crprovAllowedBody(t, nil); err != nil {
		t.Fatal(err)
	} else if _, ok := body["tool_choice"]; ok {
		t.Fatalf("nil allowedTools must mean no rule: %v", body["tool_choice"])
	}
}

// CR-2 (sweep-dropped) is satisfied: an options object that cannot be
// encoded fails the call instead of being skipped.
func TestR116crprovExtractorUnencodableOptionsAreAnError(t *testing.T) {
	self := map[string]interface{}{}
	self["self"] = self
	for _, key := range []string{"openResponses", "openai"} {
		_, err := extractOpenResponsesProviderOptions(map[string]interface{}{key: self}, "openresponses")
		if err == nil {
			t.Errorf("%s: want an error for a cyclic options object", key)
		}
	}
}
