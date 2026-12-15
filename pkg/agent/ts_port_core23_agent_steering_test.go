package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/agent/tool-loop-agent-steering.test.ts :: ToolLoopAgent experimental_steering > should not pass the steering object to prepareCall
func TestTSPortCore23SteeringNotPassedToPrepareCall(t *testing.T) {
	// TS: the first prepareCall argument has no `experimental_steering` property. Go: prepareCall
	// receives a PrepareCallConfig (no Steering field, checked by reflection) and the run still
	// delivers the steering message the caller gave in the call options.
	for i := 0; i < reflect.TypeOf(PrepareCallConfig{}).NumField(); i++ {
		if name := reflect.TypeOf(PrepareCallConfig{}).Field(i).Name; strings.Contains(strings.ToLower(name), "steer") {
			t.Fatalf("PrepareCallConfig has steering field %s", name)
		}
	}
	steering := ai.NewSteering()
	h := steering.Steer("later")
	prepared := 0
	model := &functionalAgentLanguageModel{doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop}, nil
	}}
	a := NewToolLoopAgent(AgentConfig{Model: model, PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		prepared++
		return c
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := a.Generate(ctx, AgentGenerateOptions{Prompt: "hello", ExperimentalSteering: steering}); err != nil {
		t.Fatal(err)
	}
	if prepared == 0 {
		t.Fatal("prepareCall was not called")
	}
	if o, err := h.Wait(ctx); err != nil || !o.Delivered {
		t.Fatalf("outcome = %+v err = %v", o, err)
	}
}
