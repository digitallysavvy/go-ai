package middleware

import (
	"math/rand"
	"reflect"
	"testing"
)

// r106rtDeepMergeRef is deepMergeProviderOptions at 4f4eb4625.
func r106rtDeepMergeRef(base, overrides map[string]interface{}) map[string]interface{} {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}
	result := make(map[string]interface{}, len(base)+len(overrides))
	for k, v := range base {
		result[k] = v
	}
	for k, v := range overrides {
		if k == "__proto__" || k == "constructor" || k == "prototype" {
			continue
		}
		baseVal, baseHas := result[k]
		if baseHas {
			if overrideMap, ok := providerOptionsObject(v); ok {
				if baseMap, ok := providerOptionsObject(baseVal); ok {
					result[k] = r106rtDeepMergeRef(baseMap, overrideMap)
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

func TestR106rtDeepMergeDifferential(t *testing.T) {
	one := 1
	for seed := int64(0); seed < 800; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v, w := g.value(6), g.value(6)
		bm, _ := v.(map[string]interface{})
		om, _ := w.(map[string]interface{})
		shared := map[string]interface{}{"x": map[string]interface{}{"y": 1.0}}
		pairs := [][2]map[string]interface{}{
			{bm, om},
			{
				{"p": bm, "q": map[string]interface{}{"r": bm, "k": 1}, "s": &r106rtOpts{A: "base", B: &one}, "t": map[string]string{"a": "b"}, "u": (*r106rtOpts)(nil), "m": map[string]interface{}(nil), "sh": shared, "sh2": shared},
				{"p": om, "q": map[string]interface{}{"r": om, "k": nil}, "s": map[string]interface{}{"a": "over"}, "t": map[string]interface{}{"c": "d"}, "u": map[string]interface{}{"z": 1}, "m": map[string]interface{}{"z": 1}, "sh": shared, "sh2": map[string]interface{}{"x": map[string]interface{}{"w": 2}}, "prototype": 1},
			},
		}
		for i, pair := range pairs {
			if got, want := deepMergeProviderOptions(pair[0], pair[1]), r106rtDeepMergeRef(pair[0], pair[1]); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d pair %d: merge differs\n got  %#v\n want %#v", seed, i, got, want)
			}
		}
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
