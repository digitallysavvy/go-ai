package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Lint: the SDK calls a PolicyClient in ONE place, (*policyCaller).call. Every
// selector in non-test pkg/ code that names a method of the PolicyClient
// interface (read from its declaration, so a new method is covered) must sit in
// that function; the allow-list holds calls of other interfaces with the same
// method name.
func TestR116policycallNoDirectClientCall(t *testing.T) {
	fset := token.NewFileSet()
	pf, err := parser.ParseFile(fset, "policy.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{}
	ast.Inspect(pf, func(n ast.Node) bool {
		if ts, ok := n.(*ast.TypeSpec); ok && ts.Name.Name == "PolicyClient" {
			for _, m := range ts.Type.(*ast.InterfaceType).Methods.List {
				for _, nm := range m.Names {
					methods[nm.Name] = true
				}
			}
		}
		return true
	})
	if len(methods) == 0 {
		t.Fatal("PolicyClient declaration not found")
	}
	allow := map[string]string{
		"wasm_client.go:Evaluate": "LoadedWASMPolicy.Evaluate (the engine inside the wasm client, one argument), not a PolicyClient",
	}
	home := map[string]bool{"call.go:call": true}
	sites := 0
	_ = filepath.WalkDir("..", func(p string, d fs.DirEntry, _ error) error {
		if d == nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if s, ok := n.(*ast.SelectorExpr); ok && methods[s.Sel.Name] {
					key := filepath.Base(p) + ":" + fd.Name.Name
					switch {
					case home[key]:
						sites++
					case allow[filepath.Base(p)+":"+s.Sel.Name] != "":
					default:
						t.Errorf("%s: %s.%s is a direct PolicyClient call; go through policyCaller.call", p, fd.Name.Name, s.Sel.Name)
					}
				}
				return true
			})
		}
		return nil
	})
	if sites != 1 {
		t.Errorf("expected exactly one client call in call.go, found %d", sites)
	}
}

type r116pcHung struct {
	release chan struct{}
	calls   atomic.Int64
}

func (h *r116pcHung) Evaluate(context.Context, string, any) (any, error) {
	h.calls.Add(1)
	<-h.release
	return map[string]any{"decision": "allow"}, nil
}

// A client that never returns: 10,000 calls through every entry point. Each
// returns a denial, the client is started a bounded number of times, the
// goroutine count stays bounded, and everything drains once the client returns.
func TestR116policycallHungClientBounded(t *testing.T) {
	const calls, workers, timeout = 10_000, 16, 5 * time.Millisecond
	entries := []struct{ name string }{{"approval"}, {"capability"}}
	for _, e := range entries {
		t.Run(e.name, func(t *testing.T) {
			h := &r116pcHung{release: make(chan struct{})}
			// one policy / middleware object per client: the limiter is per client
			var fn func() bool
			switch e.name {
			case "approval":
				ap := OPAPolicy(h, OPAPolicyOptions{Path: "p", Timeout: timeout})
				fn = func() bool { return ap(r116v3Args("t")).Status == types.ToolApprovalStatusDenied }
			default:
				mw := OPACapabilityMiddleware(h, CapabilityMiddlewareOptions{Timeout: timeout})
				fn = func() bool {
					out, err := mw.TransformParams(context.Background(), "generate", &provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}}, nil)
					return err == nil && len(out.Tools) == 0
				}
			}
			base := runtime.NumGoroutine()
			var peak, slowest atomic.Int64
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
						if n := int64(runtime.NumGoroutine()); n > peak.Load() {
							peak.Store(n)
						}
						time.Sleep(time.Millisecond)
					}
				}
			}()
			var next, notDenied atomic.Int64
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for next.Add(1) <= calls {
						start := time.Now()
						if !fn() {
							notDenied.Add(1)
						}
						if d := int64(time.Since(start)); d > slowest.Load() {
							slowest.Store(d)
						}
					}
				}()
			}
			wg.Wait()
			close(stop)
			started := h.calls.Load()
			t.Logf("%s: client started %d times for %d calls, peak goroutines %d (base %d), slowest call %v", e.name, started, calls, peak.Load(), base, time.Duration(slowest.Load()))
			if notDenied.Load() != 0 {
				t.Errorf("%d calls were not denied", notDenied.Load())
			}
			if started > DefaultMaxLateEvaluations+2*workers {
				t.Errorf("client started %d times; the bound is %d", started, DefaultMaxLateEvaluations+2*workers)
			}
			if p := peak.Load() - int64(base); p > DefaultMaxLateEvaluations+3*workers+20 {
				t.Errorf("goroutine peak +%d", p)
			}
			// No wall-clock bound: a call blocked on the hung client would never return
			// (the client is released only below), so wg.Wait above is the proof.
			close(h.release)
			deadline := time.Now().Add(5 * time.Second)
			for runtime.NumGoroutine() > base+2 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if n := runtime.NumGoroutine(); n > base+2 {
				t.Errorf("goroutines did not drain: %d (base %d)", n, base)
			}
		})
	}
}

