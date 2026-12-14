package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116v4Inner struct{ M map[string]any }
type r116v4Embeds struct {
	r116v4Inner // promoted exported field M: json encodes it
}
type r116v4Exported struct {
	*r116v4Inner
	Name string
}
type R116v4Base struct{ M map[string]any }
type r116v4EmbedsExportedBase struct{ R116v4Base }
type r116v4Hidden struct{ m map[string]any }

func (h r116v4Hidden) MarshalJSON() ([]byte, error) { return json.Marshal(h.m) }

type r116v4Mutex struct {
	sync.Mutex
	A map[string]any
}
type r116v4Named map[string]any
type r116v4TextKey string

func (k r116v4TextKey) MarshalText() ([]byte, error) { return []byte("k-" + string(k)), nil }

// Snapshot shapes. Each has a mutator that writes through the ORIGINAL after
// the snapshot; the JSON of the snapshot must not change, and must be byte
// identical to the JSON of the original before the write (what the policy
// client receives).
func r116v4Shapes() []struct {
	name   string
	build  func() (any, func())
	shared bool // documented / known: the copy still shares memory with the original
} {
	type S = struct {
		name   string
		build  func() (any, func())
		shared bool
	}
	return []S{
		{"nested", func() (any, func()) {
			in := map[string]any{"a": []any{map[string]any{"b": 1}}}
			return in, func() { in["a"].([]any)[0].(map[string]any)["b"] = 2; in["z"] = 1 }
		}, false},
		{"ptr to map", func() (any, func()) {
			m := map[string]any{"a": 1}
			return &m, func() { m["a"] = 2 }
		}, false},
		{"struct exported map", func() (any, func()) {
			s := R116v4Base{M: map[string]any{"a": 1}}
			return s, func() { s.M["a"] = 2 }
		}, false},
		{"embedded unexported struct, promoted exported map", func() (any, func()) {
			s := r116v4Embeds{r116v4Inner{M: map[string]any{"a": 1}}}
			return s, func() { s.M["a"] = 2 }
		}, false},
		{"embedded unexported ptr struct, promoted exported map", func() (any, func()) {
			s := r116v4Exported{r116v4Inner: &r116v4Inner{M: map[string]any{"a": 1}}, Name: "n"}
			return s, func() { s.M["a"] = 2 }
		}, false},
		{"embedded unexported nil ptr", func() (any, func()) {
			return r116v4Exported{Name: "n"}, func() {}
		}, false},
		{"embedded unexported ptr shared by two values", func() (any, func()) {
			in := &r116v4Inner{M: map[string]any{"a": 1}}
			a, b := r116v4Exported{r116v4Inner: in, Name: "a"}, r116v4Exported{r116v4Inner: in, Name: "b"}
			return []any{a, b}, func() { in.M["a"] = 2 }
		}, false},
		{"embedded unexported struct holding a cycle", func() (any, func()) {
			m := map[string]any{"a": 1}
			m["self"] = m
			return r116v4Embeds{r116v4Inner{M: m}}, func() { m["a"] = 2 }
		}, false},
		{"embedded exported struct", func() (any, func()) {
			s := r116v4EmbedsExportedBase{R116v4Base{M: map[string]any{"a": 1}}}
			return s, func() { s.M["a"] = 2 }
		}, false},
		{"unexported map read by MarshalJSON", func() (any, func()) {
			h := r116v4Hidden{m: map[string]any{"a": 1}}
			return map[string]any{"h": h}, func() { h.m["a"] = 2 }
		}, true},
		{"RawMessage", func() (any, func()) {
			r := json.RawMessage(`{"a":1}`)
			return map[string]any{"r": r}, func() { r[5] = '2' }
		}, false},
		{"bytes", func() (any, func()) {
			b := []byte("hello")
			return map[string]any{"b": b}, func() { b[0] = 'J' }
		}, false},
		{"string slice", func() (any, func()) {
			b := []string{"x", "y"}
			return map[string]any{"b": b}, func() { b[0] = "J" }
		}, false},
		{"array of maps", func() (any, func()) {
			a := [2]map[string]any{{"a": 1}, {"b": 2}}
			return map[string]any{"a": a}, func() { a[0]["a"] = 9 }
		}, false},
		{"interface field", func() (any, func()) {
			type T struct{ X any }
			m := map[string]any{"a": 1}
			return T{X: m}, func() { m["a"] = 2 }
		}, false},
		{"map int keys", func() (any, func()) {
			m := map[int]any{1: map[string]any{"a": 1}}
			return m, func() { m[1].(map[string]any)["a"] = 2 }
		}, false},
		{"text keys", func() (any, func()) {
			m := map[r116v4TextKey]any{"x": []any{1}}
			return m, func() { m["x"].([]any)[0] = 2 }
		}, false},
		{"named map", func() (any, func()) {
			m := r116v4Named{"a": []any{1}}
			return m, func() { m["a"].([]any)[0] = 2 }
		}, false},
		{"mutex struct", func() (any, func()) {
			s := &r116v4Mutex{A: map[string]any{"a": 1}}
			return s, func() { s.A["a"] = 2 }
		}, false},
		{"big", func() (any, func()) {
			return map[string]any{"i": big.NewInt(12345), "t": time.Unix(1, 0).UTC(), "n": json.Number("1.50")}, func() {}
		}, false},
		{"typed nils", func() (any, func()) {
			return map[string]any{"p": (*R116v4Base)(nil), "m": map[string]any(nil), "s": []any(nil), "e": []any{}, "e2": map[string]any{}, "b": []byte(nil), "e3": []byte{}}, func() {}
		}, false},
		{"shared member twice", func() (any, func()) {
			m := map[string]any{"a": 1}
			return map[string]any{"x": m, "y": m}, func() { m["a"] = 2 }
		}, false},
		{"shared pointer in struct", func() (any, func()) {
			b := &R116v4Base{M: map[string]any{"a": 1}}
			return []any{b, b}, func() { b.M["a"] = 2 }
		}, false},
		{"DefaultOPAInput", func() (any, func()) {
			args := map[string]any{"a": []any{1}}
			msgs := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "1", ToolName: "t", Arguments: args}}}}
			rc := map[string]any{"u": map[string]any{"id": 1}}
			return DefaultOPAInput{Tool: map[string]string{"name": "t"}, Args: args, Messages: msgs, RuntimeContext: rc}, func() {
				args["a"].([]any)[0] = 2
				rc["u"].(map[string]any)["id"] = 2
			}
		}, false},
	}
}

