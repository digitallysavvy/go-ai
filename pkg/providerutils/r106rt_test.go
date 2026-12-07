package providerutils

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// r106rtOrderTreeRef is orderTree at 4f4eb4625 (before the cycle guard).
func r106rtOrderTreeRef(v interface{}, path string, orders map[string][]string) interface{} {
	switch x := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = r106rtOrderTreeRef(e, path, orders)
		}
		return out
	case []map[string]interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = r106rtOrderTreeRef(e, path, orders)
		}
		return out
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return v
	}
	obj := jsonorder.New()
	seen := map[string]bool{}
	for _, k := range orders[path] {
		if val, ok := m[k]; ok {
			seen[k] = true
			obj.Set(k, r106rtOrderTreeRef(val, joinPath(path, k), orders))
		}
	}
	rest := map[string]interface{}{}
	for k, val := range m {
		if !seen[k] {
			rest[k] = val
		}
	}
	for _, k := range jsonorder.FromMap(rest).Keys() {
		obj.Set(k, r106rtOrderTreeRef(rest[k], joinPath(path, k), orders))
	}
	return obj
}

// r106rtJSStringRef is JSString at 4f4eb4625.
func r106rtJSStringRef(v interface{}) string {
	switch x := v.(type) {
	case []interface{}:
		parts := make([]string, len(x))
		for i, el := range x {
			if el != nil {
				parts[i] = r106rtJSStringRef(el)
			}
		}
		return strings.Join(parts, ",")
	default:
		return JSString(v)
	}
}

func TestR106rtStringifyOrderedDifferential(t *testing.T) {
	orders := map[string][]string{"": {"type", "value", "b"}, "a": {"z", "x"}, "a.items": {"type"}, "v": {"properties", "type"}, "v.properties": {"10", "a"}}
	for seed := int64(0); seed < 800; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v := map[string]interface{}{
			"v": g.value(6), "a": g.value(5), "type": "object",
			"typed": []map[string]interface{}{{"b": 1.0, "a": []interface{}{}}, {"z": nil}},
			"emp":   map[string]interface{}{}, "nilm": map[string]interface{}(nil), "raw": json.RawMessage(`{"b":1,"a":2}`),
		}
		got := StringifyOrdered(v, orders)
		want := jsonorder.Stringify(r106rtOrderTreeRef(v, "", orders))
		if got != want {
			t.Fatalf("seed %d: StringifyOrdered differs\n got  %s\n want %s", seed, got, want)
		}
		if strings.Contains(got, "null") != strings.Contains(want, "null") {
			t.Fatalf("seed %d: null count differs", seed)
		}
	}
}

// A map shared between two places is written at both, never cut as a cycle,
// and a later sibling is ordered after an earlier one returned.
func TestR106rtStringifyOrderedSharedTwice(t *testing.T) {
	shared := map[string]interface{}{"b": 1.0, "a": 2.0}
	got := StringifyOrdered(map[string]interface{}{"x": shared, "y": []interface{}{shared, shared}, "z": shared}, nil)
	want := `{"x":{"a":2,"b":1},"y":[{"a":2,"b":1},{"a":2,"b":1}],"z":{"a":2,"b":1}}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestR106rtJSStringDifferential(t *testing.T) {
	for seed := int64(0); seed < 600; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v := g.value(6)
		if got, want := JSString(v), r106rtJSStringRef(v); got != want {
			t.Fatalf("seed %d: JSString = %q, want %q", seed, got, want)
		}
	}
	shared := []interface{}{"a", nil, 1.0}
	if got := JSString([]interface{}{shared, shared, []interface{}{shared}}); got != "a,,1,a,,1,a,,1" {
		t.Fatalf("shared array = %q", got)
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
