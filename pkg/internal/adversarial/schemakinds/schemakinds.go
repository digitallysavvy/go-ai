// Package schemakinds adds the schema wrapper kinds to the adversarial kind
// list: a cyclic or ordinary JSON Schema map hidden behind schema.Schema,
// schema.Validator, *schema.SimpleJSONSchema, *schema.JSONSchemaValidator,
// *schema.OrderedSchema, a user-defined Schema, and a Validator nested in a
// map or slice, plus typed-nil and zero wrappers.
//
// These are the kinds behind the round-107 class (a guard that checks the
// wrapper while the walk recurses into the map it resolves to). Call
// Register once from a test (it is idempotent); a package that cannot import
// this one (pkg/schema, an import cycle) builds its own Kind values with
// adversarial.RegisterKinds.
//
// Kind names are "schema-<wrapper>-<base>", for example
// "schema-simple-cyclic-map". Every wrapper kind sets Resolved to the plain
// map the wrapper resolves to, so a test can compare a wrapper call with the
// resolved-map call.
package schemakinds

import (
	"encoding/json"
	"reflect"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Custom is a user-defined type that is both a schema.Schema and a
// schema.Validator, so it passes through any entry that type-switches on
// either interface without being one of the SDK's own types.
type Custom struct{ M map[string]any }

// Validator implements schema.Schema.
func (c *Custom) Validator() schema.Validator { return c }

// Validate implements schema.Validator.
func (c *Custom) Validate(any) error { return nil }

// JSONSchema implements schema.Validator.
func (c *Custom) JSONSchema() map[string]any {
	if c == nil {
		return nil
	}
	return c.M
}

// NilValidator is a Schema whose Validator is nil.
type NilValidator struct{}

// Validator implements schema.Schema.
func (NilValidator) Validator() schema.Validator { return nil }

type base struct {
	name   string
	cyclic bool
	build  func() map[string]any
}

var bases = []base{
	{"cyclic-map", true, adversarial.CyclicMap},
	{"cyclic-two-branch", true, adversarial.CyclicMapTwoBranch},
	{"cyclic-properties", true, func() map[string]any { return adversarial.CyclicSchema("properties") }},
	{"cyclic-items", true, func() map[string]any { return adversarial.CyclicSchema("items") }},
	{"cyclic-anyof", true, func() map[string]any { return adversarial.CyclicSchema("anyOf") }},
	{"cyclic-additional-properties", true, func() map[string]any { return adversarial.CyclicSchema("additionalProperties") }},
	{"cyclic-defs", true, func() map[string]any { return adversarial.CyclicSchema("$defs") }},
	{"ordinary", false, adversarial.OrdinarySchema},
	{"ref-loop", false, adversarial.RefLoopSchema},
}

type wrapper struct {
	name string
	wrap func(m map[string]any) any
}

var wrappers = []wrapper{
	{"simple", func(m map[string]any) any { return schema.NewSimpleJSONSchema(m) }},
	{"validator", func(m map[string]any) any { return schema.NewJSONSchema(m) }},
	{"custom", func(m map[string]any) any { return &Custom{M: m} }},
	{"in-map", func(m map[string]any) any { return map[string]any{"schema": schema.NewSimpleJSONSchema(m)} }},
	{"in-map-validator", func(m map[string]any) any { return map[string]any{"schema": schema.NewJSONSchema(m)} }},
	{"in-slice", func(m map[string]any) any { return []any{schema.NewSimpleJSONSchema(m)} }},
	{"as-schema-interface", func(m map[string]any) any { var s schema.Schema = schema.NewSimpleJSONSchema(m); return s }},
	{"as-validator-interface", func(m map[string]any) any { var v schema.Validator = schema.NewJSONSchema(m); return v }},
}

// WrapperNames lists the wrapper names (the middle part of a kind name).
func WrapperNames() []string {
	var out []string
	for _, w := range wrappers {
		out = append(out, w.name)
	}
	return out
}

func mk(name string, cyclic bool, build func() any, resolved func() any, note string) adversarial.Kind {
	return adversarial.Kind{
		Name: name, Group: adversarial.GroupSchema, Cyclic: cyclic,
		JSON: adversarial.Oracle(build()), Build: build, Resolved: resolved, Note: note,
	}
}

// Kinds returns the wrapper kinds (a fresh slice).
func Kinds() []adversarial.Kind {
	var out []adversarial.Kind
	for _, w := range wrappers {
		for _, b := range bases {
			w, b := w, b
			out = append(out, mk("schema-"+w.name+"-"+b.name, b.cyclic,
				func() any { return w.wrap(b.build()) },
				func() any { return b.build() },
				"L58 L59 L31: "+b.name+" schema behind "+w.name))
		}
	}
	ordered := func() any {
		o, err := schema.NewOrderedSchema(mustJSON(adversarial.OrdinarySchema()))
		if err != nil {
			panic(err)
		}
		return o
	}
	out = append(out,
		mk("schema-ordered-ordinary", false, ordered, func() any { return ordered().(*schema.OrderedSchema).JSONSchema() },
			"*OrderedSchema built from JSON text (a cyclic one cannot be built outside pkg/schema)"),
		mk("schema-ordered-in-map", false, func() any { return map[string]any{"schema": ordered()} }, func() any { return adversarial.OrdinarySchema() },
			"*OrderedSchema nested in a map"),
		mk("schema-typed-nil-simple", false, func() any { return (*schema.SimpleJSONSchema)(nil) }, nil, "typed nil *SimpleJSONSchema"),
		mk("schema-typed-nil-validator", false, func() any { return (*schema.JSONSchemaValidator)(nil) }, nil, "typed nil *JSONSchemaValidator"),
		mk("schema-typed-nil-ordered", false, func() any { return (*schema.OrderedSchema)(nil) }, nil, "typed nil *OrderedSchema"),
		mk("schema-typed-nil-custom", false, func() any { return (*Custom)(nil) }, nil, "typed nil user-defined schema"),
		mk("schema-zero-simple", false, func() any { return &schema.SimpleJSONSchema{} }, nil, "zero SimpleJSONSchema (nil validator)"),
		mk("schema-nil-validator", false, func() any { return NilValidator{} }, nil, "Schema whose Validator() is nil"),
		mk("schema-struct-recursive-type", false,
			func() any { return schema.NewSimpleStructSchema(reflect.TypeOf(adversarial.Node{})) },
			nil, "L10: struct schema of a recursive Go type (the value is acyclic, the type is not)"),
	)
	return out
}

func mustJSON(v any) []byte {
	if err := cycleguard.CheckEncode(v); err != nil {
		panic(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

var once sync.Once

// Register adds Kinds to the adversarial kind list. It is idempotent.
func Register() { once.Do(func() { adversarial.RegisterKinds(Kinds()...) }) }
