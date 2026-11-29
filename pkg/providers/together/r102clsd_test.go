package together

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdPO(v interface{}) map[string]interface{} {
	return map[string]interface{}{"togetherai": v}
}

type r102clsdOptions struct {
	Steps *float64 `json:"steps,omitempty"`
}

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil":      (*r102clsdOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
	}
}

// Class A.
func TestR102clsdTogetherNilOptionsAreAbsent(t *testing.T) {
	p := New(Config{APIKey: "k"})
	img := NewImageModel(p, "black-forest-labs/FLUX.1-schnell")
	lm := NewLanguageModel(p, "meta-llama/x")
	baseImg := img.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p"})
	baseLM, _ := lm.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}, false)
	for name, v := range r102clsdNilForms() {
		po := r102clsdPO(v)
		if err := validateImageOptions(po); err != nil {
			t.Errorf("%s: image validate %v", name, err)
		}
		if err := validateRerankingOptions(po); err != nil {
			t.Errorf("%s: rerank validate %v", name, err)
		}
		if got := img.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po}); !reflect.DeepEqual(got, baseImg) {
			t.Errorf("%s: image body %v", name, got)
		}
		got, _ := lm.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}, false)
		if !reflect.DeepEqual(got, baseLM) {
			t.Errorf("%s: language body %v", name, got)
		}
		if got := extractTogetherRerankingOptions(po); got.rankFieldsSet || got.RankFields != nil {
			t.Errorf("%s: rerank options %#v", name, got)
		}
	}
	zero := &r102clsdOptions{}
	if got := img.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: r102clsdPO(zero)}); !reflect.DeepEqual(got, baseImg) {
		t.Errorf("zero struct: image body %v", got)
	}
}

// Class B: the loose image options object passes every key through verbatim
// and the non-diffusion strip list matches exact names.
func TestR102clsdTogetherOptionKeysAreCaseSensitive(t *testing.T) {
	p := New(Config{APIKey: "k"})
	body := NewImageModel(p, "google/gemini-3-pro-image").buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p",
		ProviderOptions: r102clsdPO(map[string]interface{}{"Steps": 3, "steps": 4})})
	if body["Steps"] != 3.0 {
		t.Errorf("loose key lost: %v", body)
	}
	if _, ok := body["steps"]; ok {
		t.Errorf("exact diffusion-only key not stripped: %v", body)
	}
	if got := extractTogetherRerankingOptions(r102clsdPO(map[string]interface{}{"RankFields": []interface{}{"a"}})); got.rankFieldsSet {
		t.Errorf("rankFields read from a mis-cased key: %#v", got)
	}
}

// Class C: a typed struct (read through its JSON form) and the equivalent map
// give the same body and the same validation error.
func TestR102clsdTogetherTypedStructMatchesMap(t *testing.T) {
	p := New(Config{APIKey: "k"})
	img := NewImageModel(p, "black-forest-labs/FLUX.1-schnell")
	steps := 4.0
	a := img.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: r102clsdPO(&r102clsdOptions{Steps: &steps})})
	b := img.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: r102clsdPO(map[string]interface{}{"steps": 4.0})})
	if !reflect.DeepEqual(a, b) || a["steps"] != 4.0 {
		t.Errorf("typed %v vs map %v", a, b)
	}
	errA := validateRerankingOptions(r102clsdPO(struct {
		RankFields string `json:"rankFields"`
	}{"x"}))
	errB := validateRerankingOptions(r102clsdPO(map[string]interface{}{"rankFields": "x"}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
}
