package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r110wfvShape is one schema plus the place the value under test goes.
type r110wfvShape struct {
	name string
	// cyclic: the schema is a cyclic Go value; v0.5.2 overflows on it.
	cyclic bool
	// light: also run the heavy kinds (a reduced set of shapes).
	light bool
	// only, when set, limits the shape to these kinds (a billion-laughs schema
	// costs seconds per case, and a hung case leaks its goroutine).
	only []string
	// explosive: the schema takes exponential time without any loop; v0.5.2
	// does too, so the oracle is not run.
	explosive bool
	// full: the shape runs every kind; the others run the core kinds only.
	full   bool
	schema func() map[string]interface{}
	place  func(v interface{}) interface{}
}

// r110wfvHoist builds the schema wrap(leaf) with the leaf's $defs moved to the
// root, where "#/$defs/..." resolves.
func r110wfvHoist(wrap func(string) string, leaf string) func() map[string]interface{} {
	return func() map[string]interface{} {
		var l map[string]interface{}
		if json.Unmarshal([]byte(leaf), &l) != nil {
			return r110wfvJS(wrap(leaf))()
		}
		defs, has := l["$defs"]
		if !has {
			return r110wfvJS(wrap(leaf))()
		}
		delete(l, "$defs")
		b, _ := json.Marshal(l)
		root := r110wfvJS(wrap(string(b)))()
		root["$defs"] = defs
		return root
	}
}

func r110wfvJS(s string) func() map[string]interface{} {
	return func() map[string]interface{} {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			panic(fmt.Sprintf("r110wfv schema %q: %v", s, err))
		}
		return m
	}
}

var r110wfvPlaces = []struct {
	name   string
	wrap   func(l string) string
	place  func(v interface{}) interface{}
	always bool
}{
	{"root", func(l string) string { return l }, func(v interface{}) interface{} { return v }, true},
	{"prop", func(l string) string { return `{"type":"object","properties":{"x":` + l + `},"required":["x"]}` },
		func(v interface{}) interface{} { return map[string]interface{}{"x": v} }, true},
	{"items", func(l string) string { return `{"type":"array","items":` + l + `}` },
		func(v interface{}) interface{} { return []interface{}{v, v} }, false},
	{"addl", func(l string) string { return `{"type":"object","additionalProperties":` + l + `}` },
		func(v interface{}) interface{} { return map[string]interface{}{"a": v, "b": v} }, false},
	{"patprop", func(l string) string {
		return `{"type":"object","patternProperties":{"^k":` + l + `},"additionalProperties":false}`
	},
		func(v interface{}) interface{} { return map[string]interface{}{"k1": v} }, false},
	{"prefix", func(l string) string {
		return `{"$schema":"https://json-schema.org/draft/2020-12/schema","prefixItems":[` + l + `,` + l + `],"items":false}`
	},
		func(v interface{}) interface{} { return []interface{}{v, v} }, false},
	{"contains", func(l string) string { return `{"type":"array","contains":` + l + `}` },
		func(v interface{}) interface{} { return []interface{}{v} }, false},
	{"depschema", func(l string) string {
		return `{"$schema":"https://json-schema.org/draft/2020-12/schema","dependentSchemas":{"x":` + l + `}}`
	},
		func(v interface{}) interface{} { return map[string]interface{}{"x": v} }, false},
	{"unevalprops", func(l string) string {
		return `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","unevaluatedProperties":` + l + `}`
	},
		func(v interface{}) interface{} { return map[string]interface{}{"x": v} }, false},
	{"unevalitems", func(l string) string {
		return `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"array","unevaluatedItems":` + l + `}`
	},
		func(v interface{}) interface{} { return []interface{}{v} }, false},
}

