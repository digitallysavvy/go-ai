package scaledown

import (
	"context"
	"testing"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"scaledown": v} }

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil":      (*ExtractionModelOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
		"nil slice":      []string(nil),
		"nil interface":  nil,
	}
}

// Class A: a nil option value of any type is absent, for both models.
func TestR102clsdScaleDownNilOptionsAreAbsent(t *testing.T) {
	for name, v := range r102clsdNilForms() {
		m, f := newExtractionModel(t, extractionResponse(extractionContent()))
		opts := extractionOptions()
		opts.ProviderOptions = r102clsdPO(v)
		if _, err := m.DoExtract(context.Background(), opts); err != nil {
			t.Errorf("extraction %s: %v", name, err)
			continue
		}
		if _, ok := f.calls[0].body["threshold"]; ok {
			t.Errorf("extraction %s: threshold sent", name)
		}

		dm, _ := newModel(t)
		dopts := options()
		dopts.ProviderOptions = r102clsdPO(v)
		res, err := dm.DoDecide(context.Background(), dopts)
		if err != nil {
			t.Errorf("decision %s: %v", name, err)
			continue
		}
		if len(res.Warnings) != 0 {
			t.Errorf("decision %s: warnings %v", name, res.Warnings)
		}
	}
	// A pointer to a zero struct is the empty options object.
	m, f := newExtractionModel(t, extractionResponse(extractionContent()))
	opts := extractionOptions()
	opts.ProviderOptions = r102clsdPO(&ExtractionModelOptions{})
	if _, err := m.DoExtract(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.calls[0].body["threshold"]; ok {
		t.Error("zero struct: threshold sent")
	}
}

// Class B: the option key matches exactly; a differently spelled key is an
// unknown key that zod strips.
func TestR102clsdScaleDownThresholdKeyIsCaseSensitive(t *testing.T) {
	m, f := newExtractionModel(t, extractionResponse(extractionContent()))
	opts := extractionOptions()
	opts.ProviderOptions = r102clsdPO(map[string]interface{}{"Threshold": 5, "THRESHOLD": "x"})
	if _, err := m.DoExtract(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.calls[0].body["threshold"]; ok {
		t.Error("threshold applied from a mis-cased key")
	}
}

// Class C: the typed struct and the equivalent map give the same request and
// the same validation error.
func TestR102clsdScaleDownTypedStructMatchesMap(t *testing.T) {
	for _, bad := range []float64{0.25, 1.5} {
		var errs [2]error
		var sent [2]interface{}
		for i, v := range []interface{}{&ExtractionModelOptions{Threshold: &bad}, map[string]interface{}{"threshold": bad}} {
			m, f := newExtractionModel(t, extractionResponse(extractionContent()))
			opts := extractionOptions()
			opts.ProviderOptions = r102clsdPO(v)
			_, errs[i] = m.DoExtract(context.Background(), opts)
			if len(f.calls) > 0 {
				sent[i] = f.calls[0].body["threshold"]
			}
		}
		if (errs[0] == nil) != (errs[1] == nil) || (errs[0] != nil && errs[0].Error() != errs[1].Error()) || sent[0] != sent[1] {
			t.Errorf("threshold %v: typed (%v, %v) vs map (%v, %v)", bad, errs[0], sent[0], errs[1], sent[1])
		}
	}
}
