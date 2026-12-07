package providerutils

import (
	"reflect"
	"strings"
	"testing"
)

type r112optfuncStruct struct {
	Name string      `json:"name"`
	Hook func()      `json:"hook,omitempty"`
	Ch   chan int    `json:"ch,omitempty"`
	Any  interface{} `json:"any,omitempty"`
}

// A func or chan member of an option object is omitted (as JSON.stringify
// omits it) by every shared reader, in a map and in a typed struct; the other
// members still apply.
func TestR112optfuncSharedReadersOmitFuncAndChanMembers(t *testing.T) {
	values := map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)}
	for name, v := range values {
		opts := map[string]interface{}{"p": map[string]interface{}{
			"a": 1, "f": v, "n": map[string]interface{}{"k": "x", "f": v}, "l": []interface{}{1, v},
		}}
		want := map[string]interface{}{"a": float64(1), "n": map[string]interface{}{"k": "x"}, "l": []interface{}{float64(1), nil}}
		got := NormalizeOptionsJSON(opts)["p"]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: NormalizeOptionsJSON = %#v, want %#v", name, got, want)
		}
		if obj, ok := NormalizeProviderOptionsObject(opts["p"]); !ok || !reflect.DeepEqual(obj, want) {
			t.Errorf("%s: NormalizeProviderOptionsObject = %#v", name, obj)
		}
		if res, _ := ResolveOpenAICompatibleProviderOptions("my-host", map[string]interface{}{"myHost": opts["p"]}); !reflect.DeepEqual(res, want) {
			t.Errorf("%s: ResolveOpenAICompatibleProviderOptions = %#v", name, res)
		}
		parsed, err := ParseProviderOptions("p", opts, OptionSchema{"a": OptNumber, "f": OptString})
		if err != nil {
			t.Errorf("%s: ParseProviderOptions: %v (a func member is absent, not invalid)", name, err)
		} else if _, present := parsed["f"]; present {
			t.Errorf("%s: ParseProviderOptions kept the member: %v", name, parsed)
		}
		if err := ValidateMapProviderOptions("p", opts, OptionSchema{"a": OptNumber, "f": OptString}); err != nil {
			t.Errorf("%s: ValidateMapProviderOptions: %v", name, err)
		}
		if err := CheckOptionCycle("p", opts["p"]); err != nil {
			t.Errorf("%s: CheckOptionCycle: %v", name, err)
		}
	}
	// A typed struct with func and chan fields reads through its JSON form.
	typed := map[string]interface{}{"p": &r112optfuncStruct{Name: "n", Hook: func() {}, Ch: make(chan int), Any: map[string]interface{}{"x": func() {}}}}
	if got, want := NormalizeOptionsJSON(typed)["p"], (map[string]interface{}{"name": "n", "any": map[string]interface{}{}}); !reflect.DeepEqual(got, want) {
		t.Errorf("typed struct = %#v, want %#v", got, want)
	}
}

// The omitted view is the one that is validated and sent; a cycle, next to a
// func member, is still an error.
func TestR112optfuncCycleNextToFuncMemberStaysAnError(t *testing.T) {
	cyc := map[string]interface{}{"f": func() {}}
	cyc["self"] = cyc
	err := ValidateMapProviderOptions("p", map[string]interface{}{"p": cyc}, OptionSchema{})
	if err == nil || !strings.Contains(err.Error(), "providerOptions.p") {
		t.Fatalf("err = %v", err)
	}
	if err := CheckOptionCycle("p", cyc); err == nil {
		t.Fatal("CheckOptionCycle: want the cycle")
	}
}
