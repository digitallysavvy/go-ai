package moonshot

import (
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r115budgetSubschema(c, places int) map[string]interface{} {
	props := map[string]interface{}{}
	for i := 0; i < c; i++ {
		props[fmt.Sprintf("k%04d", i)] = map[string]interface{}{"type": "string", "description": "d"}
	}
	sub := map[string]interface{}{"type": "object", "properties": props}
	pp := map[string]interface{}{}
	for i := 0; i < places; i++ {
		pp[fmt.Sprintf("p%04d", i)] = sub
	}
	return map[string]interface{}{"type": "object", "properties": pp}
}

func r115budgetLadderSchema(k int) map[string]interface{} {
	m := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	for i := 0; i < k; i++ {
		m = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": m, "b": m}}
	}
	return m
}

// A plain schema of any size is accepted (2M properties x 4 keys is the
// 10M-value case under R115_BIG).
func TestR115budgetMFJSPlainSchemaAccepted(t *testing.T) {
	n := 100_000
	if os.Getenv("R115_BIG") != "" {
		n = 2_000_000
	}
	props := make(map[string]interface{}, n)
	for i := 0; i < n; i++ {
		props[fmt.Sprintf("p%07d", i)] = map[string]interface{}{"type": "string", "description": "d", "title": "t"}
	}
	out, err := NormalizeJSONSchemaForMFJS(map[string]interface{}{"type": "object", "properties": props})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(out.(map[string]interface{})["properties"].(map[string]interface{})); got != n {
		t.Fatalf("kept %d of %d properties", got, n)
	}
}

// A 1,000-map subschema shared by 1,000 properties (the schema is 45 MB as
// text) is accepted, as at v0.5.2 and 8c5fdb72b; the result equals the
// normalization of one copy repeated.
func TestR115budgetMFJSModestSharingAccepted(t *testing.T) {
	for _, c := range []int{100, 1000} {
		out, err := NormalizeJSONSchemaForMFJS(r115budgetSubschema(c, 1000))
		if err != nil {
			t.Fatalf("%d-map subschema shared by 1,000 properties rejected: %v", c, err)
		}
		props := out.(map[string]interface{})["properties"].(map[string]interface{})
		if len(props) != 1000 {
			t.Fatalf("%d properties", len(props))
		}
		one, err := NormalizeJSONSchemaForMFJS(r115budgetSubschema(c, 1))
		if err != nil {
			t.Fatal(err)
		}
		first := one.(map[string]interface{})["properties"].(map[string]interface{})["p0000"]
		for k, v := range props {
			if !reflect.DeepEqual(v, first) {
				t.Fatalf("%d-map subschema: property %s differs from the unshared form", c, k)
			}
		}
	}
}

func TestR115budgetMFJSLaddersRejectedAfterBoundedWork(t *testing.T) {
	// the memory of a failing call is linear in the limit: the matrix runs at
	// 1/8 of it (the real limit costs about 1.2 GB, measured, round 115 review)
	old := mfjsMaxWork
	mfjsMaxWork = cycleguard.WorkLimit / 8
	defer func() { mfjsMaxWork = old }()
	for _, k := range []int{24, 30, 40, 60} {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		_, err := NormalizeJSONSchemaForMFJS(r115budgetLadderSchema(k))
		runtime.ReadMemStats(&b)
		if err == nil || !strings.Contains(err.Error(), "repeats shared subschemas") {
			t.Fatalf("%d levels: %v", k, err)
		}
		if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 300 {
			t.Fatalf("%d levels: allocated %d MB before failing closed", k, mb)
		}
	}
	for _, l := range adversarial.Ladders[:2] {
		_ = l // the schema ladders above are the MFJS shape; map / slice ladders are not schemas
	}
}
