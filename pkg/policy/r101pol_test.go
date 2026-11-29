package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r101polCall is a tool call whose input names its run, so a policy input that
// carries another run's call is visible.
func r101polCall(run, i int) types.ToolCall {
	return portcarryCall(fmt.Sprintf("r%d-c%d", run, i), fmt.Sprintf("tool-r%d-c%d", run, i),
		map[string]interface{}{"run": float64(run), "secret": fmt.Sprintf("secret-%d", run)})
}

// r101polLeaks reports whether the policy input holds anything of another run.
func r101polLeaks(in DefaultOPAInput, run int) string {
	raw, _ := json.Marshal(in)
	text := string(raw)
	for other := 0; other < 64; other++ {
		if other != run && (strings.Contains(text, fmt.Sprintf("secret-%d\"", other)) || strings.Contains(text, fmt.Sprintf("tool-r%d-", other))) {
			return fmt.Sprintf("run %d input holds run %d data: %s", run, other, text)
		}
	}
	return ""
}

// State: opaState.responses, keyed by the first element's address and the
// length of the messages. Concurrent runs with their own slices (also with
// capacity and no elements) share no entry, on one policy or on one per run.
func TestR101polConcurrentRunsOnOnePolicyShareNothing(t *testing.T) {
	var mu sync.Mutex
	var leaks []string
	client := &portcarryClient{fn: func(_ string, in any) (any, error) {
		input := in.(DefaultOPAInput)
		run := int(input.Args.(map[string]interface{})["run"].(float64))
		if msg := r101polLeaks(input, run); msg != "" {
			mu.Lock()
			leaks = append(leaks, msg)
			mu.Unlock()
		}
		return map[string]any{"decision": "allow"}, nil
	}}
	shared := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	var wg sync.WaitGroup
	for run := 0; run < 32; run++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn := shared
			if run%2 == 1 {
				fn = OPAPolicy(client, OPAPolicyOptions{Path: "p"})
			}
			var messages []types.Message
			if run%4 < 2 {
				messages = append(messages, portcarryMessages()...)
			} else {
				messages = make([]types.Message, 0, 4)
			}
			for i := 0; i < 4; i++ {
				fn(types.ToolApprovalOptions{ToolCall: r101polCall(run, i), Messages: messages})
			}
		}()
	}
	wg.Wait()
	if len(leaks) > 0 {
		t.Fatal(leaks[0])
	}
}

// State: a collected messages slice whose address another slice reuses. A weak
// pointer made for the new slice never equals the one of the dead slice, so the
// new run sees none of the old run's calls.
func TestR101polReusedAddressesDoNotCarryCalls(t *testing.T) {
	var mu sync.Mutex
	var seen int
	client := &portcarryClient{fn: func(_ string, in any) (any, error) {
		mu.Lock()
		seen += len(in.(DefaultOPAInput).Messages)
		mu.Unlock()
		return map[string]any{"decision": "allow"}, nil
	}}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	for i := 0; i < 400; i++ {
		// Fresh single-element slices of one size come from the same size class,
		// so addresses are reused after a collection.
		messages := make([]types.Message, 1)
		approve(types.ToolApprovalOptions{ToolCall: r101polCall(i%60, 0), Messages: messages})
		runtime.KeepAlive(messages)
		if i%25 == 0 {
			runtime.GC()
		}
	}
	// 400 first calls, each evaluated once with exactly its own one message.
	if len(client.calls) != 400 || seen != 400 {
		t.Fatalf("evaluations %d, messages seen %d; want 400 and 400 (no earlier calls from a dead slice)", len(client.calls), seen)
	}
}

// State bound: entries of collected messages are swept, so a long-lived policy
// does not keep the tool inputs of finished runs without limit.
type r101polAllowClient struct{}

func (r101polAllowClient) Evaluate(context.Context, string, any) (any, error) {
	return map[string]any{"decision": "allow"}, nil
}

func TestR101polStateIsBounded(t *testing.T) {
	client := r101polAllowClient{}
	a := NewOPAPolicy(client, OPAPolicyOptions{Path: "p"})
	approve := a.Func()
	for i := 0; i < 2000; i++ {
		approve(types.ToolApprovalOptions{ToolCall: r101polCall(1, 0), Messages: make([]types.Message, 1)})
		if i%100 == 0 {
			runtime.GC()
		}
	}
	runtime.GC()
	runtime.GC()
	for i := 0; i < 200; i++ {
		approve(types.ToolApprovalOptions{ToolCall: r101polCall(1, 0), Messages: make([]types.Message, 1)})
	}
	a.state.mu.Lock()
	n := len(a.state.responses)
	a.state.mu.Unlock()
	if n > 1000 {
		t.Fatalf("%d entries kept for 2200 finished responses", n)
	}
}

// State: the per-fallback variants. Concurrent first use of the same fallback
// yields one approval; different fallbacks keep separate histories.
func TestR101polFallbackVariantsAreSharedPerFallbackOnly(t *testing.T) {
	client := &portcarryClient{fn: func(string, any) (any, error) { return map[string]any{"decision": "allow"}, nil }}
	a := NewOPAPolicy(client, OPAPolicyOptions{Path: "p"})
	got := make([]*OPAApproval, 16)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = a.forFallback(types.ToolApprovalStatusDenied)
		}()
	}
	wg.Wait()
	for _, v := range got {
		if v != got[0] {
			t.Fatal("concurrent forFallback returned different approvals for one fallback")
		}
	}
	if a.forFallback(types.ToolApprovalStatusUserApproval) == got[0] || got[0].state == a.state {
		t.Fatal("fallbacks share an evaluation history")
	}
}