func TestR116verify4SnapshotShapes(t *testing.T) {
	for _, sh := range r116v4Shapes() {
		t.Run(sh.name, func(t *testing.T) {
			in, mutate := sh.build()
			want, werr := json.Marshal(in)
			snap, err := snapshotPolicyInput(in)
			if werr == nil && err != nil {
				t.Fatalf("v0.5.3 sent this input fine, the snapshot denies it: %v", err)
			}
			if err != nil {
				return
			}
			got, gerr := json.Marshal(snap)
			if (werr == nil) != (gerr == nil) || !bytes.Equal(want, got) {
				t.Fatalf("policy sees different JSON:\n orig %s (%v)\n snap %s (%v)", want, werr, got, gerr)
			}
			if reflect.TypeOf(snap) != reflect.TypeOf(in) {
				t.Fatalf("type changed %T -> %T", in, snap)
			}
			mutate()
			after, _ := json.Marshal(snap)
			if !bytes.Equal(got, after) && !sh.shared {
				t.Fatalf("the snapshot shares mutable memory with the original: %s -> %s", got, after)
			}
		})
	}
}

// Generated: every generated adversarial value (shared, cyclic, typed nil,
// marshalers) must snapshot without hang; JSON identical to the original.
func TestR116verify4SnapshotGenerated(t *testing.T) {
	n := 0
	for seed := int64(1); seed <= 40; seed++ {
		g := adversarial.NewGen(seed)
		for i := 0; i < 60; i++ {
			c := g.Next()
			n++
			done := make(chan struct{})
			var snap any
			var err error
			go func() { defer close(done); snap, err = snapshotPolicyInput(c.Value) }()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatalf("%s: snapshot hangs", c.Name)
			}
			want, werr := json.Marshal(c.Value)
			if err != nil {
				if werr == nil {
					t.Errorf("%s: v0.5.3 marshalled, snapshot denies: %v", c.Name, err)
				}
				continue
			}
			got, gerr := json.Marshal(snap)
			if (werr == nil) != (gerr == nil) || (werr == nil && !bytes.Equal(want, got)) {
				t.Errorf("%s: JSON differs (%v / %v)", c.Name, werr, gerr)
			}
		}
	}
	t.Logf("%d generated values", n)
}

