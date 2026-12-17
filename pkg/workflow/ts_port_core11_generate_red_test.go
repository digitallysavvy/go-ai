//go:build tsportred

package workflow

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsp11HookOutput wraps an Output and reports each complete parse.
type tsp11HookOutput struct {
	ai.Output[string, string]
	onParse func()
}

func (o *tsp11HookOutput) ParseCompleteOutput(ctx context.Context, opts ai.ParseCompleteOutputOptions) (string, error) {
	o.onParse()
	return o.Output.ParseCompleteOutput(ctx, opts)
}

// Finding: Go parses a successful output before it fires onEnd (the end event
// carries the output); TS fires onEnd first and parses afterwards. A parse
// failure already runs after onEnd in Go (TestWorkflowGenerateRunsOnEndBeforeOutputParseFailure).
// Fix site: pkg/agent/toolloop.go, the parse block just above emitFinishEvent.
func TestTSPortCore11_WorkflowAgentGenerateOnEndBeforeParse(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent-generate.test.ts :: WorkflowAgent.generate > parses empty stop output and runs onEnd before parsing
	{
		var events []string
		out := &tsp11HookOutput{Output: ai.TextOutput(), onParse: func() { events = append(events, "parse") }}
		res, err := tsp11Generate(t, &tsp11GenModel{wfScriptModel: wfScriptModel{responses: []types.GenerateResult{tsp11Resp(types.FinishReasonStop)}}},
			WorkflowAgent{Output: out, OnEnd: func(context.Context, ai.OnFinishEvent) { events = append(events, "end") }}, WorkflowGenerateOptions{})
		if err != nil || res.Output != "" || !reflect.DeepEqual(events, []string{"end", "parse"}) {
			t.Fatalf("output %#v, events %v, err %v", res.Output, events, err)
		}
	}
}
