package registry

import (
	"math/rand"
	"reflect"
	"testing"
)

func r106rtCloneRef(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		if nested, ok := v.(map[string]interface{}); ok {
			out[k] = r106rtCloneRef(nested)
			continue
		}
		out[k] = v
	}
	return out
}

func TestR106rtCloneMapDifferentialAndDeep(t *testing.T) {
	for seed := int64(0); seed < 600; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		m, _ := g.value(6).(map[string]interface{})
		got, want := cloneMap(m), r106rtCloneRef(m)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: cloneMap differs", seed)
		}
	}
	// Still a deep copy: nested maps are new, also the ones shared twice.
	shared := map[string]interface{}{"k": map[string]interface{}{"d": 1}}
	in := map[string]interface{}{"a": shared, "b": shared, "c": map[string]interface{}{"d": shared}}
	out := cloneMap(in)
	out["a"].(map[string]interface{})["k"].(map[string]interface{})["d"] = 2
	out["b"].(map[string]interface{})["k"].(map[string]interface{})["d"] = 3
	out["c"].(map[string]interface{})["d"].(map[string]interface{})["k"].(map[string]interface{})["d"] = 4
	if shared["k"].(map[string]interface{})["d"] != 1 {
		t.Fatal("cloneMap shares nested maps with its input")
	}
	if out["a"].(map[string]interface{})["k"].(map[string]interface{})["d"] != 2 || out["b"].(map[string]interface{})["k"].(map[string]interface{})["d"] != 3 {
		t.Fatal("a value shared twice came back as one copy")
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
