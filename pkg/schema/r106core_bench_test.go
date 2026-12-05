package schema

import (
	"fmt"
	"strings"
	"testing"
)

func r106coreSchema() Schema {
	return NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"data":  map[string]interface{}{"type": "string"},
			"items": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number", "default": 1.0}, "b": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}}}}},
		},
	})
}

func BenchmarkR106coreValidateBigString(b *testing.B) {
	v := r106coreSchema().Validator()
	data := map[string]interface{}{"data": strings.Repeat("QUJD", 5<<20/4)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = v.Validate(data)
	}
}

func BenchmarkR106coreApplyDefaultsItems10k(b *testing.B) {
	s := r106coreSchema()
	items := make([]interface{}, 10000)
	for i := range items {
		items[i] = map[string]interface{}{"b": []interface{}{"x", "y"}}
	}
	data := map[string]interface{}{"items": items}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ApplyDefaults(data, s)
	}
}

func BenchmarkR106coreValidateItems10k(b *testing.B) {
	v := r106coreSchema().Validator()
	items := make([]interface{}, 10000)
	for i := range items {
		items[i] = map[string]interface{}{"a": 2.0, "b": []interface{}{"x", "y"}}
	}
	data := map[string]interface{}{"items": items}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = v.Validate(data)
	}
}

func BenchmarkR106coreValidateProps2000(b *testing.B) {
	props := map[string]interface{}{}
	data := map[string]interface{}{}
	for i := 0; i < 2000; i++ {
		k := fmt.Sprint("p", i)
		props[k] = map[string]interface{}{"type": "string"}
		data[k] = "v"
	}
	v := NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": props}).Validator()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = v.Validate(data)
	}
}

func BenchmarkR106coreUniqueItems(b *testing.B) {
	v := NewSimpleJSONSchema(map[string]interface{}{"type": "array", "uniqueItems": true}).Validator()
	items := make([]interface{}, 3000)
	for i := range items {
		items[i] = map[string]interface{}{"a": float64(i), "b": []interface{}{"x", "y"}}
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = v.Validate(items)
	}
}
