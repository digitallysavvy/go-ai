package openresponses

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clscBody(t *testing.T, key string, v interface{}, set bool) (string, error) {
	t.Helper()
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{key: v}
	}
	m := NewLanguageModel(New(Config{BaseURL: "http://localhost:1234/v1"}), "gpt-5")
	body, warnings, err := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}, false)
	b, _ := json.Marshal(body)
	return fmt.Sprintf("%s %v", b, warnings), err
}

type r102clscOpts struct {
	Store *bool `json:"store,omitempty"`
}

// Class A: typed nil pointers, nil maps and nil slices are absent under every
// key the model reads, and do not hide a later alias key.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want, wantErr := r102clscBody(t, "", nil, false)
	var nilMap map[string]interface{}
	for _, key := range openResponsesProviderKeys("open-responses") {
		for name, v := range map[string]interface{}{
			"typed nil ptr":      (*r102clscOpts)(nil),
			"typed nil options":  (*OpenResponsesProviderOptions)(nil),
			"nil map":            nilMap,
			"nil slice":          []interface{}(nil),
			"untyped nil":        nil,
			"zero options":       &OpenResponsesProviderOptions{},
			"zero options value": OpenResponsesProviderOptions{},
		} {
			got, err := r102clscBody(t, key, v, true)
			if got != want || fmt.Sprint(err) != fmt.Sprint(wantErr) {
				t.Errorf("%s/%s: %s (%v), want %s (%v)", key, name, got, err, want, wantErr)
			}
		}
	}
	// A nil value under the provider's key does not hide the alias key.
	m := NewLanguageModel(New(Config{BaseURL: "http://localhost:1234/v1", Name: "acme"}), "gpt-5")
	for name, nilValue := range map[string]interface{}{"typed nil": (*OpenResponsesProviderOptions)(nil), "nil map": nilMap} {
		body, _, err := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{
			"acme": nilValue, "openai": map[string]interface{}{"reasoningEffort": "high"},
		}}, false)
		if b, _ := json.Marshal(body); err != nil || !strings.Contains(string(b), `"effort":"high"`) {
			t.Errorf("%s: alias key hidden: %s %v", name, b, err)
		}
	}
}

// Class B: exact keys. The struct members (textVerbosity, strictJsonSchema)
// and the reasoning options are not read from case-folded keys.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want, _ := r102clscBody(t, "", nil, false)
	for _, key := range []string{"openai", "open-responses"} {
		got, err := r102clscBody(t, key, map[string]interface{}{"TextVerbosity": "low", "STRICTJSONSCHEMA": true, "ReasoningEffort": "high", "ReasoningSummary": "auto"}, true)
		if err != nil || got != want {
			t.Errorf("%s: case-folded key applied: %s (%v), want %s", key, got, err, want)
		}
		got, _ = r102clscBody(t, key, map[string]interface{}{"textVerbosity": "low"}, true)
		if got == want {
			t.Errorf("%s: exact key not applied", key)
		}
	}
}

// Class C: a typed OpenResponsesProviderOptions equals its map in body and
// validation errors (it used to drop Raw and skip nothing else).
func TestR102clscTypedMatchesMap(t *testing.T) {
	strict := true
	typed := &OpenResponsesProviderOptions{ReasoningEffort: "high", ReasoningSummary: "auto", TextVerbosity: "low", StrictJSONSchema: &strict,
		Raw: map[string]interface{}{"store": false, "user": "u"}}
	asMap := map[string]interface{}{"reasoningEffort": "high", "reasoningSummary": "auto", "textVerbosity": "low", "strictJsonSchema": true, "store": false, "user": "u"}
	a, e1 := r102clscBody(t, "openai", typed, true)
	b, e2 := r102clscBody(t, "openai", asMap, true)
	if e1 != nil || e2 != nil || a != b || !strings.Contains(a, `"store":false`) || !strings.Contains(a, `"user":"u"`) {
		t.Errorf("typed %s (%v)\nmap   %s (%v)", a, e1, b, e2)
	}
	_, e1 = r102clscBody(t, "openai", &OpenResponsesProviderOptions{ReasoningSummary: "bogus"}, true)
	_, e2 = r102clscBody(t, "openai", map[string]interface{}{"reasoningSummary": "bogus"}, true)
	var i1, i2 *providererrors.InvalidArgumentError
	if !errors.As(e1, &i1) || !errors.As(e2, &i2) || e1.Error() != e2.Error() {
		t.Errorf("typed %v, map %v", e1, e2)
	}
}
