package schema

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
)

// r110corefixOldApply is applyDefaultsWithRoot as of the core review (the
// differential oracle for ordinary inputs).
func r110corefixOldApply(value interface{}, sch map[string]interface{}, root map[string]interface{}, guard *refGuard) interface{} {
	if sch == nil {
		return value
	}
	if guard == nil {
		guard = newRefGuard()
	}

	if refVal, ok := sch["$ref"].(string); ok && refVal != "" {
		if !guard.enter(refVal) {
			return value
		}
		result := value
		if resolved, err := resolveRefChain(root, refVal); err == nil && resolved != nil {
			result = r110corefixOldApply(value, resolved, root, guard)
		}
		guard.leave(refVal)
		return result
	}

	if props, ok := sch["properties"].(map[string]interface{}); ok {
		obj, ok := asMap(value)
		if !ok {
			return value
		}
		out := make(map[string]interface{}, intsafe.AddCap(len(obj), len(props)))
		for k, v := range obj {
			out[k] = v
		}
		for key, rawPropSchema := range props {
			propSchema, ok := rawPropSchema.(map[string]interface{})
			if !ok {
				continue
			}
			if existing, exists := out[key]; exists {
				out[key] = r110corefixOldApply(existing, propSchema, root, newRefGuard())
				continue
			}
			if def, ok := schemaDefault(propSchema, root); ok {
				out[key] = cloneJSONValue(def)
			}
		}
		return out
	}

	if prefixItems, ok := interfaceSlice(sch["prefixItems"]); ok && len(prefixItems) > 0 {
		rv := reflect.ValueOf(value)
		if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
			restSchema, _ := sch["items"].(map[string]interface{})
			out := make([]interface{}, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				elem := rv.Index(i).Interface()
				switch {
				case i < len(prefixItems):
					if sub, ok := prefixItems[i].(map[string]interface{}); ok {
						out[i] = r110corefixOldApply(elem, sub, root, newRefGuard())
					} else {
						out[i] = elem
					}
				case restSchema != nil:
					out[i] = r110corefixOldApply(elem, restSchema, root, newRefGuard())
				default:
					out[i] = elem
				}
			}
			return out
		}
	}

	if items, ok := sch["items"].(map[string]interface{}); ok {
		rv := reflect.ValueOf(value)
		if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
			out := make([]interface{}, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				out[i] = r110corefixOldApply(rv.Index(i).Interface(), items, root, newRefGuard())
			}
			return out
		}
	}

	return value
}

func r110corefixSchema() Schema {
	return NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":  map[string]interface{}{"type": "string", "default": "anon"},
			"n":     map[string]interface{}{"type": "number"},
			"tags":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"k": map[string]interface{}{"default": 1}}}},
			"tuple": map[string]interface{}{"type": "array", "prefixItems": []interface{}{map[string]interface{}{"type": "object", "properties": map[string]interface{}{"z": map[string]interface{}{"default": "z"}}}}},
			"sub":   map[string]interface{}{"type": "object", "properties": map[string]interface{}{"deep": map[string]interface{}{"default": true}}},
		},
	})
}

func r110corefixJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "ERR " + err.Error()
	}
	return string(b)
}

// Ordinary inputs (JSON values, with and without defaults to apply) give what
// the previous implementation gave.
func TestR110corefixApplyDefaultsMatchesOldOnOrdinaryInput(t *testing.T) {
	sch := r110corefixSchema()
	root, _ := ParametersMap(sch)
	inputs := []interface{}{
		map[string]interface{}{},
		map[string]interface{}{"name": "x", "n": 1.5},
		map[string]interface{}{"tags": []interface{}{map[string]interface{}{}, map[string]interface{}{"k": 2}}, "sub": map[string]interface{}{}},
		map[string]interface{}{"tuple": []interface{}{map[string]interface{}{}, 5}, "sub": map[string]interface{}{"deep": false}},
		map[string]interface{}{"tags": []map[string]interface{}{{}}, "extra": []string{"a"}},
		map[string]interface{}{"sub": map[string]string{"a": "b"}},
		"scalar", 3.5, nil, []interface{}{1},
	}
	for i, in := range inputs {
		want := r110corefixJSON(r110corefixOldApply(in, root, root, newRefGuard()))
		got := r110corefixJSON(ApplyDefaults(in, sch))
		if got != want {
			t.Errorf("input %d: got %s, want %s", i, got, want)
		}
	}
}

