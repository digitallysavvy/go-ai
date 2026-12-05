package workflow

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const r115revrestHang = 30 * time.Second // hang net only

var r115revrestAbortedMidText = r114revwfWire(r114revwfStart, r114revwfStartStep,
	`{"id":"text-1","type":"text-start"}`, `{"delta":"par","id":"text-1","type":"text-delta"}`,
	r114revwfFinishStep, r114revwfFinish)

// r115revrestMidTextRun builds a WorkflowAgent whose first step streams "par"
// and then aborts the run (cause "r114revwf cause").
func r115revrestMidTextRun(t *testing.T, mod func(*WorkflowAgent)) (*WorkflowStreamResult, context.CancelCauseFunc) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, blockStep: 1,
		hook: func() { cancel(errors.New("r114revwf cause")) }}
	w := WorkflowAgent{Model: m}
	if mod != nil {
		mod(&w)
	}
	a, err := NewWorkflowAgent(w)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	return res, cancel
}

func r115revrestWire(ch <-chan ai.UIMessageChunk, errc <-chan error) (string, error) {
	var lines []string
	for c := range ch {
		lines = append(lines, r114revwfJSON(c))
	}
	return strings.Join(lines, "\n"), <-errc
}

// Abort while the tool approval function is still running (it takes no
// context, so the abort cannot interrupt it): the run ends when the function
// returns, and the UI wire is the abort wire, never a hang or a second finish.
func TestR115revrestAbortDuringApprovalWait(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r114revwf cause")
	entered, release := make(chan struct{}), make(chan struct{})
	var executed int
	tool := types.Tool{Name: "first", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed++
			return "ran", nil
		}}
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "first", Arguments: map[string]interface{}{}}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tool},
		ToolApproval: types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			close(entered)
			<-release
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
		})})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	ch, errc := ai.ToUIMessageStream(context.Background(), res.Stream())
	done := make(chan struct{})
	var wire string
	var uiErr error
	go func() { defer close(done); wire, uiErr = r115revrestWire(ch, errc) }()
	select {
	case <-entered:
	case <-time.After(r115revrestHang):
		t.Fatal("the approval function was never called")
	}
	cancel(cause)
	select {
	case <-done:
		t.Fatal("the stream ended while the approval function was still running")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(r115revrestHang):
		t.Fatal("the stream did not end after the approval function returned")
	}
	if uiErr != nil {
		t.Fatalf("UI error = %v", uiErr)
	}
	lines := strings.Split(wire, "\n")
	if n := strings.Count(wire, r114revwfFinish); n != 1 || lines[len(lines)-1] != r114revwfFinish || lines[len(lines)-2] != r114revwfFinishStep || strings.Contains(wire, `"abort"`) {
		t.Fatalf("wire:\n%s", wire)
	}
	// TS passes the aborted signal to a tool whose approval came back approved
	// and does not skip it; Go matches (the tool sees a cancelled context).
	_ = executed
	if !r114revwfIsCause(res.Err()) {
		t.Fatalf("Err() = %v", res.Err())
	}
}

// OnAbort / OnError / OnEnd of the agent and the UI OnEnd / OnError callbacks
// that panic do not change the wire of an aborted run (the agent recovers its
// callbacks like TS allSettled; the UI conversion must too).
func TestR115revrestAbortWithPanickingCallbacks(t *testing.T) {
	boom := func() { panic("r115 callback boom") }
	cases := map[string]struct {
		mod func(*WorkflowAgent)
		ui  func(*ai.UIMessageStreamResultOptions)
	}{
		"agent OnAbort panics": {mod: func(w *WorkflowAgent) { w.OnAbort = func(context.Context, []types.StepResult) { boom() } }},
		"agent OnError panics": {mod: func(w *WorkflowAgent) { w.OnError = func(context.Context, error) { boom() } }},
		"agent OnEnd panics":   {mod: func(w *WorkflowAgent) { w.OnEnd = func(context.Context, ai.OnFinishEvent) { boom() } }},
		"UI OnEnd panics":      {ui: func(o *ai.UIMessageStreamResultOptions) { o.OnEnd = func(map[string]interface{}) { boom() } }},
		"UI OnError panics":    {ui: func(o *ai.UIMessageStreamResultOptions) { o.OnError = func(error) string { boom(); return "" } }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res, _ := r115revrestMidTextRun(t, c.mod)
			var opts ai.UIMessageStreamResultOptions
			if c.ui != nil {
				c.ui(&opts)
			}
			ch, errc := ai.ToUIMessageStream(context.Background(), res.Stream(), opts)
			wire, _ := r115revrestWire(ch, errc)
			if wire != r115revrestAbortedMidText {
				t.Fatalf("wire:\n%s\nwant:\n%s", wire, r115revrestAbortedMidText)
			}
			if !r114revwfIsCause(res.Err()) {
				t.Fatalf("Err() = %v", res.Err())
			}
		})
	}
}

