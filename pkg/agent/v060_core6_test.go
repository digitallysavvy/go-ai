package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// v060c6AgentExecutor records ExecuteLanguageModelCall calls and checks the
// result it is shown.
type v060c6AgentExecutor struct {
	telemetry.NoopTelemetryIntegration
	mu      sync.Mutex
	callIDs []string
	results []*types.GenerateResult
	version string
}

func (x *v060c6AgentExecutor) ExecuteLanguageModelCall(ctx context.Context, e telemetry.LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	res, err := execute(ctx)
	r, _ := res.(*types.GenerateResult)
	x.mu.Lock()
	x.callIDs = append(x.callIDs, e.CallID)
	x.results = append(x.results, r)
	x.version = e.AIVersion
	x.mu.Unlock()
	return res, err
}

// The tool loop agent runs every step's model call inside the telemetry
// executors (TS ToolLoopAgent runs generateText, whose doGenerate runs in
// executeLanguageModelCall), one call per step, with the step's start event.
func TestV060Core6AgentExecuteLanguageModelCall(t *testing.T) {
	x := &v060c6AgentExecutor{}
	a := NewToolLoopAgent(AgentConfig{
		Model:     &mockLanguageModel{responses: []types.GenerateResult{r49ToolCallStep("c1"), {Text: "done", FinishReason: types.FinishReasonStop}}},
		Tools:     []types.Tool{r49LookupTool},
		Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{x}},
		MaxSteps:  5,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
	defer cancel()
	res, err := a.GenerateAgent(ctx, AgentGenerateOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "done" {
		t.Fatalf("text = %q, want done", res.Text)
	}
	if len(x.callIDs) != 2 || x.callIDs[0] == "" || x.callIDs[0] != x.callIDs[1] || x.version != sdkversion.Version {
		t.Fatalf("calls = %v, version %q; want two calls of one call id and %q", x.callIDs, x.version, sdkversion.Version)
	}
	if x.results[1] == nil || x.results[1].Text != "done" {
		t.Fatalf("executor saw %+v, want the model's result", x.results[1])
	}
}