// Audit mode (Shadow without Enforce): same bound, the tool is never blocked,
// the decision is recorded as a denial.
func TestR116policycallShadowAuditHungClient(t *testing.T) {
	h := &r116pcHung{release: make(chan struct{})}
	defer close(h.release)
	var mu sync.Mutex
	var events []PolicyDecisionEvent
	sh := Shadow(OPAPolicy(h, OPAPolicyOptions{Path: "p", Timeout: 5 * time.Millisecond}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}})
	for i := 0; i < 300; i++ {
		if got := sh(r116v3Args("t")); got.Status != types.ToolApprovalStatusApproved {
			t.Fatalf("audit mode blocked the tool: %v", got)
		}
	}
	if n := h.calls.Load(); n > DefaultMaxLateEvaluations+2 {
		t.Errorf("client started %d times", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n == 300 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 300 {
		t.Fatalf("%d events", len(events))
	}
	for _, e := range events {
		if e.Decision.Type != types.ToolApprovalStatusDenied {
			t.Fatalf("recorded %v, want a denial", e.Decision)
		}
	}
}

// The limit is configurable and negative disables it.
func TestR116policycallMaxLateConfigurable(t *testing.T) {
	for _, tc := range []struct{ max, want int }{{3, 3}, {-1, 40}} {
		h := &r116pcHung{release: make(chan struct{})}
		ap := OPAPolicy(h, OPAPolicyOptions{Path: "p", Timeout: time.Millisecond, MaxLateEvaluations: tc.max})
		for i := 0; i < 40; i++ {
			ap(r116v3Args("t"))
		}
		if got := int(h.calls.Load()); got != tc.want {
			t.Errorf("max %d: client started %d times, want %d", tc.max, got, tc.want)
		}
		close(h.release)
	}
}

// The client gets a copy: the live input is never handed over, at either entry point.
func TestR116policycallClientGetsACopy(t *testing.T) {
	args := map[string]interface{}{"k": map[string]any{"x": 1}}
	var seen []uintptr
	c := r116v3Func(func(_ context.Context, _ string, input any) (any, error) {
		in := input.(DefaultOPAInput)
		seen = append(seen, reflect.ValueOf(in.Args).Pointer(), reflect.ValueOf(in.Args.(map[string]interface{})["k"]).Pointer())
		return map[string]any{"decision": "allow"}, nil
	})
	OPAPolicy(c, OPAPolicyOptions{Path: "p"})(types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "t", Arguments: args}})
	for i, live := range []uintptr{reflect.ValueOf(args).Pointer(), reflect.ValueOf(args["k"]).Pointer()} {
		if len(seen) < 2 || seen[i] == live {
			t.Fatalf("approval: the client got the live arguments (%d)", i)
		}
	}
	po := map[string]interface{}{"o": map[string]any{"a": 1}}
	seen = nil
	cm := r116v3Func(func(_ context.Context, _ string, input any) (any, error) {
		seen = append(seen, reflect.ValueOf(input.(DefaultOPACapabilityInput).ProviderOptions).Pointer())
		return map[string]any{"tools": []any{"t"}}, nil
	})
	_, _ = OPACapabilityMiddleware(cm).TransformParams(context.Background(), "g", &provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}, ProviderOptions: po}, nil)
	if len(seen) != 1 || seen[0] == reflect.ValueOf(po).Pointer() {
		t.Fatal("capability: the client got the live provider options")
	}
}

