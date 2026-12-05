package workflow

import (
	"fmt"
	"testing"
)

type r110wfvBenchItem struct {
	ID   int      `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags"`
}

// r110wfvBenchNested is an ordinary tool input: 5 levels, about 200 values.
func r110wfvBenchNested() (map[string]interface{}, map[string]interface{}) {
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"a": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"b": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
				"c": map[string]interface{}{"type": "array", "items": map[string]interface{}{
					"type": "object", "properties": map[string]interface{}{
						"d": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
							"s": map[string]interface{}{"type": "string"}, "n": map[string]interface{}{"type": "integer"}}}}}}}}}}}}
	var items []interface{}
	for i := 0; i < 20; i++ {
		d := map[string]interface{}{}
		for j := 0; j < 4; j++ {
			d[fmt.Sprintf("k%d", j)] = j
		}
		d["s"], d["n"] = "x", float64(i)
		items = append(items, map[string]interface{}{"d": d, "id": float64(i)})
	}
	return schema, map[string]interface{}{"a": map[string]interface{}{"b": map[string]interface{}{"c": items}}}
}

func BenchmarkR110wfvOrdinaryNested(b *testing.B) {
	schema, in := r110wfvBenchNested()
	def := SerializableToolDef{Name: "t", Parameters: schema}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ValidateSerializableToolInput(def, in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR110wfvArrayOfStructs10k(b *testing.B) {
	schema := map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object",
		"properties": map[string]interface{}{"id": map[string]interface{}{"type": "integer"}, "name": map[string]interface{}{"type": "string"}, "tags": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}}}}}
	in := make([]r110wfvBenchItem, 10000)
	for i := range in {
		in[i] = r110wfvBenchItem{ID: i, Name: "n", Tags: []string{"a", "b"}}
	}
	def := SerializableToolDef{Name: "t", Parameters: schema}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ValidateSerializableToolInput(def, in); err != nil {
			b.Fatal(err)
		}
	}
}
