package responses

// Round 118 verifier, slice providers. Contract of validateFunctionToolOptions
// (round 117): for a function tool, option values that cannot hold the options
// are an error; a value whose JSON form is a valid namespace is honoured
// exactly as before (nothing that worked at v0.5.3 stops working). Cross
// product of a value pool at each of five positions x provider-options key
// (openai, azure scoped), against a reference computed from the JSON form.

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r118provS string

type r118provNS struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type r118provOpenAI struct {
	Namespace r118provNS `json:"namespace"`
}

func r118provPool() map[string]interface{} {
	var nilPtr *string
	var nilMap map[string]interface{}
	var nilNS *r118provNS
	return map[string]interface{}{
		"nil": nil, "typed-nil-ptr": nilPtr, "typed-nil-map": nilMap, "typed-nil-struct-ptr": nilNS,
		"string": "x", "typed-string": r118provS("x"), "int": 1, "float": 1.5, "bool": true,
		"empty-list": []interface{}{}, "array": [1]string{"a"}, "bytes": []byte(`{"name":"n"}`),
		"raw-message": json.RawMessage(`{"name":"n"}`), "json-number": json.Number("7"),
		"map-string": map[string]string{"name": "n"}, "map-iface": map[string]interface{}{"name": "n"},
		"map-iface-typed": map[string]interface{}{"name": r118provS("n")},
		"map-empty":       map[string]interface{}{},
		"map-desc-int":    map[string]interface{}{"name": "n", "description": 1},
		"map-desc-nil":    map[string]interface{}{"name": "n", "description": nil},
		"map-name-nil":    map[string]interface{}{"name": nil},
		"map-name-empty":  map[string]interface{}{"name": ""},
		"map-name-int":    map[string]interface{}{"name": 1},
		"struct":          r118provNS{Name: "n"}, "struct-ptr": &r118provNS{Name: "n", Description: "d"},
		"struct-empty":  r118provNS{},
		"openai-struct": r118provOpenAI{Namespace: r118provNS{Name: "n"}},
		"map-ns-struct": map[string]interface{}{"namespace": r118provNS{Name: "n"}},
		"map-ns-map":    map[string]interface{}{"namespace": map[string]interface{}{"name": "n"}},
		"map-ns-map-ok": map[string]interface{}{"namespace": map[string]interface{}{"name": "n", "description": "d"}},
		"map-ns-str":    map[string]interface{}{"namespace": "n"},
		"map-ns-nil":    map[string]interface{}{"namespace": nil},
		"map-ns-raw":    map[string]interface{}{"namespace": json.RawMessage(`{"name":"n"}`)},
	}
}

// r118provRef is the reference verdict from the JSON form: "err", "ns:<name>" or "none".
func r118provRef(top interface{}, topIsMap bool) string {
	if !topIsMap {
		return "none"
	}
	b, err := json.Marshal(top)
	if err != nil {
		return "skip"
	}
	var opt map[string]interface{}
	if json.Unmarshal(b, &opt) != nil || opt == nil {
		return "none"
	}
	raw, present := opt["openai"]
	if !present || raw == nil {
		return "none"
	}
	switch raw.(type) {
	case string, float64, bool, []interface{}:
		return "err"
	}
	o, isObj := raw.(map[string]interface{})
	if !isObj {
		return "none"
	}
	ns, present := o["namespace"]
	if !present || ns == nil {
		return "none"
	}
	nm, isObj := ns.(map[string]interface{})
	if !isObj {
		return "err"
	}
	if n, ok := nm["name"].(string); !ok || n == "" {
		return "err"
	}
	if d, ok := nm["description"]; ok && d != nil {
		if _, isStr := d.(string); !isStr {
			return "err"
		}
	}
	return "ns:" + nm["name"].(string)
}

func TestR118providersValidateFunctionToolOptionsGenerated(t *testing.T) {
	pool := r118provPool()
	cells, bad := 0, 0
	type shape struct {
		name  string
		build func(v interface{}) (interface{}, bool) // options value, top is a Go map
		key   string
	}
	shapes := []shape{
		{"top", func(v interface{}) (interface{}, bool) { return v, false }, ""},
		{"openai", func(v interface{}) (interface{}, bool) { return map[string]interface{}{"openai": v}, true }, ""},
		{"openai-namespace", func(v interface{}) (interface{}, bool) {
			return map[string]interface{}{"openai": map[string]interface{}{"namespace": v}}, true
		}, ""},
		{"azure-scoped", func(v interface{}) (interface{}, bool) { return map[string]interface{}{"azure": v}, true }, "azure"},
		{"typed-map-openai", func(v interface{}) (interface{}, bool) { return map[string]interface{}{"openai": v}, true }, ""},
	}
	for _, sh := range shapes {
		for vn, v := range pool {
			top, isMap := sh.build(v)
			ref := r118provRef(top, isMap)
			if sh.key == "azure" {
				// scoped: options.azure becomes the openai options
				if m, ok := top.(map[string]interface{}); ok {
					ref = r118provRef(map[string]interface{}{"openai": m["azure"]}, true)
				}
			}
			if sh.name == "top" {
				// a bare value: only a Go map can hold options; a scalar / list is an error
				ref = "none"
				switch fmt.Sprintf("%T", v)[0:1] {
				}
				if r := r118provTopRef(v); r != "" {
					ref = r
				}
			}
			if ref == "skip" {
				continue
			}
			tool := types.Tool{Name: "fn", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: top}
			var out []interface{}
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("PANIC %v", r)
					}
				}()
				out, err = PrepareToolsWithOptionsName([]types.Tool{tool}, sh.key)
			}()
			cells++
			got := "none"
			switch {
			case err != nil && len(fmt.Sprint(err)) >= 5 && fmt.Sprint(err)[:5] == "PANIC":
				got = fmt.Sprint(err)
			case err != nil:
				got = "err"
			default:
				b, _ := json.Marshal(out)
				var arr []map[string]interface{}
				_ = json.Unmarshal(b, &arr)
				if len(arr) == 1 && arr[0]["type"] == "namespace" {
					got = fmt.Sprintf("ns:%v", arr[0]["name"])
				}
			}
			if got != ref {
				bad++
				t.Errorf("shape %s value %s: got %s, reference %s", sh.name, vn, got, ref)
			}
		}
	}
	t.Logf("%d cells, %d mismatches", cells, bad)
}

// r118provTopRef: the verdict when the value is the whole ProviderOptions.
func r118provTopRef(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "skip"
	}
	var j interface{}
	_ = json.Unmarshal(b, &j)
	switch v.(type) {
	case string, r118provS, int, float64, bool, []interface{}, [1]string, []byte, json.RawMessage, json.Number:
		if _, isNum := v.(json.Number); isNum {
			return "err"
		}
		return "err"
	}
	return "none"
}
