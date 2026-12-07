package mcp

import (
	"math/rand"
	"strings"
	"testing"
)

// A schema that reuses one sub-schema at several places, and recursive
// $ref definitions, are ordinary: bindings come out as before.
func TestR106rtHeaderBindingsSharedSubSchema(t *testing.T) {
	shared := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}}}
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"a":    shared,
			"b":    shared,
			"id":   map[string]interface{}{"type": "string", "x-mcp-header": "X-Id"},
			"n":    map[string]interface{}{"$ref": "#/$defs/N"},
			"list": map[string]interface{}{"type": "array", "items": []interface{}{shared, shared}},
		},
		"$defs": map[string]interface{}{"N": map[string]interface{}{"properties": map[string]interface{}{"next": map[string]interface{}{"$ref": "#/$defs/N"}}}},
	}
	b, err := GetMCPToolHeaderBindings(schema)
	if err != nil || len(b) != 1 || b[0].HeaderName != "X-Id" {
		t.Fatalf("bindings = %#v, %v", b, err)
	}
	// An annotation inside a shared sub-schema is found on every path
	// (and reported as the duplicate it is), not cut as a cycle.
	ann := map[string]interface{}{"type": "string", "x-mcp-header": "X-S"}
	sh := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"s": ann}}
	two := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": sh, "b": sh}}
	if _, err := GetMCPToolHeaderBindings(two); err == nil || !contains(err.Error(), "not unique") {
		t.Fatalf("shared annotated sub-schema: err = %v, want the uniqueness error", err)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// Random acyclic schemas never report a cycle error.
func TestR106rtHeaderBindingsNeverCycleErrorOnAcyclic(t *testing.T) {
	for seed := int64(0); seed < 500; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		m, _ := g.value(6).(map[string]interface{})
		if m == nil {
			continue
		}
		if _, err := GetMCPToolHeaderBindings(m); err != nil && contains(err.Error(), "reference cycle") {
			t.Fatalf("seed %d: acyclic schema reported as a cycle: %v", seed, err)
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
