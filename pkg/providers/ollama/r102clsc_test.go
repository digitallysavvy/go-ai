package ollama

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func r102clscBody(t *testing.T, key string, v interface{}) (string, int) {
	t.Helper()
	po := map[string]interface{}{key: v}
	if err := providerutils.ValidateOpenAICompatibleChatOptions(po, "ollama"); err != nil {
		t.Fatalf("%s validate (%T): %v", key, v, err)
	}
	body, warnings := NewLanguageModel(New(Config{}), "llama3").buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}, false)
	b, _ := json.Marshal(body)
	return string(b), len(warnings)
}

// Class A (Go contract, ollama wraps openai-compatible; no TS twin): a typed
// nil pointer or nil map for providerOptions.ollama (and the
// openai-compatible keys) is absent: no panic, no error, no warning. (A nil
// slice goes through providerutils.ParseProviderOptions, owned by clscore.)
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	type opts struct {
		User string `json:"user,omitempty"`
	}
	var nilMap map[string]interface{}
	for _, key := range []string{"ollama", "openai-compatible", "openaiCompatible"} {
		wantBody, wantWarn := r102clscBody(t, "other", nil)
		for name, v := range map[string]interface{}{
			"typed nil ptr": (*opts)(nil),
			"nil map":       nilMap,
			"untyped nil":   nil,
		} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s/%s: panic %v", key, name, r)
					}
				}()
				body, warn := r102clscBody(t, key, v)
				if body != wantBody || (warn != wantWarn && key == "ollama") {
					t.Errorf("%s/%s: body %s (%d warnings), want %s (%d)", key, name, body, warn, wantBody, wantWarn)
				}
			}()
		}
	}
}
