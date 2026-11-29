package prompt

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
)

func r106rtJSONShapedRef(v interface{}) bool {
	switch x := v.(type) {
	case nil, string, bool, float64:
		return true
	case map[string]interface{}:
		for _, e := range x {
			if !r106rtJSONShapedRef(e) {
				return false
			}
		}
		return true
	case []interface{}:
		for _, e := range x {
			if !r106rtJSONShapedRef(e) {
				return false
			}
		}
		return true
	}
	return false
}

func r106rtHasRefRef(value interface{}) bool {
	switch v := value.(type) {
	case []interface{}:
		for _, item := range v {
			if r106rtHasRefRef(item) {
				return true
			}
		}
		return false
	case map[string]interface{}:
		for key, nested := range v {
			if key == "$ref" || r106rtHasRefRef(nested) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// r106rtMergeRef is mergeProviderOptionsDeep at 4f4eb4625.
func r106rtMergeRef(base, overrides map[string]interface{}) map[string]interface{} {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}
	result := make(map[string]interface{}, intsafe.AddCap(len(base), len(overrides)))
	for k, v := range base {
		result[k] = v
	}
	for k, v := range overrides {
		if k == "__proto__" || k == "constructor" || k == "prototype" {
			continue
		}
		if baseVal, ok := result[k]; ok {
			if overrideMap, ok1 := optionsObject(v); ok1 {
				if baseMap, ok2 := optionsObject(baseVal); ok2 {
					result[k] = r106rtMergeRef(baseMap, overrideMap)
					continue
				}
			}
		}
		result[k] = v
	}
	return result
}

type r106rtOpts struct {
	A string `json:"a,omitempty"`
	B *int   `json:"b,omitempty"`
}

func TestR106rtPromptWalkersDifferential(t *testing.T) {
	one := 1
	for seed := int64(0); seed < 800; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v, w := g.value(6), g.value(6)
		if got, want := anthropicJSONShaped(v), r106rtJSONShapedRef(v); got != want {
			t.Fatalf("seed %d: anthropicJSONShaped = %v, was %v", seed, got, want)
		}
		if got, want := containsJSONSchemaReference(v), r106rtHasRefRef(v); got != want {
			t.Fatalf("seed %d: containsJSONSchemaReference = %v, was %v", seed, got, want)
		}
		typed := map[string]interface{}{"v": v, "n": 1, "t": map[string]string{"x": "y"}, "s": &r106rtOpts{A: "a"}, "nm": map[string]interface{}(nil), "nil": nil}
		if got, want := anthropicJSONShaped(typed), r106rtJSONShapedRef(typed); got != want {
			t.Fatalf("seed %d: typed anthropicJSONShaped = %v, was %v", seed, got, want)
		}
		sets := [][2]map[string]interface{}{}
		bm, _ := v.(map[string]interface{})
		om, _ := w.(map[string]interface{})
		sets = append(sets, [2]map[string]interface{}{bm, om})
		sets = append(sets, [2]map[string]interface{}{
			{"p": bm, "q": map[string]interface{}{"r": bm, "k": 1}, "s": &r106rtOpts{A: "base", B: &one}, "t": map[string]string{"a": "b"}, "u": (*r106rtOpts)(nil), "m": map[string]interface{}(nil), "constructor": 1},
			{"p": om, "q": map[string]interface{}{"r": om, "k": nil}, "s": map[string]interface{}{"a": "over"}, "t": map[string]interface{}{"c": "d"}, "u": map[string]interface{}{"z": 1}, "m": map[string]interface{}{"z": 1}, "__proto__": 2},
		})
		for i, pair := range sets {
			if got, want := mergeProviderOptionsDeep(pair[0], pair[1]), r106rtMergeRef(pair[0], pair[1]); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d set %d: merge differs\n got  %#v\n want %#v", seed, i, got, want)
			}
		}
	}
}

// A map shared between base and override (or twice in the override) is not a
// cycle: it is merged at every place.
func TestR106rtMergeSharedMapsAreNotCycles(t *testing.T) {
	shared := map[string]interface{}{"x": map[string]interface{}{"y": 1.0}}
	base := map[string]interface{}{"a": shared, "b": shared, "c": map[string]interface{}{"d": shared}}
	over := map[string]interface{}{"a": shared, "b": map[string]interface{}{"x": map[string]interface{}{"z": 2.0}}, "c": map[string]interface{}{"d": shared}}
	got := mergeProviderOptionsDeep(base, over)
	want := r106rtMergeRef(base, over)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	if bx := got["b"].(map[string]interface{})["x"].(map[string]interface{}); bx["y"] != 1.0 || bx["z"] != 2.0 {
		t.Fatalf("b.x = %#v: the override of a shared base map did not merge", bx)
	}
	// The inputs are not modified.
	if len(shared["x"].(map[string]interface{})) != 1 {
		t.Fatal("shared base map modified")
	}
}

// r106rtGen builds a random acyclic JSON-like value. A pool of earlier
// containers is reused so some sub-values are shared (same map or slice
// reachable twice, never a cycle).
type r106rtGen struct {
	r    *rand.Rand
	pool []interface{}
}

func (g *r106rtGen) value(depth int) interface{} {
	n := g.r.Intn(12)
	if depth <= 0 && n > 5 {
		n = g.r.Intn(6)
	}
	switch n {
	case 0:
		return nil
	case 1:
		return g.str()
	case 2:
		return float64(g.r.Intn(100)) / 4
	case 3:
		return g.r.Intn(2) == 0
	case 4:
		return g.str()
	case 5:
		return g.str()
	case 6, 7:
		m := map[string]interface{}{}
		for i, c := 0, g.r.Intn(5); i < c; i++ {
			m[g.key()] = g.value(depth - 1)
		}
		g.pool = append(g.pool, m)
		return m
	case 8, 9:
		s := make([]interface{}, g.r.Intn(5))
		for i := range s {
			s[i] = g.value(depth - 1)
		}
		g.pool = append(g.pool, s)
		return s
	default:
		if len(g.pool) > 0 {
			return g.pool[g.r.Intn(len(g.pool))]
		}
		return g.str()
	}
}

func (g *r106rtGen) key() string {
	keys := []string{"a", "b", "type", "value", "$ref", "properties", "items", "$source", "0", "1", "10", "z", "x-mcp-header"}
	return keys[g.r.Intn(len(keys))]
}

func (g *r106rtGen) str() string {
	strs := []string{"", "x", "/work/dir/file.txt", "/work/dir", "a,b", "gateway-api-key", "héllo", "1", "string", "object", "$ref"}
	return strs[g.r.Intn(len(strs))]
}
