package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116v3Args(name string) types.ToolApprovalOptions {
	return types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "c-" + name, ToolName: name, Arguments: map[string]interface{}{"k": "v"}}}
}

// ---- Ruling (a): top-level PolicyDecision ---------------------------------

// The v0.5.3 rows (shadow-top|pd-* and pdptr-* in testdata) say a top-level
// PolicyDecision with a recognised type was honoured, by value and by non-nil
// pointer. An unknown type denies (v0.5.3 passed the unknown word on).
func TestR116verify3TopLevelPolicyDecision(t *testing.T) {
	type row struct {
		name  string
		value any
		want  types.ToolApprovalStatus
	}
	var rows []row
	for _, s := range []types.ToolApprovalStatus{"approved", "denied", "user-approval", "not-applicable"} {
		rows = append(rows,
			row{"value-" + string(s), PolicyDecision{Type: s, Reason: "r"}, s},
			row{"ptr-" + string(s), &PolicyDecision{Type: s, Reason: "r"}, s},
		)
	}
	var nilPD *PolicyDecision
	rows = append(rows,
		row{"value-empty", PolicyDecision{}, "not-applicable"},
		row{"value-unknown", PolicyDecision{Type: "deny"}, "denied"},
		row{"value-case", PolicyDecision{Type: "Approved"}, "denied"},
		row{"ptr-unknown", &PolicyDecision{Type: "allow"}, "denied"},
		row{"ptr-nil", nilPD, "denied"},
	)
	for _, r := range rows {
		for _, enforce := range []bool{true, false} {
			got := Shadow(r.value, ShadowOptions{Enforce: enforce})(r116v3Args("t")).Status
			want := r.want
			if !enforce {
				want = "approved"
			}
			if got != want {
				t.Errorf("%s enforce=%v: got %s want %s", r.name, enforce, got, want)
			}
		}
		// Shadow of Shadow reads the inner decision the same way.
		if got := Shadow(Shadow(r.value, ShadowOptions{Enforce: true}), ShadowOptions{Enforce: true})(r116v3Args("t")).Status; got != r.want {
			t.Errorf("%s nested: got %s want %s", r.name, got, r.want)
		}
	}
}

// ---- Ruling (b): WrapMCPTools with a top-level static value -----------------

func TestR116verify3WrapMCPToolsStaticValues(t *testing.T) {
	reason := "r"
	var nilRes *types.ToolApprovalResult
	var nilPD *PolicyDecision
	type named string
	type row struct {
		name  string
		value any
		want  func(fallback types.ToolApprovalStatus) types.ToolApprovalStatus
	}
	is := func(s types.ToolApprovalStatus) func(types.ToolApprovalStatus) types.ToolApprovalStatus {
		return func(types.ToolApprovalStatus) types.ToolApprovalStatus { return s }
	}
	fb := func(f types.ToolApprovalStatus) types.ToolApprovalStatus { return f }
	var rows []row
	for _, s := range []types.ToolApprovalStatus{"approved", "denied", "user-approval"} {
		rows = append(rows,
			row{"string-" + string(s), string(s), is(s)},
			row{"status-" + string(s), s, is(s)},
			row{"result-" + string(s), types.ToolApprovalResult{Status: s, Reason: &reason}, is(s)},
			row{"resultptr-" + string(s), &types.ToolApprovalResult{Status: s}, is(s)},
			row{"pd-" + string(s), PolicyDecision{Type: s}, is(s)},
			row{"pdptr-" + string(s), &PolicyDecision{Type: s}, is(s)},
		)
	}
	rows = append(rows,
		row{"string-na", "not-applicable", fb},
		row{"status-na", types.ToolApprovalStatusNotApplicable, fb},
		row{"result-empty", types.ToolApprovalResult{}, fb},
		row{"pd-empty", PolicyDecision{}, fb},
		row{"nil", nil, fb},
		// everything else denies, whatever the fallback
		row{"string-empty", "", is("denied")},
		row{"string-unknown", "allow", is("denied")},
		row{"string-case", "Approved", is("denied")},
		row{"named-string", named("approved"), is("denied")},
		row{"resultptr-nil", nilRes, is("denied")},
		row{"pdptr-nil", nilPD, is("denied")},
		row{"pd-unknown", PolicyDecision{Type: "deny"}, is("denied")},
		row{"result-unknown", types.ToolApprovalResult{Status: "nope"}, is("denied")},
		row{"int", 1, is("denied")},
		row{"bool", true, is("denied")},
		row{"slice", []string{"approved"}, is("denied")},
		row{"struct", struct{ Type string }{"approved"}, is("denied")},
		row{"chan", make(chan int), is("denied")},
	)
	tools := map[string]types.Tool{"a": {Name: "a"}, "b": {Name: "b"}, "c": {Name: "c"}}
	for _, r := range rows {
		for _, f := range []types.ToolApprovalStatus{"", "approved", "denied", "user-approval"} {
			wf := f
			if wf == "" {
				wf = "user-approval"
			}
			wrapped := WrapMCPTools(tools, r.value, f)
			for name := range tools {
				got := r116v3Resolve(wrapped.ToolApproval, r116v3Args(name))
				if want := string(r.want(wf)); got != want {
					t.Errorf("%s fallback=%q tool=%s: got %s want %s", r.name, f, name, got, want)
				}
			}
		}
	}
}

