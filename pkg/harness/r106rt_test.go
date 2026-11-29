package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/jsstr"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r106rtStripDeepRef is stripDeep at 4f4eb4625 (before the cycle guard).
func r106rtStripDeepRef(value interface{}, workDir string) interface{} {
	switch v := value.(type) {
	case string:
		return stripString(v, workDir)
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = r106rtStripDeepRef(item, workDir)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, val := range v {
			out[k] = r106rtStripDeepRef(val, workDir)
		}
		return out
	case json.RawMessage:
		var decoded interface{}
		if err := json.Unmarshal(v, &decoded); err != nil {
			return v
		}
		return r106rtStripDeepRef(decoded, workDir)
	default:
		return value
	}
}

type r106rtNamedMap map[string]interface{}

// stripDeep gives the same result as before for every acyclic value, shared
// sub-values and raw JSON included, and a value shared twice is stripped twice.
func TestR106rtStripDeepDifferential(t *testing.T) {
	for seed := int64(0); seed < 400; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v := g.value(5)
		withRaw := map[string]interface{}{
			"v":     v,
			"raw":   json.RawMessage(`{"p":"/work/dir/x","q":["/work/dir"]}`),
			"bad":   json.RawMessage(`{nope`),
			"raw2":  json.RawMessage(`{"p":"/work/dir/x","q":["/work/dir"]}`),
			"typed": r106rtNamedMap{"k": "/work/dir/y"},
			"nilm":  map[string]interface{}(nil),
			"nils":  []interface{}(nil),
			"emp":   []interface{}{},
			"num":   3,
		}
		got := stripDeep(withRaw, "/work/dir")
		want := r106rtStripDeepRef(withRaw, "/work/dir")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: stripDeep differs from the pre-guard body\n got  %#v\n want %#v", seed, got, want)
		}
	}
}

func TestR106rtStripDeepSharedValueStrippedTwice(t *testing.T) {
	shared := map[string]interface{}{"p": "/work/dir/a"}
	in := map[string]interface{}{"a": shared, "b": []interface{}{shared, shared}}
	out := stripDeep(in, "/work/dir").(map[string]interface{})
	for _, v := range []interface{}{out["a"], out["b"].([]interface{})[0], out["b"].([]interface{})[1]} {
		if v.(map[string]interface{})["p"] != "a" {
			t.Fatalf("shared value not stripped on every path: %#v", out)
		}
	}
	// A later sibling is still walked after an earlier one finished.
	deep := map[string]interface{}{}
	cur := deep
	for i := 0; i < 50; i++ {
		next := map[string]interface{}{"s": shared}
		cur["n"] = next
		cur = next
	}
	if out := stripDeep(deep, "/work/dir"); !reflect.DeepEqual(out, r106rtStripDeepRef(deep, "/work/dir")) {
		t.Fatal("deep chain differs")
	}
}

type r106rtStringer struct{ A int }

func (r106rtStringer) String() string { return "stringer!" }

type r106rtErrType struct{ P *r106rtErrType }

func (*r106rtErrType) Error() string { return "errtype" }

type r106rtInner struct {
	S   fmt.Stringer
	m   map[string]interface{}
	Fn  func()
	Ch  chan int
	Err error
}

type r106rtBadMarshal struct{}

func (r106rtBadMarshal) MarshalJSON() ([]byte, error) { return nil, errors.New("no") }

// The fallback text of a value that cannot be encoded is what fmt.Sprint
// printed, for every kind the fallback can see.
func TestR106rtSprintFallbackKindsMatchFmt(t *testing.T) {
	var nilErr error
	var nilStringer *r106rtStringer
	one := 1
	shared := map[string]interface{}{"k": 1}
	values := []interface{}{
		func() {}, make(chan int), complex(1, 2), math.NaN(), math.Inf(1),
		r106rtBadMarshal{}, []interface{}{r106rtBadMarshal{}, shared, shared},
		map[string]interface{}{"f": func() {}, "s": shared, "t": shared},
		r106rtStringer{1}, &r106rtStringer{2}, nilStringer, nilErr,
		errors.New("e"), &r106rtErrType{}, fmt.Errorf("wrap: %w", errors.New("x")),
		r106rtInner{S: r106rtStringer{3}, m: map[string]interface{}{"a": 1}, Err: errors.New("in")},
		&r106rtInner{Fn: func() {}},
		time.Unix(0, 0).UTC(), big.NewInt(42), json.Number("1.5"), []byte("hi"), [3]int{1, 2, 3},
		r106rtNamedMap{"a": shared}, map[int]string{2: "b", 1: "a"}, &one, struct{ P *int }{&one},
		[]*int{&one}, []interface{}{nil, nilStringer}, 'x', uint8(3), time.Second,
	}
	for i, v := range values {
		want := fmt.Sprint(v)
		if got := cycleguard.Sprint(v); got != want {
			t.Errorf("value %d (%T): Sprint = %q, fmt.Sprint = %q", i, v, got, want)
		}
		// FormatBridgeError falls back to it when the value cannot be encoded.
		if _, ok := v.(error); !ok {
			if _, err := jsstr.Marshal(v); err != nil {
				if got := FormatBridgeError(v); got != want {
					t.Errorf("value %d (%T): FormatBridgeError = %q, want %q", i, v, got, want)
				}
			}
		}
	}
}

func TestR106rtConvertToolModelOutputTextFallback(t *testing.T) {
	shared := map[string]interface{}{"k": 1}
	for i, v := range []interface{}{shared, []interface{}{shared, shared}, 5, 2.5, true, nil, r106rtStringer{1}, errors.New("x"), r106rtNamedMap{"a": 1}, []string{"a"}} {
		for _, typ := range []types.ToolResultOutputType{types.ToolResultOutputText, types.ToolResultOutputErrorText, types.ToolResultOutputError} {
			got, _, err := ConvertToolModelOutput(types.ToolResultOutput{Type: typ, Value: v})
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprint(v)
			if s, ok := v.(string); ok {
				want = s
			}
			if len(got) != 1 || got[0].Text != want {
				t.Errorf("value %d %s: got %#v, want text %q", i, typ, got, want)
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
