package providerutils

import (
	"reflect"
	"testing"
)

// A sub-slice that shares the backing array start of its parent is a different
// value (shorter), not a cycle: it is cleaned like any other.
func TestR104utilSubSliceSharingStartIsNotACycle(t *testing.T) {
	var nilPtr *int
	parent := make([]interface{}, 2)
	parent[0] = map[string]interface{}{"gone": nilPtr, "keep": 1}
	parent[1] = parent[:1]
	got := NormalizeOptionsJSON(map[string]interface{}{"p": map[string]interface{}{"v": parent}})
	want := map[string]interface{}{"v": []interface{}{
		map[string]interface{}{"keep": float64(1)},
		[]interface{}{map[string]interface{}{"keep": float64(1)}},
	}}
	if !reflect.DeepEqual(got["p"], want) {
		t.Fatalf("got %#v\nwant %#v", got["p"], want)
	}
}

// A cycle is detected where it closes (the repeated value is left as it is),
// not only by the depth cap: with several self references the walk would
// otherwise branch 2^cap times. Values shared without a cycle (the same map
// under two keys, the same slice in two slots) are cleaned and emitted twice.
func TestR104utilCycleIsCutWhereItCloses(t *testing.T) {
	var nilPtr *int
	cyc := map[string]interface{}{"gone": nilPtr}
	cyc["self"] = cyc
	out, ok := cleanOptionValue(cyc)
	m, isMap := out.(map[string]interface{})
	if !ok || !isMap {
		t.Fatalf("cleanOptionValue = %#v, %v", out, ok)
	}
	if _, present := m["gone"]; present {
		t.Fatalf("typed nil kept: %#v", m)
	}
	if reflect.ValueOf(m["self"]).Pointer() != reflect.ValueOf(cyc).Pointer() {
		t.Fatal("the cycle was unrolled instead of cut where it closes")
	}
	// Several self references terminate quickly.
	multi := map[string]interface{}{}
	for _, k := range []string{"a", "b", "c", "d"} {
		multi[k] = multi
	}
	if _, ok := cleanOptionValue(multi); !ok {
		t.Fatal("multi-cycle value reported absent")
	}
	// Shared, not cyclic.
	shared := map[string]interface{}{"n": nilPtr, "v": 1}
	list := []interface{}{shared}
	got := NormalizeOptionsJSON(map[string]interface{}{"x": shared, "y": shared, "l": []interface{}{list, list}})
	want := map[string]interface{}{"v": float64(1)}
	if !reflect.DeepEqual(got["x"], want) || !reflect.DeepEqual(got["y"], want) ||
		!reflect.DeepEqual(got["l"], []interface{}{[]interface{}{want}, []interface{}{want}}) {
		t.Fatalf("shared values: %#v", got)
	}
}