// Every non-answer is a denial; a late answer changes nothing the caller saw.
func TestR116policycallNonAnswersDeny(t *testing.T) {
	cases := map[string]PolicyClient{
		"error":     r116v3Func(func(context.Context, string, any) (any, error) { return nil, fmt.Errorf("boom") }),
		"panic":     r116v3Func(func(context.Context, string, any) (any, error) { panic("boom") }),
		"no result": r116v3Func(func(context.Context, string, any) (any, error) { return nil, nil }),
		"malformed": r116v3Func(func(context.Context, string, any) (any, error) {
			return map[string]any{"decision": "allow", "allow": false}, nil
		}),
		"unknown": r116v3Func(func(context.Context, string, any) (any, error) { return 42, nil }),
		"late allow": r116v3Func(func(ctx context.Context, _ string, _ any) (any, error) {
			<-ctx.Done()
			time.Sleep(300 * time.Millisecond) // answers after the caller has gone
			return map[string]any{"decision": "allow"}, nil
		}),
		"nil client": nil,
	}
	for name, c := range cases {
		got := OPAPolicy(c, OPAPolicyOptions{Path: "p", Timeout: 20 * time.Millisecond})(r116v3Args("t"))
		if got.Status != types.ToolApprovalStatusDenied {
			t.Errorf("%s: %v", name, got)
		}
		out, err := OPACapabilityMiddleware(c, CapabilityMiddlewareOptions{Timeout: 20 * time.Millisecond}).TransformParams(context.Background(), "g",
			&provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}}, nil)
		if err != nil || len(out.Tools) != 0 {
			t.Errorf("%s: middleware kept tools", name)
		}
	}
	// a cancelled caller context removes the tools too
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, _ := OPACapabilityMiddleware(r116v3Func(func(ctx context.Context, _ string, _ any) (any, error) {
		<-ctx.Done()
		return map[string]any{"tools": []any{"t"}}, nil
	})).TransformParams(ctx, "g", &provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}}, nil)
	if len(out.Tools) != 0 {
		t.Errorf("cancelled call kept tools")
	}
}

// ---- snapshot proof ---------------------------------------------------------

// r116pcMutate writes through every map, slice and pointer target reachable
// from v by exported fields, embedded (also unexported) structs, interfaces,
// arrays: it deletes a map key, zeroes a slice element, zeroes a pointer
// target. It is the enumeration the snapshot must be immune to.
func r116pcMutate(v reflect.Value, seen map[[3]uintptr]bool) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			r116pcMutate(v.Elem(), seen)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		k := [3]uintptr{v.Pointer(), 0, 1}
		if seen[k] {
			return
		}
		seen[k] = true
		r116pcMutate(v.Elem(), seen)
		if v.Elem().CanSet() {
			v.Elem().Set(reflect.Zero(v.Elem().Type()))
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		k := [3]uintptr{v.Pointer(), 0, 2}
		if seen[k] {
			return
		}
		seen[k] = true
		keys := v.MapKeys()
		for _, key := range keys {
			r116pcMutate(v.MapIndex(key), seen)
		}
		if len(keys) > 0 {
			v.SetMapIndex(keys[0], reflect.Value{})
		}
	case reflect.Slice:
		if v.IsNil() {
			return
		}
		k := [3]uintptr{v.Pointer(), uintptr(v.Len()), 3}
		if seen[k] {
			return
		}
		seen[k] = true
		for i := 0; i < v.Len(); i++ {
			r116pcMutate(v.Index(i), seen)
		}
		if v.Len() > 0 {
			v.Index(0).Set(reflect.Zero(v.Type().Elem()))
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			r116pcMutate(v.Index(i), seen)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if sf := v.Type().Field(i); !sf.IsExported() {
				if !sf.Anonymous || !v.CanAddr() || (f.Kind() != reflect.Struct && f.Kind() != reflect.Pointer) {
					continue
				}
				f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
			}
			r116pcMutate(f, seen)
		}
	}
}

