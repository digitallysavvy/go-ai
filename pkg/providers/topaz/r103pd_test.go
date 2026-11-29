package topaz

import (
	"reflect"
	"testing"
)

// Round 103: filter and additionalFilters are z.record(z.string(), z.unknown())
// members: every key keeps its spelling and its value is not filtered, while
// the surrounding z.object members are still read exactly.
func TestR103pdRecordMembersKeepEverything(t *testing.T) {
	opts := parseVideoModelOptions(r102clsdPO(map[string]interface{}{
		"filter":            map[string]interface{}{"Model": "x", "nested": map[string]interface{}{"Deep": []interface{}{1, "a"}}},
		"additionalFilters": []interface{}{map[string]interface{}{"Name": "n", "Strength": 0.5}},
		"Noise":             0.5,
		"blur":              0.25,
	}))
	if opts == nil {
		t.Fatal("nil options")
	}
	if opts.Noise != nil || opts.Blur == nil {
		t.Errorf("exact keys: noise %v blur %v", opts.Noise, opts.Blur)
	}
	wantFilter := map[string]interface{}{"Model": "x", "nested": map[string]interface{}{"Deep": []interface{}{float64(1), "a"}}}
	if !reflect.DeepEqual(opts.Filter, wantFilter) {
		t.Errorf("filter = %#v", opts.Filter)
	}
	wantAdditional := []map[string]interface{}{{"Name": "n", "Strength": 0.5}}
	if !reflect.DeepEqual(opts.AdditionalFilters, wantAdditional) {
		t.Errorf("additionalFilters = %#v", opts.AdditionalFilters)
	}
	f, err := buildFilter("m", opts)
	if err != nil {
		t.Fatal(err)
	}
	if f["Model"] != "x" || f["blur"] != 0.25 {
		t.Errorf("built filter = %#v", f)
	}
	if _, ok := f["noise"]; ok {
		t.Errorf("a mis-cased noise reached the filter: %#v", f)
	}
}
