package telemetry

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116crcoreTree(d int) any {
	if d == 0 {
		return "x"
	}
	return []any{r116crcoreTree(d - 1), r116crcoreTree(d - 1)}
}

// A plain tree is accepted at any size: an interface slot holding a container
// is not a second entry of it (walkKinds rejected every tree past the limit).
func TestR116crcoreWalkKindsPlainTreeAccepted(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(50000)()
	v := r116crcoreTree(17)
	if _, _, ok := walkKinds(reflect.ValueOf(v), func(rv reflect.Value) (reflect.Value, bool, bool) { return rv, false, false }); !ok {
		t.Error("walkKinds rejected a plain tree")
	}
	if _, _, ok := mapTools(v); !ok {
		t.Error("mapTools rejected a plain tree")
	}
}

// Ladders of every kind that can hold a typed tool (embedded structs and
// pointers, boxed structs and arrays, pointer chains) end in bounded work in
// walkKinds / mapTools and partialView (replaced or rejected, never unbounded).
func TestR116crcoreKindLaddersAreBounded(t *testing.T) {
	for _, rung := range []string{"emb", "emb2", "ptrN2", "anon", "boxN2", "arr2", "mapPN2", "sliceN2", "tagged", "map", "slice"} {
		v := vboracle.Ladder(rung, 40, 2)
		done := make(chan struct{})
		go func() {
			defer close(done)
			mapTools(v)
			partialView(v)
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: a ladder was not bounded", rung)
		}
	}
}

// A plain tree is accepted at production scale (more than WorkLimit units) and
// a typed tool inside it is still redacted.
func TestR116crcorePlainTreeProductionScale(t *testing.T) {
	if testing.Short() {
		t.Skip("5M units")
	}
	l := make([]any, 1500000)
	for i := range l {
		l[i] = map[string]any{"k": "v"}
	}
	tool := types.Tool{Name: "t", ProviderID: "openai.mcp", ProviderArgs: map[string]any{"authorization": "sk-live-1234567890abcdef", "server_url": "https://x"}}
	l[len(l)-1] = tool
	out, changed, ok := mapTools(any(l))
	if !ok || !changed {
		t.Fatalf("ok=%v changed=%v", ok, changed)
	}
	got := out.([]any)[len(l)-1].(types.Tool)
	if s := fmt.Sprint(got.ProviderArgs); strings.Contains(s, "sk-live") {
		t.Errorf("tool not redacted: %s", s)
	}
}

// Attribute walks over a value that holds one container from many places stop
// at a bound and say so; plain values are unchanged.
func TestR116crcoreAttributeWalksTruncate(t *testing.T) {
	var v any = map[string]any{"n": 1.0}
	for i := 0; i < 40; i++ {
		v = map[string]any{"a": v, "b": v}
	}
	attrs := getProviderUsageAttributes(map[string]interface{}{"x": v}, "ai.usage")
	last := attrs[len(attrs)-1]
	if string(last.Key) != "ai.usage.truncated" || !last.Value.AsBool() {
		t.Errorf("usage: last attribute %v", last)
	}
	ctx := runtimeContextAttributes(map[string]interface{}{"x": v})
	last = ctx[len(ctx)-1]
	if string(last.Key) != "ai.settings.context.truncated" {
		t.Errorf("context: last attribute %v", last)
	}
	plain := getProviderUsageAttributes(map[string]interface{}{"a": map[string]interface{}{"b": 2.0}}, "p")
	if len(plain) != 1 || plain[0].Key != "p.a.b" {
		t.Errorf("plain usage changed: %v", plain)
	}
}