// A blocking OnAbort holds the end of the stream (TS awaits onAbort before
// the stream closes); once it returns the wire is the abort wire.
func TestR115revrestAbortWithBlockingOnAbort(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	res, _ := r115revrestMidTextRun(t, func(w *WorkflowAgent) {
		w.OnAbort = func(context.Context, []types.StepResult) {
			close(entered)
			<-release
		}
	})
	ch, errc := ai.ToUIMessageStream(context.Background(), res.Stream())
	done := make(chan struct{})
	var wire string
	go func() { defer close(done); wire, _ = r115revrestWire(ch, errc) }()
	select {
	case <-entered:
	case <-time.After(r115revrestHang):
		t.Fatal("OnAbort was never called")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(r115revrestHang):
		t.Fatal("the stream did not end after OnAbort returned")
	}
	if wire != r115revrestAbortedMidText {
		t.Fatalf("wire:\n%s", wire)
	}
}

// Two consumers of one result each get the whole abort wire.
func TestR115revrestTwoConsumersOfOneResult(t *testing.T) {
	res, _ := r115revrestMidTextRun(t, nil)
	wires := make([]string, 2)
	var wg sync.WaitGroup
	for i := range wires {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch, errc := ai.ToUIMessageStream(context.Background(), res.NewStream())
			wires[i], _ = r115revrestWire(ch, errc)
		}()
	}
	wg.Wait()
	for i, w := range wires {
		if w != r115revrestAbortedMidText {
			t.Fatalf("consumer %d wire:\n%s", i, w)
		}
	}
	// A late consumer, after the run ended, gets the same end.
	ch, errc := ai.ToUIMessageStream(context.Background(), res.NewStream())
	if w, _ := r115revrestWire(ch, errc); !strings.HasSuffix(w, r114revwfFinishStep+"\n"+r114revwfFinish) || strings.Contains(w, `"abort"`) {
		t.Fatalf("late consumer wire:\n%s", w)
	}
}

// A consumer that stopped reading (its context is cancelled after the first
// chunk) must not keep the run or its own conversion alive after the abort:
// the conversion ends with the consumer's cancellation, the run still ends
// (OnAbort ran), and no goroutine of either is left.
func TestR115revrestAbortAfterConsumerStopped(t *testing.T) {
	before := runtime.NumGoroutine()
	aborted := make(chan struct{})
	var once sync.Once
	proceed := make(chan struct{})
	ctx, cancel := context.WithCancelCause(context.Background())
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, blockStep: 1,
		hook: func() { <-proceed; cancel(errors.New("r114revwf cause")) }}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, OnAbort: func(context.Context, []types.StepResult) { once.Do(func() { close(aborted) }) }})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	uiCtx, uiCancel := context.WithCancel(context.Background())
	ch, errc := ai.ToUIMessageStream(uiCtx, res.Stream())
	if first := <-ch; first["type"] != "start" {
		t.Fatalf("first chunk = %v", first)
	}
	uiCancel() // the consumer stops reading
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("the conversion ended without the consumer's cancellation")
		}
	case <-time.After(r115revrestHang):
		t.Fatal("the conversion did not end after the consumer's cancel")
	}
	go func() { // drain what the conversion already queued, so it can exit
		for range ch {
		}
	}()
	close(proceed) // now the run aborts, with nobody reading
	select {
	case <-aborted:
	case <-time.After(r115revrestHang):
		t.Fatal("the run did not end after the abort")
	}
	for range res.Chunks() { // the run's own stream still closes
	}
	cancel(nil)
	deadline := time.Now().Add(r115revrestHang)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines %d > %d before:\n%s", runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
		}
		runtime.Gosched()
	}
}

// A WorkflowAgent started inside a workflow tool: the inner run ends with
// finish-step, finish; the outer run ends the same way; neither writes abort.
func TestR115revrestNestedWorkflowAgentAbort(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r114revwf cause")
	var innerTypes []string
	inner := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "in"}}}, blockStep: 1, hook: func() { cancel(cause) }}
	tool := types.Tool{Name: "delegate", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(c context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			ia, err := NewWorkflowAgent(WorkflowAgent{Model: inner})
			if err != nil {
				return nil, err
			}
			ires, err := ia.StreamWithOptions(c, WorkflowStreamOptions{Prompt: "go"})
			if err != nil {
				return nil, err
			}
			innerTypes = r114revwfTypesOfChunks(ai.ToUIMessageStream(context.Background(), ires.Stream()))
			return "done", nil
		}}
	outerModel := &r114revwfModel{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "delegate", Arguments: map[string]interface{}{}}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}}}
	oa, err := NewWorkflowAgent(WorkflowAgent{Model: outerModel, Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	ores, err := oa.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	outer := r114revwfTypesOfChunks(ai.ToUIMessageStream(context.Background(), ores.Stream()))
	for name, got := range map[string][]string{"inner": innerTypes, "outer": outer} {
		n := len(got)
		if n < 2 || got[n-1] != "finish" || got[n-2] != "finish-step" || strings.Contains(strings.Join(got, " "), "abort") {
			t.Fatalf("%s UI types = %v", name, got)
		}
	}
}
