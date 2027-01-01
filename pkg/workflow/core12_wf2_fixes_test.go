package workflow

import (
	"context"
	"iter"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A tool without an input schema serializes to TS asSchema(undefined), with
// and without a typed-nil schema value.
func TestCore12SerializeToolWithoutInputSchemaIsEmptyObject(t *testing.T) {
	want := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
	defs, err := SerializeToolSet([]types.Tool{{Name: "noInput", Description: "No input"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := defs["noInput"].InputSchema; !reflect.DeepEqual(got, want) {
		t.Fatalf("inputSchema = %#v, want %#v", got, want)
	}
	// Differential: a tool with a schema keeps it unchanged.
	withSchema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}}}
	defs, err = SerializeToolSet([]types.Tool{{Name: "q", Parameters: withSchema}})
	if err != nil {
		t.Fatal(err)
	}
	if got := defs["q"].InputSchema; !reflect.DeepEqual(got, withSchema) {
		t.Fatalf("inputSchema = %#v, want %#v", got, withSchema)
	}
}

// A generator tool's preliminary results are not written to the Writable;
// only its final result is (TS WorkflowAgent).
func TestCore12WritableGetsOnlyFinalGeneratorResult(t *testing.T) {
	tool := portcarrywfWeatherTool(nil)
	tool.Execute = types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		return func(yield func(interface{}, error) bool) {
			_ = yield(map[string]interface{}{"status": "loading"}, nil) && yield(map[string]interface{}{"temperature": 18}, nil)
		}
	})
	a, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfWeatherSteps(), Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	w := &tsp9bWritable{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "What is the weather in London?", Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var results []*types.ToolResult
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeToolResult {
			results = append(results, p.ToolResult)
		}
	}
	if len(results) != 1 || results[0] == nil || results[0].Preliminary || !reflect.DeepEqual(results[0].Result, map[string]interface{}{"temperature": 18}) {
		t.Fatalf("written tool results = %+v, want only the final one", results)
	}
}
