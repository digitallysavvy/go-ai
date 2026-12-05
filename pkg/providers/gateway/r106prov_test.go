package gateway

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// r106provOldPrune is the pruning walk as it was before the cycle guard
// (4f4eb4625), copied for the differential test.
func r106provOldPrune(v interface{}) (interface{}, bool) {
	switch c := v.(type) {
	case map[string]interface{}:
		var out map[string]interface{}
		for k, member := range c {
			if isNilProviderOption(member) {
				if out == nil {
					out = copyGatewayMembers(c)
				}
				delete(out, k)
				continue
			}
			if pruned, changed := r106provOldPrune(member); changed {
				if out == nil {
					out = copyGatewayMembers(c)
				}
				out[k] = pruned
			}
		}
		if out == nil {
			return c, false
		}
		return out, true
	case []interface{}:
		var out []interface{}
		for i, element := range c {
			if pruned, changed := r106provOldPrune(element); changed {
				if out == nil {
					out = append([]interface{}(nil), c...)
				}
				out[i] = pruned
			}
		}
		if out == nil {
			return c, false
		}
		return out, true
	}
	return v, false
}

type r106provOpts struct {
	Only   []string          `json:"only,omitempty"`
	Order  []string          `json:"order,omitempty"`
	Extra  map[string]string `json:"extra,omitempty"`
	Nested *r106provOpts     `json:"nested,omitempty"`
}

// r106provBigOptions builds a wide, deep, mixed options map with shared
// (acyclic) values, typed nils, empty containers, sub-slices of one array and
// named types.
func r106provBigOptions() map[string]interface{} {
	shared := map[string]interface{}{"gone": []string(nil), "keep": 1, "deep": []interface{}{map[string]interface{}{"x": (*r106provOpts)(nil), "y": "z"}}}
	backing := make([]interface{}, 6)
	for i := range backing {
		backing[i] = map[string]interface{}{"i": i, "n": map[string]string(nil)}
	}
	backing[5] = backing[:3] // a shorter view of the same array inside it: not a cycle
	gw := map[string]interface{}{
		"only":    []string{"a", "b"},
		"order":   []interface{}{"x", nil, "y"},
		"typed":   &r106provOpts{Only: []string{"o"}, Nested: &r106provOpts{Order: []string{"p"}}},
		"nilptr":  (*r106provOpts)(nil),
		"nilmap":  map[string]interface{}(nil),
		"nilnil":  nil,
		"empty":   map[string]interface{}{},
		"emptyl":  []interface{}{},
		"shared1": shared,
		"shared2": []interface{}{shared, shared, map[string]interface{}{"again": shared}},
		"view":    backing,
		"raw":     json.RawMessage(`{"a":[1,2]}`),
		"bytes":   []byte("abc"),
	}
	for i := 0; i < 300; i++ {
		gw[fmt.Sprintf("k%03d", i)] = map[string]interface{}{"v": []interface{}{i, shared, (*r106provOpts)(nil), map[string]interface{}{"q": []int(nil)}}}
	}
	return map[string]interface{}{"gateway": gw, "openai": map[string]interface{}{"a": shared}}
}

// For an acyclic options value (shared members, typed nils, empty containers,
// views of one array) the guarded walk produces exactly the old walk's JSON.
func TestR106provWirePruneMatchesTheUnguardedWalk(t *testing.T) {
	old, _ := r106provOldPrune(r106provBigOptions())
	want, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(gatewayWireProviderOptions(r106provBigOptions()))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("guarded prune differs from the old walk:\n got %s\nwant %s", got, want)
	}
	// A shared value is pruned and emitted at every place it appears.
	if c := countSub(string(got), `"keep":1`); c < 300 {
		t.Fatalf("shared value emitted %d times", c)
	}
}

func countSub(s, sub string) int {
	n := 0
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			n++
		}
	}
	return n
}

// A map that holds itself twice is the case the active-path set exists for:
// the depth cap alone still walks 2^10000 paths. The walk must end at once.
func TestR106provWirePruneCycleWithTwoSelfReferencesEnds(t *testing.T) {
	m := map[string]interface{}{"gone": (*r106provOpts)(nil)}
	m["a"] = m
	m["b"] = m
	l := []interface{}{nil, nil}
	l[0] = l
	l[1] = l
	done := make(chan map[string]interface{}, 1)
	go func() {
		done <- gatewayWireProviderOptions(map[string]interface{}{"gateway": m, "list": l})
	}()
	select {
	case out := <-done:
		if _, err := json.Marshal(out); err == nil {
			t.Fatal("a cyclic value encoded without an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pruning a map that holds itself twice did not end")
	}
}