func TestR116verify4SnapshotLadders(t *testing.T) {
	for _, l := range adversarial.Ladders {
		in := l.Build(60)
		snap, err := snapshotPolicyInput(in)
		if err != nil {
			t.Fatalf("%s ladder: %v", l.Name, err)
		}
		if reflect.TypeOf(snap) != reflect.TypeOf(in) {
			t.Fatalf("type")
		}
		// no wall-clock bound (flaky under load): linearity is asserted by the
		// cloner-step test (TestR116policycallLadderRejectedPlainTreeNever)
	}
}

// A plain tree of any size is copied (no budget rejection), linearly.
func TestR116verify4SnapshotPlainTreeScales(t *testing.T) {
	build := func(n int) any {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"i": i, "s": []any{"a", float64(i)}}
		}
		return map[string]any{"items": items}
	}
	// Work bound: heap allocations (a count, not time) grow linearly with the size.
	var prev uint64
	for _, n := range []int{50_000, 400_000} {
		in := build(n)
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if _, err := snapshotPolicyInput(in); err != nil {
			t.Fatalf("plain tree of %d rejected: %v", n, err)
		}
		runtime.ReadMemStats(&m1)
		d := m1.Mallocs - m0.Mallocs
		t.Logf("n=%d mallocs=%d", n, d)
		if prev > 0 && d > 12*prev { // the size grew 8x
			t.Errorf("superlinear: %d -> %d allocations", prev, d)
		}
		prev = d
	}
}

// Deep plain nesting that json.Marshal accepts must not crash the process.
func TestR116verify4SnapshotDeepNesting(t *testing.T) {
	for _, depth := range []int{10_000, 200_000} {
		var in any = "leaf"
		for i := 0; i < depth; i++ {
			in = []any{in}
		}
		_, merr := json.Marshal(in)
		if merr != nil && !jsontag.StdV2 {
			t.Fatalf("setup %v", merr)
		}
		_, err := snapshotPolicyInput(map[string]any{"x": in})
		if merr == nil && err != nil {
			t.Errorf("depth %d denied: %v", depth, err)
		}
		// Go 1.27's encoder stops at 10000 levels (merr != nil there): the
		// snapshot is then only required not to crash, which it did by
		// returning at all.
	}
}

// The capability middleware: goroutine outlives the call and holds the live
// params. A writer of params.ProviderOptions after the middleware returned.
func TestR116verify4MiddlewareLateClientReadsLiveParams(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	client := r116v3Func(func(_ context.Context, _ string, input any) (any, error) {
		<-release
		defer close(finished)
		for i := 0; i < 2000; i++ {
			_, _ = json.Marshal(input) // reads late
		}
		return nil, nil
	})
	mw := OPACapabilityMiddleware(client, CapabilityMiddlewareOptions{Timeout: 10 * time.Millisecond})
	po := map[string]interface{}{"openai": map[string]any{"a": 1}}
	params := &provider.GenerateOptions{
		Tools:           []types.Tool{{Name: "t"}},
		ProviderOptions: po,
	}
	out, err := mw.TransformParams(context.Background(), "generate", params, nil)
	if err != nil || len(out.Tools) != 0 {
		t.Fatalf("timeout must remove the tools: %v %v", out, err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m := po["openai"].(map[string]any)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				m[fmt.Sprint("w", i%8)] = i
			}
		}
	}()
	close(release)
	<-finished
	close(stop)
	wg.Wait()
}

// Hammer: 200 calls, random late answers, race detector.
func TestR116verify4OPAHammer(t *testing.T) {
	var live atomic.Int64
	base := runtime.NumGoroutine()
	client := r116v3Func(func(ctx context.Context, _ string, input any) (any, error) {
		live.Add(1)
		defer live.Add(-1)
		in := input.(DefaultOPAInput)
		d := time.Duration(len(in.Tool["name"])%5) * 4 * time.Millisecond
		time.Sleep(d)
		_, _ = json.Marshal(in)
		return map[string]any{"decision": "allow"}, nil
	})
	approval := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: 6 * time.Millisecond})
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: fmt.Sprint(i), ToolName: string(make([]byte, i%5)) + "t", Arguments: map[string]any{"k": []any{i}}}}
			got := approval(args)
			args.ToolCall.Arguments["k"] = "changed"
			args.ToolCall.Arguments["new"] = i
			if got.Status != types.ToolApprovalStatusDenied && got.Status != types.ToolApprovalStatusApproved {
				t.Errorf("status %s", got.Status)
			}
		}(i)
	}
	wg.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for live.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if live.Load() != 0 || runtime.NumGoroutine() > base+10 {
		t.Errorf("goroutines left: client live %d, total %d (base %d)", live.Load(), runtime.NumGoroutine(), base)
	}
}

