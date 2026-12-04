package policy

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117policyClient func(ctx context.Context, path string, input any) (any, error)

func (f r117policyClient) Evaluate(ctx context.Context, path string, input any) (any, error) {
	return f(ctx, path, input)
}

type r117policyOPAStruct struct {
	Decision string `json:"decision"`
}
type r117policyNamedMap map[string]any

// r117policyOPARef is the documented whitelist, written independently of the
// implementation: which raw OPA answers mean approved / not-applicable.
func r117policyOPARef(res any) (ran bool, approved bool) {
	var m map[string]any
	switch v := res.(type) {
	case map[string]any:
		m = v
	case map[string]string:
		m = map[string]any{}
		for k, s := range v {
			m[k] = s
		}
	case map[string]bool:
		m = map[string]any{}
		for k, b := range v {
			m[k] = b
		}
	default:
		return false, false
	}
	allow, hasAllow := m["allow"].(bool)
	if d, ok := m["decision"]; ok && d != nil {
		switch d {
		case "allow":
			if hasAllow && !allow {
				return false, false
			}
			return true, true
		case "not-applicable":
			return true, false
		}
		return false, false
	}
	if hasAllow && allow {
		return true, true
	}
	return false, false
}

func r117policyOPAResults() []any {
	out := []any{nil, "allow", true, 1, 1.5, []any{"allow"}, []any{}, []string{"allow"}, struct{}{},
		r117policyOPAStruct{"allow"}, &r117policyOPAStruct{"allow"}, json.RawMessage(`{"decision":"allow"}`), []byte(`{"decision":"allow"}`),
		r117policyNamedMap{"decision": "allow"}, map[any]any{"decision": "allow"}, map[string]any(nil), map[string]any{}, &map[string]any{"decision": "allow"},
		map[string]int{"allow": 1}, map[string]bool{"allow": true}, map[string]bool{"allow": false}, map[string]bool{}, map[string]string{"decision": "allow"}, map[string]string{"decision": "Allow"},
		(*r117policyOPAStruct)(nil), make(chan int), func() {}}
	decs := []any{"allow", "deny", "requires-approval", "not-applicable", "", "Allow", "allow ", "approved", "denied", true, 1, nil, []any{"allow"}, map[string]any{"decision": "allow"}, types.ToolApprovalStatus("allow"), r117policyNamedStr("allow")}
	allows := []any{nil, true, false, "true", "false", 1, 0, []any{true}, map[string]any{}}
	for _, d := range decs {
		out = append(out, map[string]any{"decision": d}, map[string]any{"decision": d, "reason": "r"}, map[string]any{"decision": d, "reason": 5}, map[string]any{"decision": d, "x": 1})
		for _, a := range allows {
			out = append(out, map[string]any{"decision": d, "allow": a})
		}
	}
	for _, a := range allows {
		out = append(out, map[string]any{"allow": a}, map[string]any{"allow": a, "reason": "r"}, map[string]any{"allow": a, "decision": nil})
	}
	out = append(out, map[string]any{"Decision": "allow"}, map[string]any{"result": map[string]any{"decision": "allow"}}, map[string]any{"decision": "allow", "allow": true, "x": map[string]any{"allow": false}})
	return out
}

func r117policyOPAEntries() map[string]func(c PolicyClient) any {
	o := OPAPolicyOptions{Path: "p", Timeout: 40 * time.Millisecond}
	return map[string]func(c PolicyClient) any{
		"opa-func":            func(c PolicyClient) any { return OPAPolicy(c, o) },
		"opa-obj":             func(c PolicyClient) any { return NewOPAPolicy(c, o).Func() },
		"opa-pertool":         func(c PolicyClient) any { return map[string]any{"t": OPAPolicy(c, o)} },
		"shadow-enforce-func": func(c PolicyClient) any { return Shadow(OPAPolicy(c, o), ShadowOptions{Enforce: true}) },
		"shadow-enforce-obj":  func(c PolicyClient) any { return Shadow(NewOPAPolicy(c, o), ShadowOptions{Enforce: true}) },
		"wrap-func":           func(c PolicyClient) any { return WrapMCPTools(r117policyTools(), OPAPolicy(c, o)).ToolApproval },
		"wrap-obj-denied": func(c PolicyClient) any {
			return WrapMCPTools(r117policyTools(), NewOPAPolicy(c, o), types.ToolApprovalStatusDenied).ToolApproval
		},
		"wrap-shadow-enforce": func(c PolicyClient) any {
			return WrapMCPTools(r117policyTools(), NewShadow(NewOPAPolicy(c, o), ShadowOptions{Enforce: true})).ToolApproval
		},
	}
}

func r117policyIsWrap(name string) bool { return len(name) > 4 && name[:4] == "wrap" }

// Every OPA answer x every entry point: a tool runs only when the answer is one
// of the documented allow / no-opinion shapes (wrapped: only an allow).
func TestR117policyOPAResultMatrix(t *testing.T) {
	n := 0
	for en, build := range r117policyOPAEntries() {
		for i, res := range r117policyOPAResults() {
			res := res
			c := r117policyClient(func(context.Context, string, any) (any, error) { return res, nil })
			got := r117policyClass(build(c))
			ran, approved := r117policyOPARef(res)
			if r117policyIsWrap(en) {
				ran = approved
			}
			want := "held"
			if ran {
				want = "ran"
			}
			n++
			if got != want {
				t.Errorf("%s #%d %#v: got %s want %s", en, i, res, got, want)
			}
		}
	}
	t.Logf("%d cells", n)
}

