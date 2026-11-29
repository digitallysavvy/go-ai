package codemode

import (
	"context"
	"math/rand"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r106rtOrderedRef is jsOrderedExample at 4f4eb4625 (before the guard).
func r106rtOrderedRef(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		o := jsonorder.FromMap(x)
		for _, k := range o.Keys() {
			val, _ := o.Get(k)
			o.Set(k, r106rtOrderedRef(val))
		}
		return o
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = r106rtOrderedRef(e)
		}
		return out
	}
	return v
}

func TestR106rtOrderedExampleDifferential(t *testing.T) {
	for seed := int64(0); seed < 500; seed++ {
		g := &r106rtGen{r: rand.New(rand.NewSource(seed))}
		v := g.value(6)
		got, want := jsonorder.Stringify(jsOrderedExample(v)), jsonorder.Stringify(r106rtOrderedRef(v))
		if got != want {
			t.Fatalf("seed %d: jsOrderedExample differs\n got  %s\n want %s", seed, got, want)
		}
	}
	// A value shared twice is emitted twice, never as null.
	shared := map[string]interface{}{"k": "v", "10": 1.0, "2": 2.0}
	got := jsonorder.Stringify(jsOrderedExample(map[string]interface{}{"a": shared, "b": []interface{}{shared, shared}}))
	if want := `{"a":{"2":2,"10":1,"k":"v"},"b":[{"2":2,"10":1,"k":"v"},{"2":2,"10":1,"k":"v"}]}`; got != want {
		t.Fatalf("shared example = %s, want %s", got, want)
	}
}

// A real interrupt wrapped in {type, value} wrappers is still found, however
// deep, and the same wrapper reachable through several results is read each time.
func TestR106rtReadInterruptValueWrappersStillRead(t *testing.T) {
	var calls atomic.Int32
	pending, err := RunCodeMode(context.Background(), RunInput{
		JS:                   "return await tools.act({});",
		Tools:                ToolSet{"act": r91streamActTool(&calls, true)},
		ToolExecutionOptions: &types.ToolExecutionOptions{ToolCallID: "outer"},
		Options:              &Options{Approval: &ApprovalOptions{Mode: ApprovalModeInterrupt}},
	})
	interrupt, ok := pending.(*Interrupt)
	if err != nil || !ok {
		t.Fatalf("pending = %#v, %v", pending, err)
	}
	var wrapped interface{} = interrupt
	for i := 0; i < 200; i++ {
		typ := "json"
		if i%2 == 1 {
			typ = "text"
		}
		wrapped = map[string]interface{}{"type": typ, "value": wrapped}
	}
	for name, result := range map[string]interface{}{
		"deep":   wrapped,
		"shared": map[string]interface{}{"toolResults": []interface{}{map[string]interface{}{"result": "x"}, map[string]interface{}{"result": wrapped}}},
		"twice":  map[string]interface{}{"content": []interface{}{map[string]interface{}{"output": wrapped}, map[string]interface{}{"result": wrapped}}},
	} {
		if got := GetCodeModeInterrupt(result); got == nil || got.InterruptID != interrupt.InterruptID {
			t.Errorf("%s: GetCodeModeInterrupt = %#v", name, got)
		}
		if got := readInterruptValue(result, ContinuationSecurityOptions{}); name == "deep" && (got == nil || got.InterruptID != interrupt.InterruptID) {
			t.Errorf("%s: readInterruptValue = %#v", name, got)
		}
	}
	for _, v := range []interface{}{map[string]interface{}{"type": "json", "value": "x"}, map[string]interface{}{"type": "json"}, map[string]interface{}{"type": "other", "value": interrupt}} {
		if got := readInterruptValue(v, ContinuationSecurityOptions{}); got != nil {
			t.Errorf("%#v read as interrupt", v)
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
