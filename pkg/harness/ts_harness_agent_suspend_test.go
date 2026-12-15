package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the "suspend while a host tool is in flight" cases of TS
// harness-agent.test.ts. The TS mock rejects tool-result submission once the
// channel is closed; the Go mock records every submission, so each case also
// asserts that nothing was submitted to the closed runtime.

// tsHASuspendRig wires a mock harness whose first turn stays open until the
// host suspends it (TS promptDone + onSuspendTurn).
type tsHASuspendRig struct {
	finish chan struct{}
	closed chan struct{}
	once   sync.Once
}

func newTSHASuspendRig() *tsHASuspendRig {
	return &tsHASuspendRig{finish: make(chan struct{}), closed: make(chan struct{})}
}

func (r *tsHASuspendRig) promptDone() <-chan struct{} {
	select {
	case <-r.finish:
		return nil
	default:
		return r.finish
	}
}

func (r *tsHASuspendRig) doSuspendTurn(context.Context) (*ContinueTurnState, error) {
	r.once.Do(func() { close(r.closed); close(r.finish) })
	return NewContinueTurnState("mock", map[string]any{})
}

func tsHARoundTrip[T any](t *testing.T, in *T) *T {
	t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out := new(T)
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tsHAToolResultScript(calls []StreamPart, results []StreamPart) func(func(string, interface{})) []StreamPart {
	return func(func(string, interface{})) []StreamPart {
		return append(append([]StreamPart(nil), calls...), results...)
	}
}

// collectTypes drains a fullStream into chunk types plus tool-error count.
func tsHACollectTypes(result *ai.StreamTextResult) (types []string, toolErrors int) {
	for {
		c, err := result.FullStream().Next()
		if err != nil {
			return
		}
		if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil && c.ToolResult.Error != nil {
			types = append(types, "tool-error")
			toolErrors++
			continue
		}
		types = append(types, string(c.Type))
	}
}

func tsHACount(parts []string, ty string) int {
	n := 0
	for _, p := range parts {
		if p == ty {
			n++
		}
	}
	return n
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > preserves dispatched host results when the adapter suspends ($count calls, error=$error, validation=$suspendDuringValidation)
func TestTSHarnessAgentPreservesDispatchedHostResultsWhenAdapterSuspends(t *testing.T) {
	for _, tc := range []struct {
		count               int
		fail, valDuringSusp bool
	}{{1, false, false}, {3, true, false}, {1, false, true}} {
		tc := tc
		t.Run(fmt.Sprintf("count=%d error=%v validation=%v", tc.count, tc.fail, tc.valDuringSusp), func(t *testing.T) {
			rig := newTSHASuspendRig()
			work := make(chan struct{})
			started := make(chan struct{})
			var startOnce sync.Once
			var mu sync.Mutex
			var executeCalls int
			var completed []string
			research := types.Tool{Name: "research", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}},
				ValidateInput: func(in interface{}) (interface{}, error) {
					if tc.valDuringSusp {
						startOnce.Do(func() { close(started) })
						testwait.Recv(t, work)
					}
					return in, nil
				},
				Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					executeCalls++
					n := executeCalls
					mu.Unlock()
					if n == tc.count {
						startOnce.Do(func() { close(started) })
					}
					testwait.Recv(t, work)
					q := in["query"].(string)
					mu.Lock()
					completed = append(completed, q)
					mu.Unlock()
					if tc.fail && q == "1" {
						return nil, errors.New("tool unavailable")
					}
					return map[string]interface{}{"answer": q}, nil
				}}
			var calls, results []StreamPart
			for i := 0; i < tc.count; i++ {
				id := fmt.Sprintf("call-%d", i)
				calls = append(calls, &ToolCallPart{ToolCallID: id, ToolName: "research", Input: fmt.Sprintf(`{"query":"%d"}`, i)})
				results = append(results, &ToolResultPart{ToolCallID: id, ToolName: "research", Result: map[string]interface{}{"answer": id}})
			}
			mock := newMockHarness(mockHarnessOptions{
				script:         func(func(string, interface{})) []StreamPart { return calls },
				promptDone:     rig.promptDone,
				doSuspendTurn:  rig.doSuspendTurn,
				continueScript: func(func(string, interface{})) []StreamPart { return append(results, tsHAFinishToolCalls()...) },
			})
			tsHAContinuations := 0
			sess := mock.session.(*mockSession)
			origContinue := sess.doContinueTurn
			sess.doContinueTurn = func(ctx context.Context, o ContinueTurnOptions) (PromptControl, error) {
				tsHAContinuations++
				return origContinue(ctx, o)
			}
			a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"research": research}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			sb := testSandbox()
			session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb})
			if err != nil {
				t.Fatal(err)
			}
			first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "research"}})
			if err != nil {
				t.Fatal(err)
			}
			type partsOut struct {
				types  []string
				errors int
			}
			firstCh := make(chan partsOut, 1)
			go func() { ty, n := tsHACollectTypes(first); firstCh <- partsOut{ty, n} }()
			testwait.Recv(t, started)
			type susp struct {
				state *ContinueTurnState
				err   error
			}
			suspCh := make(chan susp, 1)
			go func() { st, err := session.SuspendTurn(ctx); suspCh <- susp{st, err} }()
			testwait.Recv(t, rig.closed)
			close(work)
			var s susp
			select {
			case s = <-suspCh:
			case <-time.After(10 * time.Second):
				t.Fatal("SuspendTurn did not return")
			}
			if s.err != nil {
				t.Fatal(s.err)
			}
			fp := <-firstCh
			mu.Lock()
			nCompleted := len(completed)
			mu.Unlock()
			if nCompleted != tc.count || len(s.state.PendingToolResults) != tc.count {
				t.Fatalf("completed=%d pendingToolResults=%d, want %d each", nCompleted, len(s.state.PendingToolResults), tc.count)
			}
			if len(mock.toolResults) != 0 {
				t.Fatalf("closed runtime received %+v", mock.toolResults)
			}
			wantErr := 0
			if tc.fail {
				wantErr = 1
			}
			if tsHACount(fp.types, "error") != 0 || tsHACount(fp.types, "tool-result") != tc.count-wantErr || tsHACount(fp.types, "tool-error") != wantErr {
				t.Fatalf("first parts = %v", fp.types)
			}
			resumed, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: session.SessionID(), ContinueFrom: tsHARoundTrip(t, s.state), SandboxSession: sb})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resumed.Destroy(ctx) }()
			second, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: resumed}}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			secondTypes, _ := tsHACollectTypes(second)
			mu.Lock()
			defer mu.Unlock()
			if executeCalls != tc.count || len(mock.prompts) != 1 || tsHAContinuations != 1 || len(mock.toolResults) != tc.count {
				t.Fatalf("execute=%d prompts=%d continues=%d submitted=%d", executeCalls, len(mock.prompts), tsHAContinuations, len(mock.toolResults))
			}
			sort.Slice(mock.toolResults, func(i, j int) bool { return mock.toolResults[i].ToolCallID < mock.toolResults[j].ToolCallID })
			for i, r := range mock.toolResults {
				wantCall := fmt.Sprintf("call-%d", i)
				if r.ToolCallID != wantCall {
					t.Fatalf("submitted[%d] = %+v", i, r)
				}
				if tc.fail && i == 1 {
					if !r.IsError || !reflect.DeepEqual(r.Output, map[string]interface{}{"error": "Error: tool unavailable"}) {
						t.Fatalf("submitted[1] = %+v, want the tool error", r)
					}
				} else if r.IsError || !reflect.DeepEqual(r.Output, map[string]interface{}{"answer": fmt.Sprint(i)}) {
					t.Fatalf("submitted[%d] = %+v", i, r)
				}
			}
			if tsHACount(secondTypes, "tool-result") != 0 || tsHACount(secondTypes, "tool-error") != 0 || tsHACount(secondTypes, "finish-step") != 1 {
				t.Fatalf("second parts = %v", secondTypes)
			}
			if n := len(second.Steps()); n != 1 {
				t.Fatalf("second steps = %d, want 1", n)
			}
		})
	}
}

