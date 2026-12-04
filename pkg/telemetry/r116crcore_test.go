package telemetry

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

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
// The bound is a work bound, not a wall clock (round 117): at the production
// limits a walk that passes the cycleguard step bound (several times the
// limit) panics with the step-bound value and is reported as unbounded.
func TestR116crcoreKindLaddersAreBounded(t *testing.T) {
	rungs := []string{"emb", "emb2", "ptrN2", "anon", "boxN2", "arr2", "mapPN2", "sliceN2", "tagged", "map", "slice"}
	bound := 8*max(cycleguard.WorkLimit, partialWorkLimit) + 200000
	for _, rung := range rungs {
		v := vboracle.Ladder(rung, 40, 2)
		if msg := r116crcoreWalkWithin(bound, v); msg != "" {
			t.Fatalf("%s: a ladder was not bounded: %s", rung, msg)
		}
	}
	// control: with the limits lifted the same walk passes the bound, so the
	// bound is wired to the work these walkers count
	t.Run("control", func(t *testing.T) {
		defer cycleguard.SetWorkLimitForTest(math.MaxInt)()
		defer func(p int) { partialWorkLimit = p }(partialWorkLimit)
		partialWorkLimit = math.MaxInt
		for _, rung := range []string{"map", "emb2"} {
			if msg := r116crcoreWalkWithin(1<<18, vboracle.Ladder(rung, 40, 2)); msg == "" {
				t.Errorf("%s: an unlimited walk of a 2^40-path ladder stayed within the step bound", rung)
			}
		}
	})
}

// r116crcoreWalkWithin runs mapTools and partialView on v under the step bound
// and returns "" when both end within it.
func r116crcoreWalkWithin(bound int, v any) (msg string) {
	defer cycleguard.SetStepBoundForTest(bound)()
	defer func() {
		if r := recover(); r != nil {
			if !cycleguard.IsStepBound(r) {
				panic(r)
			}
			msg = fmt.Sprintf("passed the step bound of %d units", bound)
		}
	}()
	mapTools(v)
	partialView(v)
	return ""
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
	tool := types.Tool{Name: "t", ProviderID: "openai.mcp", ProviderArgs: map[string]any{"authorization": r114integFakeSecret("sk-live-", "FAKE567890abcdef"), "server_url": "https://x"}}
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

type r116hid struct {
	T types.Tool
	N int
}
type r116EmbHolder struct {
	r116hid
	X any
}
type r116EmbPtrHolder struct {
	*r116hid
	X any
}
type r116BoxHolder struct{ V any }
type r116ArrHolder [2]any

func r116crcoreSecretTool() types.Tool {
	return types.Tool{Name: "t", ProviderID: "openai.mcp", ProviderArgs: map[string]any{"authorization": r114integFakeSecret("sk-live-", "FAKE567890abcdef"), "server_url": "https://x"}}
}

// Per kind of holder that can reach mapTools (ruling 1): a hosted tool with a
// credential inside it is redacted, in place of the walk skipping the holder
// (encoding/json promotes the fields of an embedded unexported struct, which
// the Go-field walk missed).
func TestR116crcoreMapToolsRedactsInEveryHolderKind(t *testing.T) {
	tool := r116crcoreSecretTool()
	cases := map[string]any{
		"embedded unexported struct":  r116EmbHolder{r116hid: r116hid{T: tool}},
		"embedded unexported pointer": r116EmbPtrHolder{r116hid: &r116hid{T: tool}},
		"pointer to embedded struct":  &r116EmbHolder{r116hid: r116hid{T: tool}},
		"array":                       [2]any{1, tool},
		"array of tools":              [1]types.Tool{tool},
		"boxed struct":                map[string]any{"b": r116BoxHolder{V: tool}},
		"boxed array":                 map[string]any{"b": r116ArrHolder{nil, tool}},
		"pointer":                     &r116BoxHolder{V: &tool},
		"embedded in slice":           []any{r116EmbHolder{r116hid: r116hid{T: tool}}},
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			before := fmt.Sprintf("%#v", tool.ProviderArgs)
			out, changed, ok := mapTools(v)
			if !ok || !changed {
				t.Fatalf("ok=%v changed=%v", ok, changed)
			}
			if s := fmt.Sprintf("%+v", out); strings.Contains(s, "sk-live") {
				t.Errorf("credential survived: %s", s)
			}
			// the input is never modified
			if after := fmt.Sprintf("%#v", tool.ProviderArgs); after != before || fmt.Sprintf("%+v", v) == fmt.Sprintf("%+v", out) {
				t.Errorf("input changed or output equals input")
			}
		})
	}
}

// A plain tree past the limit inside each holder kind is accepted (the unit
// accounting of a holder is not a rejection of a tree that is not shared).
func TestR116crcoreMapToolsPlainTreePastLimitInEveryHolderKind(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(2000)()
	big := r116crcoreTree(12) // 8191 distinct slices
	cases := map[string]any{
		"embedded unexported struct":  r116EmbHolder{X: big, r116hid: r116hid{}},
		"embedded unexported pointer": r116EmbPtrHolder{X: big, r116hid: &r116hid{}},
		"array":                       [2]any{big, 1},
		"boxed struct":                []any{r116BoxHolder{V: big}},
		"pointer":                     &r116BoxHolder{V: big},
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, ok := mapTools(v); !ok {
				t.Error("a plain tree past the limit was rejected")
			}
		})
	}
}

// partialView charges the JSON form of every struct leaf it encodes whole to its
// own budget: many struct leaves, each under the encoder's limit, are not
// unbounded work in sum (ruling 1: structs were excluded from the model).
func TestR116crcorePartialViewChargesStructLeaves(t *testing.T) {
	defer func(p int) { partialWorkLimit = p }(partialWorkLimit)
	partialWorkLimit = 10000
	big := r116crcoreTree(11) // about 4k units each
	leaves := map[string]any{}
	for i := 0; i < 8; i++ {
		leaves[fmt.Sprintf("k%d", i)] = r116BoxHolder{V: big}
	}
	if _, _, ok := partialView(leaves); ok {
		t.Error("struct leaves past the view's budget in sum were accepted")
	}
	small := map[string]any{"a": r116BoxHolder{V: "x"}, "b": &r116BoxHolder{V: 1}}
	enc, lossy, ok := partialView(small)
	if !ok || lossy || string(enc) != `{"a":{"V":"x"},"b":{"V":1}}` {
		t.Errorf("small struct leaves: %s lossy=%v ok=%v", enc, lossy, ok)
	}
}
