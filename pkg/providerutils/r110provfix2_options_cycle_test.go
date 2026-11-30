package providerutils

import (
	"reflect"
	"strings"
	"testing"
)

type r110provfix2CycStruct struct {
	Name string                 `json:"name"`
	Self *r110provfix2CycStruct `json:"self,omitempty"`
}

func r110provfix2Cyc() map[string]interface{} {
	m := map[string]interface{}{"x": 1}
	m["self"] = m
	return m
}

// A cyclic option value is an error naming the option path (the member that
// points back) and "reference
// cycle", through every input kind the option readers accept.
func TestR110provfix2CheckOptionCycle(t *testing.T) {
	st := &r110provfix2CycStruct{Name: "n"}
	st.Self = st
	sl := []interface{}{1}
	sl[0] = sl
	cases := []struct {
		name string
		raw  interface{}
		want string // path fragment
	}{
		{"topMap", r110provfix2Cyc(), "providerOptions.p.self must not contain"},
		{"nestedMember", map[string]interface{}{"a": map[string]interface{}{"b": r110provfix2Cyc()}}, "providerOptions.p.a.b.self must not contain"},
		{"inSlice", map[string]interface{}{"a": []interface{}{1, r110provfix2Cyc()}}, "providerOptions.p.a[1].self must not contain"},
		{"selfSlice", map[string]interface{}{"a": sl}, "providerOptions.p.a[0] must not contain"},
		{"typedMapMember", map[string]map[string]interface{}{"a": r110provfix2Cyc()}, "providerOptions.p.a.self must not contain"},
		{"structMember", map[string]interface{}{"s": st}, "providerOptions.p.s must not contain"},
		{"structTop", st, "providerOptions.p must not contain"},
		{"sliceOfStructs", map[string]interface{}{"l": []*r110provfix2CycStruct{st}}, "providerOptions.p.l[0] must not contain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckOptionCycle("p", tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "reference cycle") {
				t.Fatalf("CheckOptionCycle = %v, want %q", err, tc.want)
			}
			// the shared entry points return it, not a silently reduced object
			_, perr := ParseProviderOptions("p", map[string]interface{}{"p": tc.raw}, OptionSchema{})
			if perr == nil || !strings.Contains(perr.Error(), tc.want) {
				t.Fatalf("ParseProviderOptions = %v, want %q", perr, tc.want)
			}
			if verr := ValidateMapProviderOptions("p", map[string]interface{}{"p": tc.raw}, OptionSchema{}); tc.name != "structTop" && (verr == nil || !strings.Contains(verr.Error(), "reference cycle")) {
				t.Fatalf("ValidateMapProviderOptions = %v", verr)
			}
		})
	}
}

// Ordinary values (shared acyclic members, typed nils, nested maps) are not a
// cycle and parse to the same object as before.
func TestR110provfix2CheckOptionCycleOrdinary(t *testing.T) {
	shared := map[string]interface{}{"k": "v"}
	var nilMap map[string]interface{}
	var nilPtr *r110provfix2CycStruct
	raw := map[string]interface{}{
		"a": shared, "b": shared, "list": []interface{}{shared, shared, nil},
		"nilMap": nilMap, "nilPtr": nilPtr, "null": nil,
		"s": &r110provfix2CycStruct{Name: "n"},
	}
	if err := CheckOptionCycle("p", raw); err != nil {
		t.Fatalf("CheckOptionCycle = %v", err)
	}
	got, err := ParseProviderOptions("p", map[string]interface{}{"p": raw}, OptionSchema{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got["a"], shared) || got["nilMap"] != nil {
		t.Fatalf("parsed = %#v", got)
	}
	for _, v := range []interface{}{nil, 1, "s", []interface{}{1}, nilPtr, map[string]interface{}{}} {
		if err := CheckOptionCycle("p", v); err != nil {
			t.Fatalf("CheckOptionCycle(%#v) = %v", v, err)
		}
	}
}
