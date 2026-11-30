package ai

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestR110corefixMergeUIMapsOrdinary(t *testing.T) {
	base := map[string]any{"a": map[string]any{"x": 1, "y": map[string]any{"z": 1}}, "b": "s", "c": map[string]any{"k": 1}, "d": []any{1}}
	in := map[string]any{"a": map[string]any{"y": map[string]any{"w": 2}, "n": 3}, "b": map[string]any{"o": 1}, "c": 5, "__proto__": map[string]any{"p": 1}, "e": map[string]any{"q": 1}}
	got := mergeUIMaps(base, in)
	want := map[string]any{
		"a": map[string]any{"x": 1, "y": map[string]any{"z": 1, "w": 2}, "n": 3},
		"b": map[string]any{"o": 1}, "c": 5, "d": []any{1}, "e": map[string]any{"q": 1},
	}
	if g, w := r110corefixJSON(got), r110corefixJSON(want); g != w {
		t.Fatalf("got %s, want %s", g, w)
	}
	// the merged value does not alias base
	got["a"].(map[string]any)["x"] = 9
	got["a"].(map[string]any)["y"].(map[string]any)["z"] = 9
	got["d"].([]any)[0] = 9
	if r110corefixJSON(base["a"]) != `{"x":1,"y":{"z":1}}` || !reflect.DeepEqual(base["d"], []any{1}) {
		t.Errorf("merge changed or shares base: %v", base)
	}
}

// Merging two chains nested thousands of levels deep cloned the rest of the
// chain at every level (TH-H1-2).
func TestR110corefixMergeUIMapsDeepChainIsLinear(t *testing.T) {
	chain := func(n int) map[string]any {
		m := map[string]any{"leaf": 1}
		for i := 0; i < n; i++ {
			m = map[string]any{"k": m, "i": i}
		}
		return m
	}
	done := make(chan map[string]any, 1)
	start := time.Now()
	go func() { done <- mergeUIMaps(chain(8000), chain(8000)) }()
	select {
	case got := <-done:
		if got["i"] != 7999 {
			t.Errorf("merged top level: %v", got["i"])
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("merge of two 8000-level chains did not finish in 4 s (quadratic)")
	}
	t.Logf("took %v", time.Since(start))
}

func r110corefixJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
