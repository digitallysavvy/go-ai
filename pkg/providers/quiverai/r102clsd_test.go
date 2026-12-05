package quiverai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"quiverai": v} }

func r102clsdImage(po map[string]interface{}) (*QuiverAIImageModelOptions, error) {
	if err := validateImageOptions(po); err != nil {
		return nil, err
	}
	return parseQuiverAIImageModelOptions(quiverRawOptions(po))
}

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil image":    (*QuiverAIImageModelOptions)(nil),
		"typed nil language": (*QuiverAILanguageModelOptions)(nil),
		"nil map":            map[string]interface{}(nil),
		"nil string map":     map[string]string(nil),
		"nil slice":          []string(nil),
	}
}

// Class A.
func TestR102clsdQuiverAINilOptionsAreAbsent(t *testing.T) {
	for name, v := range r102clsdNilForms() {
		got, err := r102clsdImage(r102clsdPO(v))
		if err != nil || !reflect.DeepEqual(got, &QuiverAIImageModelOptions{}) {
			t.Errorf("image %s: %#v, %v", name, got, err)
		}
		if _, _, err := prepareQuiverAICall(&provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}, ProviderOptions: r102clsdPO(v)}); err != nil {
			t.Errorf("language %s: %v", name, err)
		}
	}
	if got, err := r102clsdImage(r102clsdPO(&QuiverAIImageModelOptions{})); err != nil || !reflect.DeepEqual(got, &QuiverAIImageModelOptions{}) {
		t.Errorf("zero struct: %#v, %v", got, err)
	}
}

// Class B: option keys match exactly.
func TestR102clsdQuiverAIOptionKeysAreCaseSensitive(t *testing.T) {
	got, err := r102clsdImage(r102clsdPO(map[string]interface{}{"Operation": "bogus", "TEMPERATURE": 9, "operation": "edit"}))
	if err != nil || got.Operation != "edit" || got.Temperature != nil {
		t.Errorf("image: %#v, %v", got, err)
	}
	if _, _, err := prepareQuiverAICall(&provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}, ProviderOptions: r102clsdPO(map[string]interface{}{"ReasoningEffort": "bogus"})}); err != nil {
		t.Errorf("language: %v", err)
	}
}

// Class C: the typed struct reaches the options as the equivalent map does,
// with the same validation errors (its fields carry the TS json keys).
func TestR102clsdQuiverAITypedStructMatchesMap(t *testing.T) {
	steps, temp, top, out, crop, size := 2, 0.5, 0.9, 1000, true, 512
	typed := &QuiverAIImageModelOptions{
		Operation: "edit", Instructions: "i", ReasoningEffort: "high", MaxReviewSteps: &steps,
		ReferenceImages: []QuiverAIReferenceImageOption{{URL: "https://x/a.png"}, {Base64: "QUJD"}},
		Attributes:      &QuiverAIAttributes{ViewBox: &QuiverAIViewBox{MinX: 0, MinY: 0, Width: 10, Height: 20}},
		Temperature:     &temp, TopP: &top, MaxOutputTokens: &out, AutoCrop: &crop, TargetSize: &size,
	}
	asMap := map[string]interface{}{
		"operation": "edit", "instructions": "i", "reasoningEffort": "high", "maxReviewSteps": 2,
		"referenceImages": []interface{}{map[string]interface{}{"url": "https://x/a.png"}, map[string]interface{}{"base64": "QUJD"}},
		"attributes":      map[string]interface{}{"viewBox": map[string]interface{}{"minX": 0, "minY": 0, "width": 10, "height": 20}},
		"temperature":     0.5, "topP": 0.9, "maxOutputTokens": 1000, "autoCrop": true, "targetSize": 512,
	}
	a, errA := r102clsdImage(r102clsdPO(typed))
	b, errB := r102clsdImage(r102clsdPO(asMap))
	if errA != nil || errB != nil || !reflect.DeepEqual(a, b) || a.Operation != "edit" || len(a.ReferenceImages) != 2 || a.Attributes == nil {
		t.Fatalf("typed %#v (%v) vs map %#v (%v)", a, errA, b, errB)
	}
	bad := 9.0
	_, errA = r102clsdImage(r102clsdPO(&QuiverAIImageModelOptions{Temperature: &bad}))
	_, errB = r102clsdImage(r102clsdPO(map[string]interface{}{"temperature": 9.0}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
	_, errA = r102clsdImage(r102clsdPO(&QuiverAIImageModelOptions{ReferenceImages: []QuiverAIReferenceImageOption{{URL: "u", Base64: "b"}}}))
	_, errB = r102clsdImage(r102clsdPO(map[string]interface{}{"referenceImages": []interface{}{map[string]interface{}{"url": "u", "base64": "b"}}}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("reference validation: typed %v, map %v", errA, errB)
	}
	// Language options.
	_, _, errA = prepareQuiverAICall(&provider.GenerateOptions{ProviderOptions: r102clsdPO(&QuiverAILanguageModelOptions{ReasoningEffort: "bogus"})})
	_, _, errB = prepareQuiverAICall(&provider.GenerateOptions{ProviderOptions: r102clsdPO(map[string]interface{}{"reasoningEffort": "bogus"})})
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("language: typed %v, map %v", errA, errB)
	}
}