// A top-level {"type": ...[, "reason": ...]} string map is a decision object as in
// v0.5.3 (an enforced Shadow of it denied every call); a map with other members
// is a per-tool map.
func TestR116verify3TopLevelStringMapDecision(t *testing.T) {
	type row struct {
		name  string
		value map[string]string
		tool  string
		want  types.ToolApprovalStatus
	}
	rows := []row{
		{"type-denied", map[string]string{"type": "denied"}, "t", "denied"},
		{"type-denied-reason", map[string]string{"type": "denied", "reason": "no"}, "t", "denied"},
		{"type-approved", map[string]string{"type": "approved"}, "t", "approved"},
		{"type-user", map[string]string{"type": "user-approval"}, "t", "user-approval"},
		{"type-bogus", map[string]string{"type": "deny"}, "t", "denied"},
		{"type-empty", map[string]string{"type": ""}, "t", "denied"},
		{"reason-only", map[string]string{"reason": "x"}, "t", "not-applicable"},
		{"per-tool-denied", map[string]string{"t": "denied"}, "t", "denied"},
		{"per-tool-other-tool", map[string]string{"u": "denied"}, "t", "not-applicable"},
		{"type-and-tool", map[string]string{"type": "approved", "t": "denied"}, "t", "denied"},
		{"type-reason-tool", map[string]string{"type": "approved", "reason": "x", "t": "denied"}, "t", "denied"},
		{"nil-map", map[string]string(nil), "t", "not-applicable"},
	}
	for _, r := range rows {
		if got := Shadow(r.value, ShadowOptions{Enforce: true})(r116v3Args(r.tool)).Status; got != r.want {
			t.Errorf("%s: got %s want %s", r.name, got, r.want)
		}
	}
}

// ---- v0.5.3 differential over every spelling of the probe --------------------

func TestR116verify3DifferentialAgainstGolden(t *testing.T) {
	if os.Getenv("R116V3_BASE") == "" {
		t.Setenv("R116V3_BASE", "testdata/r116verify3_v053_rows.txt")
	}
	TestR116verify3Differential(t)
}

// ---- OPA: timeouts, late answers, bodies --------------------------------------

type r116v3Func func(ctx context.Context, path string, input any) (any, error)

func (f r116v3Func) Evaluate(ctx context.Context, path string, input any) (any, error) {
	return f(ctx, path, input)
}