// r116pcEach calls fn with every fresh input: the hand shapes, then generated
// adversarial values (seeds 1..60 x 40), each built anew because the mutator
// destroys it.
func r116pcEach(fn func(name string, in any)) {
	for _, sh := range r116v4Shapes() {
		if sh.shared {
			continue // unexported state a MarshalJSON reads: shared by documented design
		}
		in, _ := sh.build()
		fn("shape/"+sh.name, in)
	}
	for seed := int64(1); seed <= 60/(1+r116pcRaceFactor/10); seed++ {
		g := adversarial.NewGen(seed)
		for i := 0; i < 40; i++ {
			c := g.Next()
			fn(c.Name, c.Value)
		}
	}
}

// (a) the JSON a client receives is byte-identical to the original's, and the
// Go type is the same (a custom client keeps type-asserting on its input, as at
// v0.5.3); (b) writing through every reachable map / slice / pointer of the
// original, concurrently with a reader of the snapshot, never changes it.
func TestR116policycallSnapshotDifferential(t *testing.T) {
	n, mutated := 0, 0
	r116pcEach(func(name string, in any) {
		n++
		want, werr := json.Marshal(in)
		snap, err := snapshotPolicyInput(in)
		if werr == nil && err != nil {
			t.Errorf("%s: v0.5.3 sent this input, the snapshot denies it: %v", name, err)
			return
		}
		if err != nil {
			return
		}
		got, gerr := json.Marshal(snap)
		if (werr == nil) != (gerr == nil) || (werr == nil && !bytes.Equal(want, got)) {
			t.Errorf("%s: JSON differs\n orig %.200s (%v)\n snap %.200s (%v)", name, want, werr, got, gerr)
			return
		}
		if reflect.TypeOf(snap) != reflect.TypeOf(in) {
			t.Errorf("%s: type %T -> %T", name, in, snap)
		}
		if werr != nil {
			return
		}
		var done atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !done.Load() {
				_, _ = json.Marshal(snap)
			}
		}()
		r116pcMutate(reflect.ValueOf(&in).Elem(), map[[3]uintptr]bool{})
		done.Store(true)
		wg.Wait()
		mutated++
		if after, _ := json.Marshal(snap); !bytes.Equal(got, after) {
			t.Errorf("%s: the snapshot changed when the original was mutated\n before %.200s\n after  %.200s", name, got, after)
		}
	})
	t.Logf("%d inputs, %d mutated", n, mutated)
}

// (c) a shared-value ladder is rejected by the budget of the repo (the copy
// itself is linear; the client would expand it) and the client is never
// called; a plain tree of any size is never rejected.
func TestR116policycallLadderRejectedPlainTreeNever(t *testing.T) {
	var calls atomic.Int64
	c := newPolicyCaller(r116v3Func(func(context.Context, string, any) (any, error) {
		calls.Add(1)
		return map[string]any{"decision": "allow"}, nil
	}), "p", time.Minute, 0)
	for i, l := range adversarial.Ladders {
		if r116pcRaceFactor > 1 && i > 0 {
			break // one ladder kind under -race (each costs about 10 s there)
		}
		// Work, not wall clock: the copy of a ladder is linear in its distinct nodes
		// (asserted in the cloner-step test below); the rejection itself is the
		// budget's. A wall-clock bound here failed under load.
		if _, err := c.call(context.Background(), l.Build(60)); err == nil {
			t.Errorf("%s ladder accepted", l.Name)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("client called %d times for ladders", calls.Load())
	}
	for _, n := range []int{1_000, 50_000, 400_000 / (1 + r116pcRaceFactor/4)} {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"i": i, "s": []any{"a", float64(i)}}
		}
		if _, err := c.call(context.Background(), map[string]any{"items": items}); err != nil {
			t.Errorf("plain tree of %d rejected: %v", n, err)
		}
	}
	// modest sharing: one small object referenced from a thousand places
	shared := map[string]any{"a": 1, "b": []any{1, 2, 3}}
	many := make([]any, 1000)
	for i := range many {
		many[i] = shared
	}
	if _, err := c.call(context.Background(), many); err != nil {
		t.Errorf("modest sharing rejected: %v", err)
	}
	// linear copy: a DAG of 2^60 paths is copied in steps proportional to its nodes
	cl := &toolCloner{memo: map[toolCloneKey]reflect.Value{}}
	cl.value(adversarial.LadderMap(60))
	if cl.steps > 1000 {
		t.Errorf("ladder copy took %d steps", cl.steps)
	}
}