// r110wfvLeaves are schemas for the value itself; each is crossed with every
// place above.
var r110wfvLeaves = []struct{ name, schema string }{
	{"empty", `{}`},
	{"true", `true`},
	{"false", `false`},
	{"type-string", `{"type":"string"}`},
	{"type-number", `{"type":"number"}`},
	{"type-integer", `{"type":"integer"}`},
	{"type-boolean", `{"type":"boolean"}`},
	{"type-null", `{"type":"null"}`},
	{"type-object", `{"type":"object"}`},
	{"type-array", `{"type":"array"}`},
	{"type-union", `{"type":["string","null"]}`},
	{"enum", `{"enum":[1,"a",null,{"a":1},[1,2]]}`},
	{"const", `{"const":{"x":[1,2]}}`},
	{"num-bounds", `{"type":"number","minimum":0,"maximum":10,"exclusiveMinimum":-1,"multipleOf":0.5}`},
	{"str-bounds", `{"type":"string","minLength":1,"maxLength":5,"pattern":"^a"}`},
	{"str-format", `{"type":"string","format":"email"}`},
	{"obj-props", `{"type":"object","properties":{"x":{"type":"string"},"k1":{"type":"integer"}},"required":["x"],"additionalProperties":false}`},
	{"obj-names", `{"type":"object","propertyNames":{"pattern":"^[a-z]"},"minProperties":1}`},
	{"obj-deps", `{"type":"object","dependencies":{"x":["k1"]}}`},
	{"obj-depreq", `{"$schema":"https://json-schema.org/draft/2020-12/schema","dependentRequired":{"x":["k1"]}}`},
	{"arr-items", `{"type":"array","items":{"type":"string"},"minItems":1,"uniqueItems":true}`},
	// r111wfv: items with several steps per field (an encoded subtree must count
	// its values for the step budget: typed-structs-2k).
	{"arr-anyof-addl", `{"type":"array","items":{"anyOf":[{"type":"string"},{"type":"object","additionalProperties":{"type":"integer"}}]}}`},
	{"arr-prefix", `{"$schema":"https://json-schema.org/draft/2020-12/schema","prefixItems":[{"type":"string"},{"type":"number"}],"items":{"type":"boolean"}}`},
	{"allOf", `{"allOf":[{"type":"object"},{"required":["x"]}]}`},
	{"anyOf", `{"anyOf":[{"type":"string"},{"type":"object","properties":{"x":{"type":"string"}}},{"type":"array"}]}`},
	{"oneOf", `{"oneOf":[{"type":"string"},{"type":"object"},{"minimum":0}]}`},
	{"not", `{"not":{"type":"string"}}`},
	{"if-then-else", `{"if":{"type":"object"},"then":{"required":["x"]},"else":{"type":"string"}}`},
	{"ref-defs", `{"$defs":{"a":{"type":"string"}},"$ref":"#/$defs/a"}`},
	{"ref-chain", `{"$defs":{"a":{"$ref":"#/$defs/b"},"b":{"$ref":"#/$defs/c"},"c":{"type":"object"}},"$ref":"#/$defs/a"}`},
	{"ref-missing", `{"$ref":"#/$defs/nope","type":["string","object"]}`},
	{"ref-external", `{"$ref":"https://example.com/x.json"}`},
}