// Client failures: error, panic, no result, typed-nil result, a result after
// the deadline: never a run.
func TestR117policyOPAClientFailureMatrix(t *testing.T) {
	allow := map[string]any{"decision": "allow"}
	late := func(ctx context.Context, _ string, _ any) (any, error) {
		time.Sleep(120 * time.Millisecond)
		return allow, nil
	}
	clients := map[string]r117policyClient{
		"error":     func(context.Context, string, any) (any, error) { return nil, errors.New("down") },
		"error+res": func(context.Context, string, any) (any, error) { return allow, errors.New("down") },
		"panic":     func(context.Context, string, any) (any, error) { panic("x") },
		"panicnil":  func(context.Context, string, any) (any, error) { panic(nil) },
		"nores":     func(context.Context, string, any) (any, error) { return nil, nil },
		"late":      late,
		"ctxerr":    func(ctx context.Context, _ string, _ any) (any, error) { <-ctx.Done(); return allow, nil },
	}
	for en, build := range r117policyOPAEntries() {
		for cn, c := range clients {
			if got := r117policyClass(build(c)); got != "held" {
				t.Errorf("%s/%s: %s", en, cn, got)
			}
		}
	}
	// nil client
	for en, build := range r117policyOPAEntries() {
		if got := r117policyClass(build(nil)); got != "held" {
			t.Errorf("%s/nil client: %s", en, got)
		}
	}
}

// Late answers over the limiter: hung clients fill the bound; a concurrent burst
// stays denied (no run) under -race, and every denial is a decision, not a hang.
func TestR117policyOPALateOverLimiterConcurrent(t *testing.T) {
	allow := map[string]any{"decision": "allow"}
	var mu sync.Mutex
	hang := true
	c := r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) {
		mu.Lock()
		h := hang
		mu.Unlock()
		if h {
			time.Sleep(150 * time.Millisecond)
		}
		return allow, nil
	})
	for _, maxLate := range []int{1, 3, -1} {
		a := OPAPolicy(c, OPAPolicyOptions{Path: "p", Timeout: 15 * time.Millisecond, MaxLateEvaluations: maxLate})
		var wg sync.WaitGroup
		ran := make(chan string, 64)
		for i := 0; i < 24; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := a(types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c", ToolName: "t", Arguments: map[string]any{}}})
				if r.Status == types.ToolApprovalStatusApproved || r.Status == types.ToolApprovalStatusNotApplicable {
					ran <- string(r.Status)
				}
			}()
		}
		wg.Wait()
		close(ran)
		for s := range ran {
			t.Errorf("maxLate %d: a hung evaluation produced %s", maxLate, s)
		}
		time.Sleep(200 * time.Millisecond) // let late goroutines finish
	}
}

// The capability middleware keeps a tool only when the answer is a well-formed
// allowlist naming it; every other answer (and every client failure) removes
// every tool.
func TestR117policyCapabilityMatrix(t *testing.T) {
	answers := []any{nil, "t", true, 1, []any{"t", 1}, []any{1}, []any{nil}, map[string]any{"tools": "t"}, map[string]any{"tools": nil},
		map[string]any{"Tools": []any{"t"}}, map[string]any{"result": []any{"t"}}, map[string]any{"tools": map[string]any{"t": true}}, map[string]bool{"t": true},
		map[string]string{"tools": "t"}, []byte(`["t"]`), json.RawMessage(`["t"]`), struct{ Tools []string }{[]string{"t"}}, &[]string{"t"}, [1]string{"t"},
		[]any{"T"}, []any{"t "}, []any{""}, []string{"T"}, []string(nil), []any(nil), []any{}, map[string][]string{"tools": {"T"}}}
	good := []any{[]any{"t"}, []string{"t"}, []any{"x", "t"}, map[string]any{"tools": []any{"t"}}, map[string][]string{"tools": {"t"}}}
	for _, a := range answers {
		got := r117policyCapKept(a)
		if got {
			t.Errorf("answer %#v kept the tool", a)
		}
	}
	for _, a := range good {
		if !r117policyCapKept(a) {
			t.Errorf("answer %#v dropped the tool", a)
		}
	}
	for name, c := range map[string]r117policyClient{
		"error": func(context.Context, string, any) (any, error) { return nil, errors.New("x") },
		"panic": func(context.Context, string, any) (any, error) { panic("x") },
		"late": func(context.Context, string, any) (any, error) {
			time.Sleep(100 * time.Millisecond)
			return []any{"t"}, nil
		},
		"ctx": func(ctx context.Context, _ string, _ any) (any, error) { <-ctx.Done(); return []any{"t"}, nil },
	} {
		if r117policyCapKeptBy(c) {
			t.Errorf("client failure %s kept the tool", name)
		}
	}
	if r117policyCapKeptBy(nil) {
		t.Error("nil client kept the tool")
	}
}

func r117policyCapKept(answer any) bool {
	return r117policyCapKeptBy(r117policyClient(func(context.Context, string, any) (any, error) { return answer, nil }))
}

func r117policyCapKeptBy(c PolicyClient) bool {
	mw := OPACapabilityMiddleware(c, CapabilityMiddlewareOptions{Path: "p", Timeout: 40 * time.Millisecond})
	params := &provider.GenerateOptions{Tools: []types.Tool{{Name: "t"}}}
	out, err := mw.TransformParams(context.Background(), "generate", params, nil)
	return err == nil && out != nil && len(out.Tools) == 1
}
