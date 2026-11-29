package agent

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r100integSourcesIntegration struct {
	*r72agentIntegration
	mu      sync.Mutex
	sources []types.SourceContent
	ends    int
}

func (i *r100integSourcesIntegration) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.ends++
	i.sources = e.Sources
}

// TS onEndEvent.sources is `steps.flatMap(step => step.sources)`: the loop's
// root end event carries the sources of every step, in order.
func TestR100integLoopEndEventCarriesSourcesOfEveryStep(t *testing.T) {
	s1 := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://a.test/"}
	s2 := types.SourceContent{SourceType: "url", ID: "s2", URL: "https://b.test/"}
	call := types.ToolCall{ID: "call-1", ToolName: "t", Arguments: map[string]interface{}{"value": "x"}}
	var mu sync.Mutex
	calls := 0
	model := &testutil.MockLanguageModel{ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{s1,
					types.ToolCallContent{ToolCallID: call.ID, ToolName: call.ToolName, Input: `{"value":"x"}`}}, FinishReason: types.FinishReasonToolCalls}, nil
			}
			return &types.GenerateResult{Text: "done", Content: []types.ContentPart{s2, types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop}, nil
		}}
	integ := &r100integSourcesIntegration{r72agentIntegration: &r72agentIntegration{rec: &r72agentRecorder{}}}
	a := NewToolLoopAgent(AgentConfig{
		Model:     model,
		Tools:     []types.Tool{r72agentTool()},
		Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
	})
	if _, err := a.Execute(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if want := []types.SourceContent{s1, s2}; integ.ends != 1 || !reflect.DeepEqual(integ.sources, want) {
		t.Fatalf("end events %d, sources = %+v, want %+v", integ.ends, integ.sources, want)
	}
}