// Retrying the same call with a hung client: goroutines grow one per attempt
// and are all released when the client returns (no growth beyond that).
func TestR116verify4RetryOfHungCallGrowsLinearlyAndDrains(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int64
	client := r116v3Func(func(context.Context, string, any) (any, error) {
		started.Add(1)
		<-release
		return nil, nil
	})
	approval := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: time.Millisecond})
	args := r116v3Args("t")
	base := runtime.NumGoroutine()
	for i := 0; i < 100; i++ {
		approval(args)
	}
	if g := runtime.NumGoroutine() - base; g > 110 {
		t.Errorf("%d goroutines for 100 retries", g)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > base+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if g := runtime.NumGoroutine() - base; g > 2 {
		t.Errorf("%d goroutines left", g)
	}
}

// A top-level map[string]string with a "type" member was the decision for every
// call in v0.5.3 (other members ignored). The tip must never be looser than that
// reading, nor looser than the entry of a tool the map lists. Reference model
// over key sets x values x tool names.
func TestR116verify4StringMapTypeNeverLooserThanV053(t *testing.T) {
	words := []string{"approved", "denied", "user-approval", "not-applicable", "", "bogus"}
	keys := []string{"type", "reason", "x", "y", "Reason"}
	rank := func(s string) int {
		switch s {
		case "denied":
			return 2
		case "user-approval":
			return 1
		}
		return 0
	}
	// word -> rank as Shadow reads a bare status: unknown words and "" deny.
	wordRank := func(w string) int {
		switch w {
		case "approved", "not-applicable":
			return 0
		case "user-approval":
			return 1
		}
		return 2
	}
	n := 0
	for mask := 1; mask < 1<<len(keys); mask++ {
		var ks []string
		for i, k := range keys {
			if mask&(1<<i) != 0 {
				ks = append(ks, k)
			}
		}
		for _, first := range words {
			for _, rest := range words {
				m := map[string]string{}
				for i, k := range ks {
					if i == 0 {
						m[k] = first
					} else {
						m[k] = rest
					}
				}
				typ, hasType := m["type"]
				for _, tool := range []string{"type", "reason", "x", "y", "z"} {
					args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c", ToolName: tool, Arguments: map[string]interface{}{}}}
					got := rank(string(Shadow(m, ShadowOptions{Enforce: true})(args).Status))
					n++
					if hasType {
						if want := wordRank(typ); got < want {
							t.Fatalf("%v tool %q: v0.5.3 read the decision %q (rank %d), tip rank %d", m, tool, typ, want, got)
						}
					}
					if own, listed := m[tool]; listed && tool != "type" && tool != "reason" {
						if want := wordRank(own); got < want && hasType {
							t.Fatalf("%v tool %q: its own entry %q (rank %d) loosened to %d", m, tool, own, want, got)
						}
					}
				}
			}
		}
	}
	t.Logf("%d rows", n)
}

// Same class through the prompt: the tool-call arguments of an earlier assistant
// message are the map a (still running) tool of that call writes.
func TestR116verify4MiddlewareLateClientReadsPromptToolArguments(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	client := r116v3Func(func(_ context.Context, _ string, input any) (any, error) {
		<-release
		defer close(finished)
		for i := 0; i < 2000; i++ {
			_, _ = json.Marshal(input)
		}
		return nil, nil
	})
	mw := OPACapabilityMiddleware(client, CapabilityMiddlewareOptions{Timeout: 10 * time.Millisecond})
	args := map[string]any{"city": "London"}
	params := &provider.GenerateOptions{
		Tools: []types.Tool{{Name: "t"}},
		Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "1", ToolName: "t", Arguments: args}}}}},
	}
	if out, err := mw.TransformParams(context.Background(), "generate", params, nil); err != nil || len(out.Tools) != 0 {
		t.Fatalf("timeout must remove the tools: %v %v", out, err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				args[fmt.Sprint("w", i%8)] = i
			}
		}
	}()
	close(release)
	<-finished
	close(stop)
	wg.Wait()
}
