package schema

import (
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// The inputs are the ones of the round-106 benchmarks (r106core_bench_test.go),
// with the element counts cut to keep the -race run short.

func perfItems(n int, withA bool) map[string]interface{} {
	items := make([]interface{}, n)
	for i := range items {
		m := map[string]interface{}{"b": []interface{}{"x", "y"}}
		if withA {
			m["a"] = 2.0
		}
		items[i] = m
	}
	return map[string]interface{}{"items": items}
}

func perfProps(n int) (*SimpleJSONSchema, map[string]interface{}) {
	props := map[string]interface{}{}
	data := map[string]interface{}{}
	for i := 0; i < n; i++ {
		k := fmt.Sprint("p", i)
		props[k] = map[string]interface{}{"type": "string"}
		data[k] = "v"
	}
	return NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": props}), data
}

func perfUnique(n int) []interface{} {
	items := make([]interface{}, n)
	for i := range items {
		items[i] = map[string]interface{}{"a": float64(i), "b": []interface{}{"x", "y"}}
	}
	return items
}

// TestPerfGate holds the allocations and bytes of the validator and default
// filler to the baseline x 1.5. It fails when the uniqueItems key walks each
// element twice (a per-element cycle check) or builds a hash set per walk.
func TestPerfGate(t *testing.T) {
	cases := []struct {
		name string
		op   func() func()
	}{
		{"ApplyDefaultsItems2k", func() func() {
			s, data := r106coreSchema(), perfItems(2000, false)
			return func() { ApplyDefaults(data, s) }
		}},
		{"ValidateItems2k", func() func() {
			v, data := r106coreSchema().Validator(), perfItems(2000, true)
			return func() { _ = v.Validate(data) }
		}},
		{"ValidateProps500", func() func() {
			s, data := perfProps(500)
			v := s.Validator()
			return func() { _ = v.Validate(data) }
		}},
		{"ValidateBigString5MB", func() func() {
			v := r106coreSchema().Validator()
			data := map[string]interface{}{"data": strings.Repeat("QUJD", 5<<20/4)}
			return func() { _ = v.Validate(data) }
		}},
		{"ApplyDefaultsProps2000", func() func() {
			// A 2,000-property schema whose properties carry defaults.
			props := map[string]interface{}{}
			for i := 0; i < 2000; i++ {
				props[fmt.Sprint("p", i)] = map[string]interface{}{"type": "string", "default": "d"}
			}
			s := NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": props})
			data := map[string]interface{}{}
			return func() { ApplyDefaults(data, s) }
		}},
		{"UniqueItemsNumbers1k", func() func() {
			v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
			items := make([]interface{}, 1000)
			for i := range items {
				items[i] = float64(i)
			}
			return func() { _ = v.Validate(items) }
		}},
		{"UniqueItemsStrings1k", func() func() {
			v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
			items := make([]interface{}, 1000)
			for i := range items {
				items[i] = fmt.Sprint("item-", i)
			}
			return func() { _ = v.Validate(items) }
		}},
		{"UniqueItemsFlatMaps1k", func() func() {
			v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
			items := make([]interface{}, 1000)
			for i := range items {
				items[i] = map[string]interface{}{"a": float64(i)}
			}
			return func() { _ = v.Validate(items) }
		}},
		{"UniqueItems1k", func() func() {
			v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
			items := perfUnique(1000)
			return func() { _ = v.Validate(items) }
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			perfgate.Check(t, "schema/"+c.name, c.op())
		})
	}
}

// TestScaling holds the cost at 8n over the cost at n to linear (bound 14).
func TestScaling(t *testing.T) {
	t.Run("UniqueItems", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "schema/UniqueItems", N: 125, Build: func(n int) func() {
			v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
			items := perfUnique(n)
			return func() { _ = v.Validate(items) }
		}})
	})
	t.Run("ValidateItems", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "schema/ValidateItems", N: 125, Build: func(n int) func() {
			v, data := r106coreSchema().Validator(), perfItems(n, true)
			return func() { _ = v.Validate(data) }
		}})
	})
	t.Run("ApplyDefaultsItems", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "schema/ApplyDefaultsItems", N: 125, Build: func(n int) func() {
			s, data := r106coreSchema(), perfItems(n, false)
			return func() { ApplyDefaults(data, s) }
		}})
	})
	t.Run("ValidateProps", func(t *testing.T) {
		perfgate.CheckScaling(t, perfgate.Scale{ID: "schema/ValidateProps", N: 62, Build: func(n int) func() {
			s, data := perfProps(n)
			v := s.Validator()
			return func() { _ = v.Validate(data) }
		}})
	})
}