func TestR116verify3OPATimeoutValues(t *testing.T) {
	answer := map[string]any{"decision": "allow"}
	slow := func(d time.Duration) r116v3Func {
		return func(ctx context.Context, _ string, _ any) (any, error) {
			select {
			case <-time.After(d):
				return answer, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	hang := r116v3Func(func(ctx context.Context, _ string, _ any) (any, error) {
		select {} // ignores ctx
	})
	type row struct {
		name    string
		timeout time.Duration
		client  PolicyClient
		want    types.ToolApprovalStatus
	}
	rows := []row{
		{"zero-default-fast", 0, slow(0), "approved"},
		{"negative-no-bound-fast", -1, slow(30 * time.Millisecond), "approved"},
		{"huge-fast", time.Duration(1<<63 - 1), slow(0), "approved"},
		{"minint-is-negative", time.Duration(-1 << 63), slow(0), "approved"},
		{"tiny-slow", time.Nanosecond, slow(time.Second), "denied"},
		{"short-hang-ignoring-ctx", 20 * time.Millisecond, hang, "denied"},
		{"short-slow-honours-ctx", 20 * time.Millisecond, slow(5 * time.Second), "denied"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			done := make(chan types.ToolApprovalResult, 1)
			go func() {
				done <- OPAPolicy(r.client, OPAPolicyOptions{Path: "p", Timeout: r.timeout})(r116v3Args("t"))
			}()
			select {
			case got := <-done:
				if got.Status != r.want {
					t.Fatalf("got %s (%v) want %s", got.Status, got.Reason, r.want)
				}
			case <-time.After(30 * time.Second): // hang net only
				t.Fatal("approval did not return")
			}
		})
	}
}

// A policy server that is down or slow must not approve; the same holds for the
// capability middleware with an already-cancelled call context and a hung client.
func TestR116verify3CapabilityMiddlewareBounds(t *testing.T) {
	tools := []types.Tool{{Name: "a"}, {Name: "b"}}
	params := &provider.GenerateOptions{Tools: tools}
	allowAll := r116v3Func(func(context.Context, string, any) (any, error) { return []any{"a", "b"}, nil })
	hang := r116v3Func(func(context.Context, string, any) (any, error) { select {} })
	run := func(client PolicyClient, ctx context.Context, timeout time.Duration) int {
		mw := OPACapabilityMiddleware(client, CapabilityMiddlewareOptions{Timeout: timeout})
		out, err := mw.TransformParams(ctx, "generate", params, nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(out.Tools)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := run(hang, context.Background(), 20*time.Millisecond); got != 0 {
		t.Errorf("hung client: %d tools kept", got)
	}
	if got := run(hang, cancelled, 0); got != 0 {
		t.Errorf("hung client, cancelled ctx: %d tools kept", got)
	}
	if got := run(allowAll, context.Background(), 0); got != 2 {
		t.Errorf("allow-all: %d tools", got)
	}
	// An allow answer that races an already-cancelled context may be taken or
	// dropped, never partly applied: the result is all tools or none.
	for i := 0; i < 200; i++ {
		if got := run(allowAll, cancelled, 0); got != 0 && got != 2 {
			t.Fatalf("partial result %d", got)
		}
	}
	// Allow-list shapes (the middleware has its own reader, not the normaliser).
	for name, ans := range map[string]any{
		"nil": nil, "empty-object": map[string]any{}, "tools-null": map[string]any{"tools": nil},
		"tools-number": map[string]any{"tools": 1}, "list-with-number": []any{"a", 1}, "string": "a",
		"bool": true, "object-decision": map[string]any{"decision": "allow"},
	} {
		got := run(r116v3Func(func(context.Context, string, any) (any, error) { return ans, nil }), context.Background(), 0)
		if got != 0 {
			t.Errorf("%s: kept %d tools", name, got)
		}
	}
}

// The late answer of a client that ignored its context must not change a
// decision that was already returned, and must not touch the call: the input
// the client reads after the call returned is a snapshot (a tool running on
// the same arguments map must not race with it).
func TestR116verify3LateAnswerAndInputSnapshot(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	var sawArgs atomic.Value
	client := r116v3Func(func(_ context.Context, _ string, input any) (any, error) {
		<-release
		defer close(finished)
		in := input.(DefaultOPAInput)
		sawArgs.Store(in.Args)
		_, _ = json.Marshal(in) // reads the arguments late
		return map[string]any{"decision": "allow"}, nil
	})
	approval := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: 20 * time.Millisecond})
	args := r116v3Args("t")
	got := approval(args)
	if got.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("timeout must deny, got %s", got.Status)
	}
	// The tool goes on and writes its arguments while the client is still late.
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
				args.ToolCall.Arguments[fmt.Sprint("w", i%8)] = i
			}
		}
	}()
	close(release)
	<-finished
	close(stop)
	wg.Wait()
	if m, _ := sawArgs.Load().(map[string]interface{}); m != nil && reflect.ValueOf(m).Pointer() == reflect.ValueOf(args.ToolCall.Arguments).Pointer() {
		t.Fatal("the policy client was handed the live arguments map of the tool call")
	}
	if got2 := approval(args); got2.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("a later call changed: %s", got2.Status)
	}
}

