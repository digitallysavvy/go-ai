package moonshot

import (
	"encoding/json"
	"fmt"
	"testing"
)

func r114integSubschema(c int) map[string]interface{} {
	obj := map[string]interface{}{"type": "object"}
	cur := obj
	for i := 1; i < c; i++ {
		n := map[string]interface{}{"type": "string", "description": fmt.Sprintf("d%d", i)}
		cur[fmt.Sprintf("c%d", i)] = n
		if i%4 == 0 {
			cur = n
		}
	}
	return obj
}

// Round 114 integrator (verification of the revdag re-visit budget): a
// subschema shared by 1,000 properties normalizes exactly like the same
// schema built without sharing (measured on exports: 100-map subschemas x
// 1,000 accepted as at 8c5fdb72b; 1,000-map subschemas x 1,000, a 45 MB
// schema, exceeded round 114's 2^18 re-visit budget where 8c5fdb72b and
// v0.5.2 accept it; round 115's cycleguard.Budget accepts it).
func TestR114integMFJSKeepsASubschemaSharedByAThousandProperties(t *testing.T) {
	for _, c := range []int{10, 100} {
		shared := r114integSubschema(c)
		sp, pp := map[string]interface{}{}, map[string]interface{}{}
		for i := 0; i < 1000; i++ {
			sp[fmt.Sprintf("p%d", i)] = shared
			pp[fmt.Sprintf("p%d", i)] = r114integSubschema(c)
		}
		got, err := NormalizeJSONSchemaForMFJS(map[string]interface{}{"type": "object", "properties": sp})
		if err != nil {
			t.Fatalf("%d-map subschema x 1,000: %v", c, err)
		}
		want, err := NormalizeJSONSchemaForMFJS(map[string]interface{}{"type": "object", "properties": pp})
		if err != nil {
			t.Fatal(err)
		}
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		if string(gb) != string(wb) {
			t.Fatalf("%d-map subschema x 1,000: shared form differs from the plain form", c)
		}
	}
}
