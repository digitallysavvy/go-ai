package langchain

import (
	"math/rand"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// r106rtStableRef is stableJSONString at 4f4eb4625 (before the guard).
func r106rtStableRef(v interface{}) string {
	data, err := jsonstr.Marshal(normalizeForStableJSON(v))
	if err != nil {
		return "null"
	}
	return string(data)
}

type r106rtTyped struct {
	A    int               `json:"a"`
	Skip *r106rtTyped      `json:"-"`
	M    map[string]string `json:"m,omitempty"`
	T    time.Time         `json:"t"`
	priv map[string]interface{}
}

// stableJSONString feeds cache keys and ids: byte-identical for every
// acyclic value, shared sub-values and typed values included.
func TestR106rtStableJSONStringDifferential(t *testing.T) {
	for seed := int64(0); seed < 800; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		self := &r106rtTyped{A: 1}
		self.Skip = self
		self.priv = map[string]interface{}{}
		self.priv["p"] = self.priv
		v := map[string]interface{}{
			"v": g.value(6), "s": map[string]string{"b": "1", "a": "2"}, "t": self, "n": 3, "nil": nil,
			"raw": []map[string]interface{}{{"x": 1}},
		}
		if got, want := stableJSONString(v), r106rtStableRef(v); got != want {
			t.Fatalf("seed %d: stableJSONString differs\n got  %s\n want %s", seed, got, want)
		}
	}
	shared := map[string]interface{}{"k": []interface{}{1.0}}
	if got, want := stableJSONString(map[string]interface{}{"a": shared, "b": shared}), `{"a":{"k":[1]},"b":{"k":[1]}}`; got != want {
		t.Fatalf("shared = %s", got)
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