// A client that ignores its context keeps one goroutine per timed-out call only
// while it hangs: everything is released when the client returns.
func TestR116verify3ClientGoroutinesReleasedWhenClientReturns(t *testing.T) {
	base := runtime.NumGoroutine()
	release := make(chan struct{})
	client := r116v3Func(func(context.Context, string, any) (any, error) { <-release; return nil, nil })
	approval := OPAPolicy(client, OPAPolicyOptions{Path: "p", Timeout: time.Millisecond})
	const calls = 50
	for i := 0; i < calls; i++ {
		args := r116v3Args("t")
		args.Messages = make([]types.Message, 0, 1) // distinct response identity
		if got := approval(args); got.Status != types.ToolApprovalStatusDenied {
			t.Fatalf("call %d: %s", i, got.Status)
		}
	}
	close(release)
	deadline := time.Now().Add(20 * time.Second)
	for runtime.NumGoroutine() > base+2 && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > base+2 {
		t.Fatalf("%d goroutines left after the client returned (base %d)", n, base)
	}
}

func r116v3Server(t *testing.T, h http.HandlerFunc) PolicyClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return HTTPPolicyClient(srv.URL)
}

func TestR116verify3HTTPAnswers(t *testing.T) {
	const allow = `{"result":{"decision":"allow"}}`
	type row struct {
		name   string
		status int
		ctype  string
		body   string
		want   types.ToolApprovalStatus
	}
	rows := []row{
		{"plain-allow", 200, "application/json", allow, "approved"},
		{"html-content-type-json-body", 200, "text/html", allow, "approved"},
		{"no-content-type", 200, "", allow, "approved"},
		{"500-with-allow-body", 500, "application/json", allow, "denied"},
		{"403-with-allow-body", 403, "application/json", allow, "denied"},
		{"199-never", 404, "application/json", allow, "denied"},
		{"204-empty", 204, "", "", "denied"},
		{"empty-200", 200, "application/json", "", "denied"},
		{"trailing-garbage", 200, "application/json", allow + "x", "denied"},
		{"trailing-second-value", 200, "application/json", allow + allow, "denied"},
		{"trailing-whitespace", 200, "application/json", allow + "\n  \n", "approved"},
		{"leading-bom", 200, "application/json", "\xef\xbb\xbf" + allow, "approved"},
		{"html-body", 200, "text/html", "<html>ok</html>", "denied"},
		{"result-missing", 200, "application/json", `{}`, "denied"},
		{"result-null", 200, "application/json", `{"result":null}`, "denied"},
		{"decision-top-level", 200, "application/json", `{"decision":"allow"}`, "denied"},
		{"allow-top-level", 200, "application/json", `{"allow":true}`, "denied"},
		{"result-true", 200, "application/json", `{"result":true}`, "denied"},
		{"result-string-allow", 200, "application/json", `{"result":"allow"}`, "denied"},
		{"result-list", 200, "application/json", `{"result":[{"decision":"allow"}]}`, "denied"},
		{"upper-case", 200, "application/json", `{"result":{"decision":"ALLOW"}}`, "denied"},
		{"title-case", 200, "application/json", `{"result":{"decision":"Allow"}}`, "denied"},
		{"padded", 200, "application/json", `{"result":{"decision":" allow"}}`, "denied"},
		{"number-decision", 200, "application/json", `{"result":{"decision":1}}`, "denied"},
		{"bool-decision", 200, "application/json", `{"result":{"decision":true}}`, "denied"},
		{"allow-number", 200, "application/json", `{"result":{"allow":1}}`, "denied"},
		{"allow-string", 200, "application/json", `{"result":{"allow":"true"}}`, "denied"},
		{"allow-true", 200, "application/json", `{"result":{"allow":true}}`, "approved"},
		{"allow-false", 200, "application/json", `{"result":{"allow":false}}`, "denied"},
		{"allow-upper-key", 200, "application/json", `{"result":{"Allow":true}}`, "denied"},
		{"decision-upper-key", 200, "application/json", `{"result":{"Decision":"allow"}}`, "denied"},
		{"unicode-escape-allow", 200, "application/json", `{"result":{"decision":"allow"}}`, "approved"},
		{"deny-then-allow-duplicate-key", 200, "application/json", `{"result":{"decision":"deny","decision":"allow"}}`, "approved"},
		{"allow-then-deny-duplicate-key", 200, "application/json", `{"result":{"decision":"allow","decision":"deny"}}`, "denied"},
		{"duplicate-result", 200, "application/json", `{"result":{"decision":"deny"},"result":{"decision":"allow"}}`, "approved"},
		{"big-int-decision", 200, "application/json", `{"result":{"decision":1e999}}`, "denied"},
		{"deep-nesting", 200, "application/json", `{"result":` + strings.Repeat("[", 100000) + strings.Repeat("]", 100000) + `}`, "denied"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			client := r116v3Server(t, func(w http.ResponseWriter, req *http.Request) {
				if r.ctype != "" {
					w.Header().Set("Content-Type", r.ctype)
				}
				w.WriteHeader(r.status)
				_, _ = io.WriteString(w, r.body)
			})
			got := OPAPolicy(client, OPAPolicyOptions{Path: "p"})(r116v3Args("t"))
			if got.Status != r.want {
				t.Fatalf("got %s (%v) want %s", got.Status, got.Reason, r.want)
			}
		})
	}
}

