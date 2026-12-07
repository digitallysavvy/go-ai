package providerutils

import (
	"reflect"
	"testing"
)

type r103utilInner struct {
	A *string `json:"a"`
	B *int    `json:"b"`
}

type r103utilOpts struct {
	Items  []r103utilInner          `json:"items"`
	PItems []*r103utilInner         `json:"pitems"`
	ByName map[string]r103utilInner `json:"byName"`
	Any    interface{}              `json:"any"`
	Loose  map[string]interface{}   `json:"loose"`
}

var r103utilItem = OptObject(OptionSchema{"a": OptString, "b": OptNumber})

var r103utilSchema = OptionSchema{
	"items":  OptArray(r103utilItem, 0, -1),
	"pitems": OptArray(OptNullable(r103utilItem), 0, -1),
	"byName": OptRecord(nil, r103utilItem),
	"any":    r103utilItem,
	"loose":  OptRecord(nil, OptString),
}

func r103utilOptions() *r103utilOpts {
	s := "x"
	var nilStr *string
	return &r103utilOpts{
		Items:  []r103utilInner{{A: &s}},
		PItems: []*r103utilInner{{A: &s}, nil},
		ByName: map[string]r103utilInner{"k": {A: &s}},
		Any:    &r103utilInner{A: &s},
		Loose:  map[string]interface{}{"keep": "v", "gone": nilStr},
	}
}

// A nil pointer field of a struct nested in a slice, a map or an interface
// field is unset (absent), not a JSON null that the nested schema rejects.
func TestR103utilNestedNilFieldsAreAbsent(t *testing.T) {
	got, err := ParseProviderOptions("p", map[string]interface{}{"p": r103utilOptions()}, r103utilSchema)
	if err != nil {
		t.Fatalf("valid nested typed struct rejected: %v", err)
	}
	item := map[string]interface{}{"a": "x"}
	want := map[string]interface{}{
		"items":  []interface{}{item},
		"pitems": []interface{}{item, nil}, // an array element cannot be absent
		"byName": map[string]interface{}{"k": item},
		"any":    item,
		"loose":  map[string]interface{}{"keep": "v"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
	norm := NormalizeOptionsJSON(map[string]interface{}{"p": r103utilOptions(), "typed": r103utilOptions().Items})
	if !reflect.DeepEqual(norm["p"], want) || !reflect.DeepEqual(norm["typed"], []interface{}{item}) {
		t.Fatalf("NormalizeOptionsJSON = %#v", norm)
	}
	// The map form with typed members validates the same way.
	members := map[string]interface{}{"items": r103utilOptions().Items, "byName": r103utilOptions().ByName}
	if err := ValidateMapProviderOptions("p", map[string]interface{}{"p": members}, r103utilSchema); err != nil {
		t.Fatalf("ValidateMapProviderOptions typed slice of structs: %v", err)
	}
	// Explicit values still validate: a wrong nested type fails.
	bad := r103utilOptions()
	bad.Items = []r103utilInner{{A: new(string)}}
	badAny := map[string]interface{}{"any": map[string]interface{}{"a": 1}}
	if _, err := ParseProviderOptions("p", map[string]interface{}{"p": badAny}, r103utilSchema); err == nil {
		t.Fatal("wrong nested type accepted")
	}
	if _, err := ParseProviderOptions("p", map[string]interface{}{"p": bad}, r103utilSchema); err != nil {
		t.Fatalf("empty string rejected: %v", err)
	}
}

// A self-referencing option value cannot be encoded; the helpers must report
// that (return the options unchanged, or the validation error) and never
// recurse forever (a fatal stack overflow, which no recover can catch).
func TestR103utilCyclicOptionValuesDoNotOverflowTheStack(t *testing.T) {
	cyclicMap := map[string]interface{}{}
	cyclicMap["self"] = cyclicMap
	cyclicList := make([]interface{}, 1)
	cyclicList[0] = cyclicList
	typedMap := map[string]map[string]interface{}{}
	typedMap["k"] = cyclicMap
	typedList := make([][]interface{}, 1)
	typedList[0] = cyclicList
	for name, v := range map[string]interface{}{"map": cyclicMap, "list": cyclicList, "typed map": typedMap, "typed list": typedList} {
		opts := map[string]interface{}{"p": map[string]interface{}{"v": v}}
		got := NormalizeOptionsJSON(opts)
		if got == nil || got["p"] == nil {
			t.Fatalf("%s: NormalizeOptionsJSON lost the options: %v", name, got)
		}
		_ = ValidateMapProviderOptions("p", opts, OptionSchema{"w": OptString})
		_, _ = ParseProviderOptions("p", opts, OptionSchema{"w": OptString})
	}
	// A shared (not cyclic) sub-value is cleaned on both paths.
	shared := map[string]interface{}{"a": (*int)(nil), "b": 1}
	norm := NormalizeOptionsJSON(map[string]interface{}{"x": shared, "y": []interface{}{shared, shared}})
	want := map[string]interface{}{"b": float64(1)}
	if !reflect.DeepEqual(norm["x"], want) || !reflect.DeepEqual(norm["y"], []interface{}{want, want}) {
		t.Fatalf("shared value: %#v", norm)
	}
}
