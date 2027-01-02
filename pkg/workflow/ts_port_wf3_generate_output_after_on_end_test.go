package workflow

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Fixed before this merge: was red: TS WorkflowAgent.generate runs onEnd first and parses the
// output afterwards (the result's output getter). Go parses the output
// (pkg/ai/generate.go:2427) before the end callback fires.
//
// TS spies on a custom Output spec's parseCompleteOutput; Go's Output
// implementations are internal to pkg/ai, so the parse is observed through the
// validator of an object output (input text {"value":1}, not the empty text of
// the TS case; the empty-stop half is TestTSPortWf3GenerateEmptyStopOutputIsEmptyString).

// Second port of the TS case packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > parses empty stop output and runs onEnd before parsing
// (its directive is on TestTSPortCore11_WorkflowAgentGenerateOnEndBeforeParse, ts_port_core11_generate_onend_test.go).
func TestTSPortWf3GenerateEmptyStopOutputParsesAfterOnEnd(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(e string) { mu.Lock(); events = append(events, e); mu.Unlock() }
	out := ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: wf3NewValueSchema(func() { add("parse") })})
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(wf3Resp(types.FinishReasonStop, types.TextContent{Text: `{"value":1}`})), Output: out,
		OnEnd: func(context.Context, ai.OnFinishEvent) { add("end") }}, WorkflowGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Output, map[string]interface{}{"value": 1.0}) {
		t.Fatalf("output = %#v, want {value: 1}", res.Output)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, []string{"end", "parse"}) {
		t.Fatalf("events = %v, want [end parse]", events)
	}
}