// The earlier-call input is the input the policy was asked about: a tool that
// writes its arguments after the decision neither races with the evaluation of
// a later call nor changes what that evaluation sees. Run with -race.
func TestR101polEarlierCallInputIsASnapshot(t *testing.T) {
	var sawLater interface{}
	client := &portcarryClient{fn: func(_ string, in any) (any, error) {
		input := in.(DefaultOPAInput)
		raw, _ := json.Marshal(input) // reads every map of the input
		if input.Tool["name"] == "tool-r2-c1" {
			sawLater = string(raw)
		}
		return map[string]any{"decision": "allow"}, nil
	}}
	approve := OPAPolicy(client, OPAPolicyOptions{Path: "p"})
	messages := make([]types.Message, 0, 2)
	first := r101polCall(2, 0)
	approve(types.ToolApprovalOptions{ToolCall: first, Messages: messages})
	done := make(chan struct{})
	go func() { // the tool of the first call runs and changes its arguments
		defer close(done)
		for i := 0; i < 50; i++ {
			first.Arguments["secret"] = "changed"
			first.Arguments["extra"] = i
		}
	}()
	approve(types.ToolApprovalOptions{ToolCall: r101polCall(2, 1), Messages: messages})
	<-done
	if s, _ := sawLater.(string); !strings.Contains(s, "secret-2") || strings.Contains(s, "changed") {
		t.Fatalf("later evaluation saw %v, want the input as decided", sawLater)
	}
}

// Shadow: OnDecision runs off the caller's goroutine, so the event's input is
// a copy. Run with -race.
func TestR101polShadowEventInputIsACopy(t *testing.T) {
	got := make(chan string, 1)
	approve := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
		raw, _ := json.Marshal(e)
		// A logger that edits the input must not change the tool's arguments.
		if m, ok := e.ToolCall.Input.(map[string]interface{}); ok {
			m["logged"] = true
		}
		got <- string(raw)
	}})
	args := map[string]interface{}{"path": "/a", "nested": map[string]interface{}{"k": "v"}}
	res := approve(types.ToolApprovalOptions{ToolCall: portcarryCall("c1", "write", args)})
	if res.Status != types.ToolApprovalStatusApproved {
		t.Fatalf("shadow enforced a decision: %v", res.Status)
	}
	for i := 0; i < 50; i++ { // the tool writes its arguments
		args["path"] = fmt.Sprint("/b", i)
		args["nested"].(map[string]interface{})["k"] = i
	}
	if s := <-got; !strings.Contains(s, `"path":"/a"`) {
		t.Fatalf("event input %s, want the input as decided", s)
	}
	if _, polluted := args["logged"]; polluted {
		t.Fatal("OnDecision changed the tool's arguments")
	}
}

// Shadow: concurrent runs on one shadow deliver every event, each run's events
// in the order of its decisions, and an OnDecision that panics or never returns
// quickly does not change a decision.
func TestR101polShadowConcurrentRunsDeliverInOrder(t *testing.T) {
	var mu sync.Mutex
	order := map[string][]int{}
	var wg sync.WaitGroup
	wg.Add(32 * 5)
	approve := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
		defer wg.Done()
		var n int
		_, _ = fmt.Sscanf(e.ToolCall.ToolCallID[strings.Index(e.ToolCall.ToolCallID, "-")+1:], "%d", &n)
		mu.Lock()
		run := strings.Split(e.ToolCall.ToolCallID, "-")[0]
		order[run] = append(order[run], n)
		mu.Unlock()
		if n == 2 {
			panic("logger failure")
		}
	}})
	var runs sync.WaitGroup
	for r := 0; r < 32; r++ {
		runs.Add(1)
		go func() {
			defer runs.Done()
			for i := 0; i < 5; i++ {
				res := approve(types.ToolApprovalOptions{ToolCall: portcarryCall(fmt.Sprintf("run%d-%d", r, i), "t", nil)})
				if res.Status != types.ToolApprovalStatusApproved {
					t.Errorf("decision %v", res.Status)
				}
			}
		}()
	}
	runs.Wait()
	wg.Wait()
	for run, ns := range order {
		for i, n := range ns {
			if n != i {
				t.Fatalf("%s events delivered %v, want in decision order", run, ns)
			}
		}
	}
}

// Shadow: a slow OnDecision for one decision must not let the next decisions
// overtake it (TS calls onDecision in the order of the decisions).
func TestR101polShadowSlowEventKeepsOrder(t *testing.T) {
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	wg.Add(5)
	approve := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
		defer wg.Done()
		if e.ToolCall.ToolCallID == "c0" {
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		order = append(order, e.ToolCall.ToolCallID)
		mu.Unlock()
	}})
	for i := 0; i < 5; i++ {
		approve(types.ToolApprovalOptions{ToolCall: portcarryCall(fmt.Sprint("c", i), "t", nil)})
	}
	wg.Wait()
	if got := strings.Join(order, ","); got != "c0,c1,c2,c3,c4" {
		t.Fatalf("events delivered %s", got)
	}
}