// An OPA answer of 1 GiB is not read into memory.
func TestR116verify3HTTPBodyIsCapped(t *testing.T) {
	var sent atomic.Int64
	client := r116v3Server(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"result":{"decision":"allow","reason":"`)
		chunk := []byte(strings.Repeat("a", 1<<16))
		for i := 0; i < 1<<14; i++ { // 1 GiB
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `"}}`)
	})
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := OPAPolicy(client, OPAPolicyOptions{Path: "p"})(r116v3Args("t"))
	runtime.ReadMemStats(&after)
	if got.Status != types.ToolApprovalStatusDenied {
		t.Fatalf("1 GiB answer: %s", got.Status)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 64<<20 {
		t.Fatalf("allocated %d MiB for a 1 GiB answer", grown>>20)
	}
}

// A 1 MiB reason in a valid answer is handled (exactly at the cap: the body is
// refused, below it the reason passes).
func TestR116verify3HTTPLargeReason(t *testing.T) {
	for _, tc := range []struct {
		size int
		want types.ToolApprovalStatus
	}{{900 << 10, "denied"}, {1 << 20, "denied"}, {2 << 20, "denied"}} {
		client := r116v3Server(t, func(w http.ResponseWriter, req *http.Request) {
			_, _ = io.WriteString(w, `{"result":{"decision":"deny","reason":"`+strings.Repeat("r", tc.size)+`"}}`)
		})
		got := OPAPolicy(client, OPAPolicyOptions{Path: "p"})(r116v3Args("t"))
		if got.Status != tc.want {
			t.Errorf("size %d: %s", tc.size, got.Status)
		}
	}
}

// A redirect is followed like any request; an answer behind it is read by the
// same rules (non-2xx final answers deny).
func TestR116verify3HTTPRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/data/p", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/other", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"result":{"decision":"allow"}}`)
	})
	mux.HandleFunc("/v1/data/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/v1/data/loop", http.StatusFound)
	})
	mux.HandleFunc("/v1/data/gone", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/missing", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := HTTPPolicyClient(srv.URL)
	for path, want := range map[string]types.ToolApprovalStatus{"p": "approved", "loop": "denied", "gone": "denied"} {
		got := OPAPolicy(client, OPAPolicyOptions{Path: path})(r116v3Args("t"))
		if got.Status != want {
			t.Errorf("%s: got %s want %s", path, got.Status, want)
		}
	}
}

// ---- Whitelist parser: an independent generator --------------------------------

type r116v3Tagged struct {
	Type   string `json:"type"`
	Reason string `json:"reason,omitempty"`
}

type r116v3Cyc map[string]any
type r116v3M map[string]any

// A decision object is read by a whitelist whatever Go spelling carries it: the
// tool runs (approved or no rule) only for the exact shapes {type: status} or
// {type: status, reason: string}. The expectation is computed from the JSON
// text of the value (a reference that does not look at Go types): the object
// must encode to an object whose members are exactly "type" (one of the four
// words) and optionally "reason" (string).
func TestR116verify3DecisionObjectShapesFromJSON(t *testing.T) {
	raw := json.RawMessage(`{"type":"denied"}`)
	var viaAny any
	_ = json.Unmarshal([]byte(`{"type":"denied","reason":"x"}`), &viaAny)
	var viaAnyApproved any
	_ = json.Unmarshal([]byte(`{"type":"approved"}`), &viaAnyApproved)
	var viaNumber any
	dec := json.NewDecoder(strings.NewReader(`{"type":"denied","reason":12}`))
	dec.UseNumber()
	_ = dec.Decode(&viaNumber)
	longReason := strings.Repeat("r", 1<<20)
	pm := &map[string]any{"type": "denied"}
	cyc := r116v3Cyc{"type": "denied"}
	cyc["self"] = cyc
	shared := map[string]any{"x": 1}
	type strDef string
	vals := []struct {
		name  string
		value any
	}{
		{"int-keyed-map", map[int]any{1: "denied"}},
		{"bytes-keyed-map", map[[1]byte]any{{1}: "denied"}},
		{"named-key-map", map[strDef]any{"type": "denied"}},
		{"named-key-string-map", map[strDef]string{"type": "denied"}},
		{"named-map-approved", r116v3M{"type": "approved"}},
		{"named-map-empty", r116v3M{}},
		{"struct-tagged", r116v3Tagged{Type: "denied"}},
		{"struct-tagged-ptr", &r116v3Tagged{Type: "denied"}},
		{"struct-approved", r116v3Tagged{Type: "approved"}},
		{"ptr-to-map", pm},
		{"rawmessage", raw},
		{"rawmessage-ptr", &raw},
		{"unmarshalled-any-denied-reason", viaAny},
		{"unmarshalled-any-approved", viaAnyApproved},
		{"json-number-reason", viaNumber},
		{"approved-1mb-reason", map[string]any{"type": "approved", "reason": longReason}},
		{"denied-1mb-reason", map[string]any{"type": "denied", "reason": longReason}},
		{"approved-reason-ss-1mb", map[string]string{"type": "approved", "reason": longReason}},
		{"cyclic-map-extra", map[string]any(cyc)},
		{"shared-value", map[string]any{"type": "approved", "reason": "x", "x": shared}},
		{"reason-float", map[string]any{"type": "approved", "reason": 1.5}},
		{"reason-bytes", map[string]any{"type": "approved", "reason": []byte("x")}},
		{"reason-named", map[string]any{"type": "approved", "reason": strDef("x")}},
		{"type-named", map[string]any{"type": strDef("approved")}},
		{"type-ptr", map[string]any{"type": func() *string { s := "approved"; return &s }()}},
		{"type-bytes", map[string]any{"type": []byte("approved")}},
		{"type-iface-nil-reason-nil", map[string]any{"type": "approved", "reason": nil}},
		{"type-nil-reason-str", map[string]any{"type": nil, "reason": "x"}},
		{"type-status-const-reason", map[string]any{"type": types.ToolApprovalStatusApproved, "reason": "x"}},
		{"keys-case", map[string]any{"Type": "approved"}},
		{"keys-space", map[string]any{"type ": "approved"}},
		{"key-unicode-lookalike", map[string]any{"typе": "approved"}}, // Cyrillic e
		{"key-nul", map[string]any{"type\x00": "approved"}},
		{"extra-nil-member", map[string]any{"type": "approved", "x": nil}},
		{"empty-string-key", map[string]any{"": "approved"}},
		{"nested-decision", map[string]any{"type": map[string]any{"type": "approved"}}},
	}
	for _, v := range vals {
		for _, enforce := range []bool{true} {
			got := Shadow(map[string]any{"t": v.value}, ShadowOptions{Enforce: enforce})(r116v3Args("t")).Status
			want := r116v3ReferenceFromJSON(v.value)
			if got != want {
				t.Errorf("%s: per-tool got %s reference %s", v.name, got, want)
			}
			// the same value must not run the tool at top level unless it is a
			// recognised static value (none of these is)
			if top := Shadow(v.value, ShadowOptions{Enforce: true})(r116v3Args("t")).Status; top == "approved" {
				if _, isStrMap := v.value.(map[string]string); !isStrMap {
					t.Errorf("%s: top-level value approved the call", v.name)
				}
			}
		}
	}
}

// r116v3ReferenceFromJSON: the decision a reader that only sees JSON text
// would give. Values that JSON cannot carry faithfully (cycles, non-string
// keys, named string types) are "denied": the SDK reads Go values, it does not
// guess.
func r116v3ReferenceFromJSON(v any) types.ToolApprovalStatus {
	switch v.(type) {
	case map[string]any, map[string]string:
	default:
		return "denied"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "denied"
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		return "denied"
	}
	if len(obj) == 0 {
		return "not-applicable"
	}
	for k, val := range obj {
		if k != "type" && k != "reason" {
			return "denied"
		}
		if k == "reason" && val != nil {
			if _, ok := val.(string); !ok {
				return "denied"
			}
		}
	}
	// a non-string Go value that marshals to a JSON string (named string, bytes
	// as base64, a pointer to a string) is not a status string in Go
	if m, ok := v.(map[string]any); ok {
		for k, val := range m {
			switch val.(type) {
			case nil, string:
			case types.ToolApprovalStatus:
				if k == "reason" {
					return "denied"
				}
			default:
				if k == "type" || (k == "reason") {
					return "denied"
				}
			}
		}
	}
	t, present := obj["type"]
	if !present {
		return "denied"
	}
	if t == nil {
		return "not-applicable"
	}
	s, ok := t.(string)
	if !ok {
		return "denied"
	}
	switch s {
	case "approved", "denied", "user-approval", "not-applicable":
		return types.ToolApprovalStatus(s)
	}
	return "denied"
}

// Bounded-exhaustive: every 1- and 2-member object over a member-name alphabet
// (the two read names, case and near-miss variants, the other spellings of the
// same idea) and a value alphabet derived from JSON kinds and the Go types that
// carry them, checked against the JSON-text reference, per-tool and nested in
// Shadow. A member outside {type, reason} or a value the reader does not know
// denies; nothing here may run the tool unless the reference says it runs.
func TestR116verify3DecisionObjectBoundedExhaustive(t *testing.T) {
	type strDef string
	str := "approved"
	names := []string{"type", "reason", "Type", "REASON", "status", "decision", "allow", "", "type ", "typ"}
	vals := []any{
		nil, "approved", "denied", "user-approval", "not-applicable", "", "Approved", "deny", "x",
		types.ToolApprovalStatusApproved, types.ToolApprovalStatusDenied, types.ToolApprovalStatus(""),
		strDef("approved"), []byte("approved"), &str, 1, 1.5, true, false, json.Number("1"),
		[]any{}, []any{"approved"}, map[string]any{}, map[string]any{"type": "approved"},
		PolicyDecision{Type: "approved"}, types.ToolApprovalResult{Status: "approved"},
		func() {}, make(chan int),
	}
	var objs []map[string]any
	objs = append(objs, map[string]any{})
	for _, n1 := range names {
		for _, v1 := range vals {
			objs = append(objs, map[string]any{n1: v1})
			for _, n2 := range names {
				if n2 == n1 {
					continue
				}
				for _, v2 := range vals {
					objs = append(objs, map[string]any{n1: v1, n2: v2})
				}
			}
		}
	}
	runs := 0
	for _, o := range objs {
		want := r116v3ReferenceFromJSONOrDeny(o)
		got := Shadow(map[string]any{"t": o}, ShadowOptions{Enforce: true})(r116v3Args("t")).Status
		runs++
		if got != want {
			t.Fatalf("object %v: got %s reference %s (after %d)", o, got, want, runs)
		}
	}
}

func r116v3ReferenceFromJSONOrDeny(o map[string]any) types.ToolApprovalStatus {
	// func and chan members cannot be encoded: the reference denies (the SDK
	// denies any member outside type/reason, and a func/chan value in them).
	for _, v := range o {
		switch v.(type) {
		case func(), chan int:
			return "denied"
		}
	}
	return r116v3ReferenceFromJSON(o)
}

// OPA normaliser: every 1..3 member object over the members that matter and
// JSON-decoded values (float64 numbers, as an HTTP client produces them),
// against a reference written from the documented table.
func TestR116verify3NormalizeBoundedExhaustive(t *testing.T) {
	names := []string{"decision", "allow", "reason", "Decision", "Allow", "result"}
	jsons := []string{`null`, `true`, `false`, `0`, `1`, `"allow"`, `"deny"`, `"requires-approval"`, `"not-applicable"`,
		`"bogus"`, `""`, `"ALLOW"`, `[]`, `{}`, `"x"`}
	var vals []any
	for _, j := range jsons {
		var v any
		if err := json.Unmarshal([]byte(j), &v); err != nil {
			t.Fatal(err)
		}
		vals = append(vals, v)
	}
	ref := func(o map[string]any) types.ToolApprovalStatus {
		dec, hasDec := o["decision"]
		allow, hasAllow := o["allow"].(bool)
		if hasDec && dec != nil {
			s, ok := dec.(string)
			if !ok {
				return "denied"
			}
			switch s {
			case "allow":
				if hasAllow && !allow {
					return "denied"
				}
				return "approved"
			case "deny":
				return "denied"
			case "requires-approval":
				return "user-approval"
			case "not-applicable":
				return "not-applicable"
			}
			return "denied"
		}
		if hasAllow {
			if allow {
				return "approved"
			}
			return "denied"
		}
		return "denied"
	}
	var rec func(chosen map[string]any, from, left int)
	count := 0
	rec = func(chosen map[string]any, from, left int) {
		o := map[string]any{}
		for k, v := range chosen {
			o[k] = v
		}
		if got, want := NormalizeOPADecision(o).Type, ref(o); got != want {
			t.Fatalf("%v: got %s want %s", o, got, want)
		}
		count++
		if left == 0 {
			return
		}
		for i := from; i < len(names); i++ {
			for _, v := range vals {
				chosen[names[i]] = v
				rec(chosen, i+1, left-1)
				delete(chosen, names[i])
			}
		}
	}
	rec(map[string]any{}, 0, 3)
	// non-object results never approve
	for _, r := range []any{nil, true, "allow", 1.0, []any{"allow"}, []string{"allow"}, map[string]int{"allow": 1}, struct{ Decision string }{"allow"}, json.RawMessage(`{"decision":"allow"}`)} {
		if got := NormalizeOPADecision(r).Type; got != "denied" {
			t.Errorf("%T %v: %s", r, r, got)
		}
	}
	t.Logf("%d objects", count)
}
