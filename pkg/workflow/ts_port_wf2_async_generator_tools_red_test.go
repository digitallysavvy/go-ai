//go:build tsportred

package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/workflow/src/workflow-agent-async-generator-tools.test.ts :: WorkflowAgent async generator tools > writes one tool result chunk with the last yielded value to the writable
//
// Red: Go writes every preliminary tool result of a generator tool to the
// Writable (two Preliminary parts, then the final one); TS WorkflowAgent
// writes only the final tool-result chunk. Fix: workflow_stream_writer.go
// workflowStreamWriter.part should skip a ChunkTypeToolResult whose
// ToolResult.Preliminary is true (the run's own public stream keeps them).
func TestTSPortWf2GeneratorWritesOneToolResultChunk(t *testing.T) {
	w := &tsp9bWritable{}
	wf2MustRun(t, WorkflowAgent{Model: portcarrywfWeatherSteps(), Tools: []types.Tool{wf2GenTool(wf2LastYield)}}, WorkflowStreamOptions{Prompt: "What is the weather in London?", Writable: w})
	w.mu.Lock()
	defer w.mu.Unlock()
	var results []ModelCallStreamPart
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeToolResult {
			results = append(results, p)
		}
	}
	if len(results) != 1 {
		for _, r := range results {
			t.Logf("part: %+v", *r.ToolResult)
		}
		t.Fatalf("tool-result parts = %d, want 1", len(results))
	}
	r := results[0].ToolResult
	if r == nil || r.ToolCallID != "weather-call" || r.ToolName != "weather" || !reflect.DeepEqual(r.Input, map[string]interface{}{"city": "London"}) || !reflect.DeepEqual(r.Result, map[string]interface{}{"temperature": 18}) {
		t.Fatalf("tool-result part = %+v, want weather-call / weather, input {city: London}, output {temperature: 18}", r)
	}
}
