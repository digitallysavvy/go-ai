package moonshot

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS removed getMoonshotAIModelFamily / isMoonshotAIKimiModel; the Go helpers
// (GetModelFamily, IsKimiModel, ModelFamily, Family*) are gone too.
func TestR102clscNoModelFamilyHelpers(t *testing.T) {
	fset := token.NewFileSet()
	banned := map[string]bool{"GetModelFamily": true, "IsKimiModel": true, "ModelFamily": true,
		"FamilyKimiK25": true, "FamilyKimiK26": true, "FamilyKimiK27": true, "FamilyKimiK3": true,
		"FamilyMoonshotV1": true, "FamilyUnknown": true}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for name, obj := range f.Scope.Objects {
			if banned[name] && obj.Kind != ast.Bad {
				t.Errorf("%s declares %s", e.Name(), name)
			}
		}
	}
}

type r102clscOpts struct {
	LogProbs *bool `json:"logprobs,omitempty"`
}

func r102clscBody(t *testing.T, key string, v interface{}, set bool) (string, error) {
	t.Helper()
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{key: v}
	}
	body, warnings, err := newMoonshotTestModel("kimi-k2.5").buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: textPrompt("hi"), ProviderOptions: po}, false)
	b, _ := json.Marshal(body)
	return fmt.Sprintf("%s %v", b, warnings), err
}

// Class A: typed nil pointers, nil maps and nil slices under every option
// key the chat model reads are absent. (No TS-visible typed struct exists
// here: the options are read as maps, so class C does not apply; keys are
// read exactly, class B.)
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want, wantErr := r102clscBody(t, "", nil, false)
	var nilMap map[string]interface{}
	for _, key := range []string{"moonshot", "moonshotai", "openai-compatible", "openaiCompatible"} {
		for name, v := range map[string]interface{}{
			"typed nil ptr": (*r102clscOpts)(nil),
			"nil map":       nilMap,
			"nil slice":     []interface{}(nil),
			"untyped nil":   nil,
			"ptr to zero":   &r102clscOpts{},
		} {
			got, err := r102clscBody(t, key, v, true)
			if key == "openai-compatible" {
				// The shared resolver warns about the deprecated key for any
				// non-nil interface value (typed nil included): see
				// cr-r102-clsc-to-integrator.md. Compare the body only.
				got, want := strings.SplitN(got, "} [", 2)[0], strings.SplitN(want, "} [", 2)[0]
				if got != want {
					t.Errorf("%s/%s: %s, want %s", key, name, got, want)
				}
				continue
			}
			if got != want || fmt.Sprint(err) != fmt.Sprint(wantErr) {
				t.Errorf("%s/%s: %s (%v), want %s (%v)", key, name, got, err, want, wantErr)
			}
		}
	}
}

func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want, _ := r102clscBody(t, "", nil, false)
	for _, key := range []string{"moonshot", "moonshotai"} {
		got, err := r102clscBody(t, key, map[string]interface{}{"LOGPROBS": true, "Logprobs": true, "TopLogprobs": 3, "ReasoningEffort": "high"}, true)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		// Unknown keys are passthrough in the openai-compatible model only
		// when the TS schema is loose; they must never act as the option.
		if strings.Contains(got, `"logprobs":true`) || strings.Contains(got, `"top_logprobs":3`) || strings.Contains(got, `"reasoning_effort"`) {
			t.Errorf("%s: case-folded key applied: %s (absent %s)", key, got, want)
		}
	}
}
