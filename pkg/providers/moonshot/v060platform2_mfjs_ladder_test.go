package moonshot

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// Ruling 43: the MFJS copy answers a re-visited subschema from the budget's
// memo (Remember/Reuse), so a shared-subschema ladder is rejected after about
// the probe plus a few values per level instead of the whole budget.
func TestV060platform2MFJSLadderRejectedAfterFewVisits(t *testing.T) {
	for _, levels := range []int{24, 48} {
		b := cycleguard.NewBudget(cycleguard.WorkLimit)
		mfjsOrdered(r113dagSchema(levels), b)
		if !b.Exceeded() {
			t.Fatalf("%d levels: not rejected", levels)
		}
		t.Logf("MFJS ladder of %d levels: %d values visited, %d units charged", levels, b.Steps(), b.Total())
		if bound := 4*65536 + 64*levels; b.Steps() > bound { // 65,536: the probe start
			t.Fatalf("%d levels: %d values visited, bound %d", levels, b.Steps(), bound)
		}
		if _, err := NormalizeJSONSchemaForMFJS(r113dagSchema(levels)); err == nil || !strings.Contains(err.Error(), "too many times") {
			t.Fatalf("%d levels: err = %v", levels, err)
		}
	}
}

// A kept schema with shared subschemas gives the same result as the
// unshared one, and no object or list of the result is shared.
func TestV060platform2MFJSSharedSchemaKeptUnshared(t *testing.T) {
	shared := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}}, "required": []interface{}{"x"}}
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	props := schema["properties"].(map[string]interface{})
	for _, k := range []string{"a", "b", "c", "d"} {
		props[k] = shared
	}
	got, err := NormalizeJSONSchemaForMFJS(schema)
	if err != nil {
		t.Fatal(err)
	}
	plain := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	for _, k := range []string{"a", "b", "c", "d"} {
		plain["properties"].(map[string]interface{})[k] = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"type": "string"}}, "required": []interface{}{"x"}}
	}
	want, err := NormalizeJSONSchemaForMFJS(plain)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shared schema = %v, want %v", got, want)
	}
	seen := map[uintptr]bool{}
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			p := reflect.ValueOf(x).Pointer()
			if seen[p] {
				t.Fatalf("a map is shared in the result")
			}
			seen[p] = true
			for _, e := range x {
				walk(e)
			}
		case []interface{}:
			if len(x) > 0 {
				p := reflect.ValueOf(x).Pointer()
				if seen[p] {
					t.Fatalf("a list is shared in the result")
				}
				seen[p] = true
			}
			for _, e := range x {
				walk(e)
			}
		case *jsonorder.Object:
			t.Fatalf("ordered object in a map result")
		}
	}
	walk(got)
	// the shared input is not changed
	if _, ok := shared["properties"].(map[string]interface{})["x"]; !ok || len(shared) != 3 {
		t.Fatalf("input changed: %v", shared)
	}
}
