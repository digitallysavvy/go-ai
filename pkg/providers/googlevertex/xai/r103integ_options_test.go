package xai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR103integDeprecatedOptionSpellingsIgnored: textVerbosity reaches the
// wire from providerOptions.googleVertex and from the Go-only deprecated
// providerOptions.xai; the v0.5 spellings text_verbosity / text-verbosity are
// not read from either (TS strips them). reasoning_effort is stripped for
// Vertex in every case.
func TestR103integDeprecatedOptionSpellingsIgnored(t *testing.T) {
	prov, err := New(Config{Project: "test-project", AccessToken: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	model, err := prov.LanguageModel(ModelGrok41FastReasoning)
	if err != nil {
		t.Fatal(err)
	}
	lm := model.(*LanguageModel)
	build := func(po map[string]interface{}) (map[string]interface{}, []types.Warning) {
		return lm.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}, false)
	}
	for _, ns := range []string{"googleVertex", "xai"} {
		body, _ := build(map[string]interface{}{ns: map[string]interface{}{"textVerbosity": "low"}})
		if body["verbosity"] != "low" {
			t.Fatalf("%s textVerbosity: verbosity = %v", ns, body["verbosity"])
		}
		body, warnings := build(map[string]interface{}{ns: map[string]interface{}{"text_verbosity": "low", "text-verbosity": "low", "reasoning-effort": "high", "reasoning_effort": "high"}})
		if v, ok := body["verbosity"]; ok {
			t.Fatalf("%s deprecated spelling was read: verbosity = %v", ns, v)
		}
		if v, ok := body["reasoning_effort"]; ok {
			t.Fatalf("%s reasoning_effort not stripped: %v", ns, v)
		}
		for _, w := range warnings {
			if strings.Contains(w.Setting+w.Feature, "provider option key") {
				t.Fatalf("%s deprecated spelling warned: %+v", ns, w)
			}
		}
	}
}