// r110wfvLoops are whole schemas (their own place) that loop through $ref.
var r110wfvLoops = []struct{ name, schema string }{
	{"loop-root", `{"$ref":"#"}`},
	{"loop-single", `{"$defs":{"a":{"$ref":"#/$defs/a"}},"$ref":"#/$defs/a","type":"object"}`},
	{"loop-single-sibling", `{"$defs":{"a":{"$ref":"#/$defs/a","type":"string"}},"$ref":"#/$defs/a"}`},
	{"loop-two-allof", `{"$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-two-anyof", `{"$defs":{"a":{"anyOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-two-oneof", `{"$defs":{"a":{"oneOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-two-not", `{"$defs":{"a":{"not":{"$ref":"#/$defs/a"}}},"$ref":"#/$defs/a"}`},
	{"loop-two-if", `{"$defs":{"a":{"if":{"$ref":"#/$defs/a"},"then":{"$ref":"#/$defs/a"},"else":{"$ref":"#/$defs/a"}}},"$ref":"#/$defs/a"}`},
	{"loop-three-allof", `{"$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-mutual-two", `{"$defs":{"a":{"allOf":[{"$ref":"#/$defs/b"},{"$ref":"#/$defs/b"}]},"b":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-mutual-three", `{"$defs":{"a":{"anyOf":[{"$ref":"#/$defs/b"},{"$ref":"#/$defs/c"}]},"b":{"anyOf":[{"$ref":"#/$defs/c"},{"$ref":"#/$defs/a"}]},"c":{"anyOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/b"}]}},"$ref":"#/$defs/a"}`},
	{"loop-with-type", `{"$defs":{"a":{"type":"object","allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-with-enum", `{"$defs":{"a":{"enum":[1,"a"],"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"loop-items", `{"$defs":{"t":{"type":"array","items":{"$ref":"#/$defs/t"}}},"$ref":"#/$defs/t"}`},
	{"loop-items-two", `{"$defs":{"t":{"anyOf":[{"type":"string"},{"type":"array","items":{"$ref":"#/$defs/t"}}]}},"$ref":"#/$defs/t"}`},
	{"loop-props", `{"$defs":{"t":{"type":"object","properties":{"x":{"$ref":"#/$defs/t"}}}},"$ref":"#/$defs/t"}`},
	{"loop-props-two", `{"$defs":{"t":{"anyOf":[{"type":"string"},{"type":"object","properties":{"x":{"$ref":"#/$defs/t"},"k1":{"$ref":"#/$defs/t"}}}]}},"$ref":"#/$defs/t"}`},
	{"loop-props-tree", `{"$defs":{"t":{"type":"object","properties":{"x":{"$ref":"#/$defs/t"},"y":{"type":"string"}},"additionalProperties":{"$ref":"#/$defs/t"}}},"$ref":"#/$defs/t"}`},
	{"loop-addl", `{"$defs":{"t":{"type":"object","additionalProperties":{"$ref":"#/$defs/t"}}},"$ref":"#/$defs/t"}`},
	{"loop-prop-self-ref", `{"type":"object","properties":{"x":{"$ref":"#/properties/x"}}}`},
	{"loop-prop-two", `{"type":"object","properties":{"x":{"allOf":[{"$ref":"#/properties/x"},{"$ref":"#/properties/x"}]}}}`},
	{"loop-items-self-ref", `{"type":"array","items":{"allOf":[{"$ref":"#/items"},{"$ref":"#/items"}]}}`},
	{"loop-uneval", `{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}],"properties":{"x":{}}}},"$ref":"#/$defs/a","unevaluatedProperties":false}`},
	{"loop-uneval-items", `{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}],"prefixItems":[{}]}},"$ref":"#/$defs/a","unevaluatedItems":false}`},
	{"loop-contains", `{"$defs":{"a":{"contains":{"$ref":"#/$defs/a"}}},"$ref":"#/$defs/a"}`},
	{"loop-propnames", `{"$defs":{"a":{"propertyNames":{"$ref":"#/$defs/a"},"allOf":[{"$ref":"#/$defs/a"},{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`},
	{"dag-doubling-24", r110wfvDoubling(24)},
	{"dag-doubling-60", r110wfvDoubling(60)},
	// r111wfv: doubles across data edges (each level a property of the one
	// before): only the per-call step budget ends it.
	{"dag-doubling-data-22", r111wfvDataDoubling(22)},
	{"loop-escaped-pointer", `{"$defs":{"a/b":{"allOf":[{"$ref":"#/$defs/a~1b"},{"$ref":"#/$defs/a~1b"}]}},"$ref":"#/$defs/a~1b"}`},
	{"ref-array-index", `{"anyOf":[{"type":"string"},{"$ref":"#/anyOf/0"}]}`},
	{"ref-fragment-only", `{"$ref":"#frag","type":"object"}`},
}

// r110wfvDoubling is a schema DAG whose evaluation takes 2^n steps without any
// loop: level i has two $refs to level i+1.
func r110wfvDoubling(n int) string {
	defs := ""
	for i := 0; i < n; i++ {
		defs += fmt.Sprintf(`"d%d":{"allOf":[{"$ref":"#/$defs/d%d"},{"$ref":"#/$defs/d%d"}]},`, i, i+1, i+1)
	}
	defs += fmt.Sprintf(`"d%d":{"type":"object"}`, n)
	return `{"$defs":{` + defs + `},"$ref":"#/$defs/d0"}`
}

var r110wfvNestedLeaf = map[string]bool{"empty": true, "false": true, "type-string": true, "type-integer": true, "type-object": true, "enum": true, "ref-defs": true, "anyOf": true, "obj-props": true}

// r110wfvLight lists the shapes the heavy kinds (10,000-deep chains, 1 MB and
// 5 MB values) run against; the rest of the matrix runs the light kinds only.
var r110wfvLight = map[string]bool{"root/empty": true, "root/type-object": true, "root/type-array": true, "prop/obj-props": true}

func r110wfvShapes() []r110wfvShape {
	var out []r110wfvShape
	for _, p := range r110wfvPlaces {
		for _, l := range r110wfvLeaves {
			p, l := p, l
			if (l.schema == "true" || l.schema == "false") && p.name == "root" {
				continue // a boolean schema is only valid below the root
			}
			if !p.always && !r110wfvNestedLeaf[l.name] {
				continue
			}
			schema := r110wfvHoist(p.wrap, l.schema)
			out = append(out, r110wfvShape{name: p.name + "/" + l.name, light: r110wfvLight[p.name+"/"+l.name], full: p.name == "root", schema: schema, place: p.place})
		}
	}
	for _, l := range r110wfvLoops {
		l := l
		for _, p := range []struct {
			name  string
			place func(v interface{}) interface{}
		}{
			{"root", func(v interface{}) interface{} { return v }},
			{"prop", func(v interface{}) interface{} { return map[string]interface{}{"x": v, "y": v} }},
			{"arr", func(v interface{}) interface{} { return []interface{}{v, v} }},
		} {
			p := p
			if p.name != "root" && !strings.HasPrefix(l.name, "loop-props") && l.name != "loop-single" && l.name != "loop-two-allof" && l.name != "loop-items" {
				continue
			}
			sh := r110wfvShape{name: "loop/" + l.name + "@" + p.name, schema: r110wfvJS(l.schema), place: p.place}
			if strings.HasPrefix(l.name, "dag-doubling") {
				sh.only = []string{"nil", "string-a", "adv/ordinary-object"}
				sh.explosive = true
				if strings.Contains(l.name, "-data-") {
					// properties on a non-object: v0.5.2 rejected, Ajv ignores (not
					// what this shape is for): objects only.
					sh.only = []string{"adv/ordinary-object", "deep-chain-any-70"}
				}
			}
			out = append(out, sh)
		}
	}
	// schemas that are Go values of odd kinds
	var nilMap map[string]interface{}
	goSchemas := []struct {
		name   string
		cyclic bool
		f      func() map[string]interface{}
	}{
		{"typed-nil-property", false, func() map[string]interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": nilMap}}
		}},
		{"typed-nil-properties", false, func() map[string]interface{} {
			return map[string]interface{}{"type": "object", "properties": nilMap}
		}},
		{"typed-nil-items", false, func() map[string]interface{} {
			return map[string]interface{}{"type": "array", "items": nilMap}
		}},
		{"nil-in-allof", false, func() map[string]interface{} {
			return map[string]interface{}{"allOf": []interface{}{nil, map[string]interface{}{"type": "object"}}}
		}},
		{"typed-slices", false, func() map[string]interface{} {
			return map[string]interface{}{"type": []string{"object", "string"}, "required": []string{"x"}, "enum": []interface{}{1}}
		}},
		{"typed-map-props", false, func() map[string]interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]map[string]interface{}{"x": {"type": "string"}}}
		}},
		{"empty", false, func() map[string]interface{} { return map[string]interface{}{} }},
		{"nil-schema", false, func() map[string]interface{} { return nil }},
		{"enum-cyclic-value", true, func() map[string]interface{} {
			m := map[string]interface{}{}
			m["self"] = m
			return map[string]interface{}{"enum": []interface{}{m}}
		}},
		{"const-cyclic-value", true, func() map[string]interface{} {
			m := map[string]interface{}{}
			m["self"] = m
			return map[string]interface{}{"const": m}
		}},
		{"default-cyclic-value", true, func() map[string]interface{} {
			m := map[string]interface{}{}
			m["self"] = m
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"default": m}}}
		}},
	}
	for _, kw := range []string{"properties", "items", "anyOf", "additionalProperties", "$defs"} {
		kw := kw
		goSchemas = append(goSchemas, struct {
			name   string
			cyclic bool
			f      func() map[string]interface{}
		}{"cyclic-" + kw, true, func() map[string]interface{} {
			return adversarial.CyclicSchema(kw)
		}})
	}
	for _, g := range goSchemas {
		g := g
		for _, pn := range []string{"root", "prop"} {
			pn := pn
			place := func(v interface{}) interface{} { return v }
			if pn == "prop" {
				place = func(v interface{}) interface{} { return map[string]interface{}{"x": v} }
			}
			sh := r110wfvShape{name: "go/" + g.name + "@" + pn, cyclic: g.cyclic, light: pn == "root" && g.name == "empty", schema: g.f, place: place}
			if g.cyclic {
				sh.only = []string{"nil", "string-a", "adv/ordinary-object", "adv/cyclic-map"}
			}
			out = append(out, sh)
		}
	}
	return out
}

// r110wfvCore are the kinds the non-root shapes run: one or two of each class.
var r110wfvCore = map[string]bool{
	"nil": true, "bool-true": true, "int": true, "uint64-max": true, "float64": true, "float64-integral": true, "float64-nan": true,
	"inf-pos": true, "neg-zero": true, "json-number-int": true, "string-empty": true, "string-a": true, "string-invalid-utf8": true,
	"bytes": true, "time": true, "func": true, "chan": true, "unsafe-pointer": true, "typed-nil-ptr": true, "typed-nil-map": true,
	"typed-nil-slice": true, "typed-nil-func": true, "nil-iface-in-slice": true, "nil-iface-in-map": true, "ptr-ptr-int": true,
	"slice-string": true, "map-string-string": true, "map-textkey": true, "unhashable-struct": true, "unhashable-array": true,
	"struct-tagged": true, "struct-embedded": true, "marshaler-ok": true, "marshaler-error": true, "marshaler-panic": true,
	"deep-chain-any-70": true, "shared-map-three-ways": true, "ordinary-nested-5": true,
	"self-struct-cycle": true, "cyclic-map-three-places": true, "adv/ordinary-object": true, "adv/cyclic-map": true,
	"ladder-8": true, "adv/marshaler-hides-cycle": true, "adv/self-pointer": true, "adv/ref-loop-schema": true,
}

// r111wfvDataDoubling is a schema DAG of n levels where level i applies level
// i+1 twice to the property "x": the value at depth d is visited 2^d times in
// short runs, so the per-value run cap does not end it.
func r111wfvDataDoubling(n int) string {
	defs := ""
	for i := 0; i < n; i++ {
		defs += fmt.Sprintf(`"d%d":{"allOf":[{"properties":{"x":{"$ref":"#/$defs/d%d"}}},{"properties":{"x":{"$ref":"#/$defs/d%d"}}}]},`, i, i+1, i+1)
	}
	defs += fmt.Sprintf(`"d%d":{"type":"string"}`, n)
	return `{"$defs":{` + defs + `},"$ref":"#/$defs/d0"}`
}