func tsHAFinishToolCalls() []StreamPart {
	return []StreamPart{
		&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}},
		&FinishPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}},
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > preserves a resumed approved host call across another suspension
func TestTSHarnessAgentPreservesResumedApprovedHostCallAcrossAnotherSuspension(t *testing.T) {
	rig := newTSHASuspendRig()
	work := make(chan struct{})
	started := make(chan struct{})
	var startOnce sync.Once
	var mu sync.Mutex
	var executed int
	research := types.Tool{Name: "research", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			executed++
			mu.Unlock()
			startOnce.Do(func() { close(started) })
			testwait.Recv(t, work)
			return map[string]interface{}{"answer": "retained"}, nil
		}}
	continuations := 0
	mock := newMockHarness(mockHarnessOptions{
		script:        func(func(string, interface{})) []StreamPart { return nil },
		promptDone:    rig.promptDone,
		doSuspendTurn: rig.doSuspendTurn,
		continueScript: func(func(string, interface{})) []StreamPart {
			continuations++
			if continuations == 1 {
				return nil
			}
			return append([]StreamPart{&ToolResultPart{ToolCallID: "call-1", ToolName: "research", Result: map[string]interface{}{"answer": "retained"}}}, tsHAFinishToolCalls()...)
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"research": research}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sb := testSandbox()
	f := false
	cf, err := NewContinueTurnState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	cf.PendingToolApprovals = []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "research", Input: "{}", Kind: "custom", ProviderExecuted: &f}}
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb, ContinueFrom: cf})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}},
		[]types.ToolApprovalResponseContent{{ApprovalID: "approval-1", Approved: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	firstCh := make(chan []string, 1)
	go func() { ty, _ := tsHACollectTypes(first); firstCh <- ty }()
	testwait.Recv(t, started)
	type susp struct {
		state *ContinueTurnState
		err   error
	}
	suspCh := make(chan susp, 1)
	go func() { st, err := session.SuspendTurn(ctx); suspCh <- susp{st, err} }()
	testwait.Recv(t, rig.closed)
	close(work)
	var s susp
	select {
	case s = <-suspCh:
	case <-time.After(10 * time.Second):
		t.Fatal("SuspendTurn did not return")
	}
	if s.err != nil {
		t.Fatal(s.err)
	}
	firstParts := <-firstCh
	if tsHACount(firstParts, "error") != 0 || tsHACount(firstParts, "tool-result") != 1 {
		t.Fatalf("first parts = %v", firstParts)
	}
	if len(s.state.PendingToolResults) != 1 || len(s.state.PendingToolApprovals) != 0 {
		t.Fatalf("pendingToolResults=%d pendingToolApprovals=%d, want 1/0", len(s.state.PendingToolResults), len(s.state.PendingToolApprovals))
	}
	resumed, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: session.SessionID(), ContinueFrom: tsHARoundTrip(t, s.state), SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Destroy(ctx) }()
	second, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: resumed}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if executed != 1 || len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "call-1" || !reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"answer": "retained"}) {
		t.Fatalf("executed=%d toolResults=%+v", executed, mock.toolResults)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.%s() preserves an in-flight host result in its nested continuation
func TestTSHarnessAgentSessionDetachAndStopPreserveInFlightHostResultInNestedContinuation(t *testing.T) {
	for _, method := range []string{"detach", "stop"} {
		method := method
		t.Run(method, func(t *testing.T) {
			rig := newTSHASuspendRig()
			work := make(chan struct{})
			started := make(chan struct{})
			var mu sync.Mutex
			var executed int
			research := types.Tool{Name: "research", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					executed++
					mu.Unlock()
					close(started)
					testwait.Recv(t, work)
					return map[string]interface{}{"answer": "retained"}, nil
				}}
			continuations := 0
			mock := newMockHarness(mockHarnessOptions{
				script: func(func(string, interface{})) []StreamPart {
					return []StreamPart{&ToolCallPart{ToolCallID: "call-1", ToolName: "research", Input: "{}"}}
				},
				promptDone:    rig.promptDone,
				doSuspendTurn: rig.doSuspendTurn,
				continueScript: func(func(string, interface{})) []StreamPart {
					return append([]StreamPart{&ToolResultPart{ToolCallID: "call-1", ToolName: "research", Result: map[string]interface{}{"answer": "retained"}}}, tsHAFinishToolCalls()...)
				},
			})
			sess := mock.session.(*mockSession)
			origContinue := sess.doContinueTurn
			sess.doContinueTurn = func(ctx context.Context, o ContinueTurnOptions) (PromptControl, error) {
				continuations++
				return origContinue(ctx, o)
			}
			a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"research": research}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			sb := testSandbox()
			session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb})
			if err != nil {
				t.Fatal(err)
			}
			first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "research"}})
			if err != nil {
				t.Fatal(err)
			}
			firstRead := make(chan error, 1)
			go func() { firstRead <- first.ConsumeStream() }()
			testwait.Recv(t, started)
			type ended struct {
				state *ResumeSessionState
				err   error
			}
			endCh := make(chan ended, 1)
			go func() {
				var st *ResumeSessionState
				var err error
				if method == "detach" {
					st, err = session.Detach(ctx)
				} else {
					st, err = session.Stop(ctx)
				}
				endCh <- ended{st, err}
			}()
			testwait.Recv(t, rig.closed)
			close(work)
			var e ended
			select {
			case e = <-endCh:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not return", method)
			}
			if e.err != nil {
				t.Fatal(e.err)
			}
			<-firstRead
			if e.state.ContinueFrom == nil || len(e.state.ContinueFrom.PendingToolResults) != 1 {
				t.Fatalf("resume state = %+v", e.state)
			}
			pr := e.state.ContinueFrom.PendingToolResults[0]
			if pr.ToolCallID != "call-1" || pr.ToolName != "research" || pr.Input != "{}" || pr.CompletedResult == nil ||
				!reflect.DeepEqual(pr.CompletedResult.Output, map[string]interface{}{"answer": "retained"}) {
				t.Fatalf("pending result = %+v", pr)
			}
			if len(mock.toolResults) != 0 {
				t.Fatalf("closed runtime received %+v", mock.toolResults)
			}
			resumed, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: session.SessionID(), ResumeFrom: tsHARoundTrip(t, e.state), SandboxSession: sb})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resumed.Destroy(ctx) }()
			second, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: resumed}}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := second.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if executed != 1 || continuations != 1 || len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "call-1" ||
				!reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"answer": "retained"}) {
				t.Fatalf("executed=%d continues=%d toolResults=%+v", executed, continuations, mock.toolResults)
			}
		})
	}
}
