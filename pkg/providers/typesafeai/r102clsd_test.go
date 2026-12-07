package typesafeai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"typesafe": v} }

type r102clsdLongContext struct {
	LongContext *bool `json:"longContext,omitempty"`
}

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil":      (*r102clsdLongContext)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
		"nil interface":  nil,
	}
}

// Class A: a nil option value is absent for the decision options and for a
// file part's options.
func TestR102clsdTypeSafeNilOptionsAreAbsent(t *testing.T) {
	for name, v := range r102clsdNilForms() {
		if got, err := parseLongContext(r102clsdPO(v)); err != nil || got {
			t.Errorf("%s: longContext %v, %v", name, got, err)
		}
		file := provider.DecisionFilePart(types.FileContent{MediaType: "image/png",
			FileData: types.FileData{Type: types.FileDataTypeData, DataString: "iVBORw=="}, ProviderOptions: r102clsdPO(v)})
		if _, _, _, err := typeSafeRequestState([]provider.DecisionStatePart{provider.DecisionTextPart("x"), file}); err != nil {
			t.Errorf("%s: file part options: %v", name, err)
		}
	}
	if got, err := parseLongContext(r102clsdPO(&r102clsdLongContext{})); err != nil || got {
		t.Errorf("zero struct: %v, %v", got, err)
	}
}

// Class B: the option key matches exactly.
func TestR102clsdTypeSafeOptionKeysAreCaseSensitive(t *testing.T) {
	if got, err := parseLongContext(r102clsdPO(map[string]interface{}{"LongContext": true, "LONGCONTEXT": "x"})); err != nil || got {
		t.Errorf("longContext from a mis-cased key: %v, %v", got, err)
	}
	// A mis-cased reference is an unknown key: the part gets a generated one.
	file := provider.DecisionFilePart(types.FileContent{MediaType: "image/png",
		FileData:        types.FileData{Type: types.FileDataTypeData, DataString: "iVBORw=="},
		ProviderOptions: r102clsdPO(map[string]interface{}{"Reference": "   ", "InsertReference": false})})
	if _, _, _, err := typeSafeRequestState([]provider.DecisionStatePart{file}); err != nil {
		t.Errorf("mis-cased file options: %v", err)
	}
}

// Class C: a typed struct and the equivalent map validate the same.
func TestR102clsdTypeSafeTypedStructMatchesMap(t *testing.T) {
	yes := true
	a, errA := parseLongContext(r102clsdPO(&r102clsdLongContext{LongContext: &yes}))
	b, errB := parseLongContext(r102clsdPO(map[string]interface{}{"longContext": true}))
	if errA != nil || errB != nil || !a || !b {
		t.Errorf("typed %v (%v), map %v (%v)", a, errA, b, errB)
	}
	_, errA = parseLongContext(r102clsdPO(struct {
		LongContext string `json:"longContext"`
	}{"x"}))
	_, errB = parseLongContext(r102clsdPO(map[string]interface{}{"longContext": "x"}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
}