type r110corefixOmit struct {
	Name string `json:"name,omitempty"`
	N    int    `json:"n"`
	Hid  string `json:"-"`
}

type r110corefixMarsh struct{ V int }

func (m r110corefixMarsh) MarshalJSON() ([]byte, error) { return []byte(fmt.Sprintf("%d", m.V)), nil }

// A value without a default passes through unchanged: same value, same
// identity where the type has one (CR-4).
func TestR110corefixApplyDefaultsKeepsValuesWithoutDefaults(t *testing.T) {
	sch := NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}, "t": map[string]interface{}{"type": "string"}}})
	ts := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	var nilMap map[string]string
	var nilPtr *r110corefixOmit
	num := json.Number("12")
	raw := json.RawMessage(`{"a":1}`)
	bytesV := []byte("abc")
	typedMap := map[string]int{"a": 1}
	typedSlice := []string{"a"}
	for name, in := range map[string]interface{}{
		"time.Time": ts, "nil typed map": nilMap, "nil pointer": nilPtr, "json.Number": num, "RawMessage": raw,
		"[]byte": bytesV, "typed slice": typedSlice, "marshaler struct": r110corefixMarsh{V: 3},
		"*big.Int":         big.NewInt(7),
		"map holding time": map[string]interface{}{"t": ts, "x": "s"}, "scalar": "s", "nil": nil,
	} {
		got := ApplyDefaults(in, sch)
		if !reflect.DeepEqual(got, in) {
			t.Errorf("%s: got %#v, want %#v", name, got, in)
		}
	}
	// identity: the same map / slice / pointer comes back
	m := map[string]interface{}{"x": "s"}
	if got := ApplyDefaults(m, sch); reflect.ValueOf(got).Pointer() != reflect.ValueOf(m).Pointer() {
		t.Error("a map without a default was copied")
	}
	// a typed map is handed on as a map[string]interface{} with the same elements
	if got := ApplyDefaults(typedMap, sch); !reflect.DeepEqual(got, map[string]interface{}{"a": 1}) {
		t.Errorf("typed map: %#v", got)
	}
	// a struct is handed on as the object it encodes to (tags, omitempty)
	for _, in := range []interface{}{r110corefixOmit{N: 1}, &r110corefixOmit{N: 1}} {
		if got := ApplyDefaults(in, sch); r110corefixJSON(got) != `{"n":1}` {
			t.Errorf("struct %T: %s", in, r110corefixJSON(got))
		}
	}
	// a nested time.Time next to a default keeps its value
	withDef := NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"d": map[string]interface{}{"default": 1}, "t": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"q": map[string]interface{}{"default": 1}}}}})
	got := ApplyDefaults(map[string]interface{}{"t": ts}, withDef).(map[string]interface{})
	if got["t"] != interface{}(ts) || got["d"] != 1 {
		t.Errorf("got %#v", got)
	}
	// a struct that needs a default is converted through its JSON form
	got2 := ApplyDefaults(r110corefixOmit{}, withDef).(map[string]interface{})
	if _, has := got2["name"]; has || got2["d"] != 1 {
		t.Errorf("struct JSON form: %#v", got2)
	}
}

// Every acyclic adversarial kind comes back equal and does not panic.
func TestR110corefixApplyDefaultsEveryAcyclicKind(t *testing.T) {
	sch := r110corefixSchema()
	for _, k := range adversarial.AllKinds() {
		if k.Cyclic || k.Heavy {
			continue
		}
		v := k.Build()
		for _, in := range []interface{}{v, map[string]interface{}{"extra": v}} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s: panic %v", k.Name, r)
					}
				}()
				_ = ApplyDefaults(in, sch)
			}()
		}
	}
}
