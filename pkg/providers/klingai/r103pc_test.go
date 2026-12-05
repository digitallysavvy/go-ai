package klingai

import (
	"reflect"
	"testing"
)

// A typed ProviderOptions carries its Additional passthrough members like the
// equivalent map (the TS schema is a looseObject): they are read back as
// Additional, and a typed field wins over an Additional key of the same name.
func TestR103pcTypedAdditionalPassesThrough(t *testing.T) {
	mode := "pro"
	typed := &ProviderOptions{Mode: &mode, Additional: map[string]interface{}{"custom_flag": true, "nested": map[string]interface{}{"a": 1.0}, "mode": "std"}}
	po := map[string]interface{}{"klingai": typed}
	if err := validateProviderOptions(po); err != nil {
		t.Fatal(err)
	}
	got, err := extractProviderOptions(po)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode == nil || *got.Mode != "pro" {
		t.Errorf("mode = %v", got.Mode)
	}
	want := map[string]interface{}{"custom_flag": true, "nested": map[string]interface{}{"a": 1.0}}
	if !reflect.DeepEqual(got.Additional, want) {
		t.Errorf("Additional = %#v, want %#v", got.Additional, want)
	}
	asMap, err := extractProviderOptions(map[string]interface{}{"klingai": map[string]interface{}{"mode": "pro", "custom_flag": true, "nested": map[string]interface{}{"a": 1.0}}})
	if err != nil || !reflect.DeepEqual(asMap.Additional, got.Additional) {
		t.Errorf("map form Additional = %#v (%v)", asMap.Additional, err)
	}
}
