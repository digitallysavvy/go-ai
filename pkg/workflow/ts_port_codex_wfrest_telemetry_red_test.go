//go:build tsportred

package workflow

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TS attaches a custom redactor to the args. Go has no equivalent annotation.
// TS: packages/workflow/src/workflow-agent-telemetry.integration.test.ts :: WorkflowAgent telemetry with global integrations > %s: redacts provider tools after the durable model-step boundary
func TestTSPortWfRestProviderTool(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			telemetry.RegisterTelemetryIntegration(telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("wf")}))
			t.Cleanup(telemetry.ClearTelemetryIntegrations)
			model := wf2TextModel("done")
			model.ModelName, model.ProviderName = "workflow-test-model", "workflow-test"
			tool := types.Tool{Name: "remote", Type: types.ToolTypeProviderDefined, ProviderID: "test.remote", ProviderExecuted: true, ProviderArgs: map[string]any{"credential": wfRestFakeSecret("workflow-", "test-secret"), "region": "test"}, Parameters: tsp9bObjectSchema(map[string]any{})}
			cfg := WorkflowAgent{Model: model, Tools: []types.Tool{tool}}
			if mode == "generate" {
				res, err := wf3Gen(t, cfg, WorkflowGenerateOptions{Prompt: "hello"})
				if err != nil {
					t.Fatal(err)
				}
				if res.Text != "done" {
					t.Fatalf("text=%q", res.Text)
				}
			} else {
				wfRestLast(t, wf2MustRun(t, cfg, WorkflowStreamOptions{Prompt: "hello"}), 1, "done")
			}
			var defs []string
			for _, span := range rec.Ended() {
				if span.Name() == "chat workflow-test-model" {
					v, _ := r76carryAttr(span, "gen_ai.tool.definitions")
					defs = append(defs, v)
				}
			}
			if len(defs) != 1 {
				t.Fatalf("chat span count=%d", len(defs))
			}
			var got []map[string]any
			if err := json.Unmarshal([]byte(defs[0]), &got); err != nil {
				t.Fatal(err)
			}
			want := []map[string]any{{"type": "provider", "id": "test.remote", "name": "remote", "args": map[string]any{"credential": "[redacted]", "region": "test"}}}
			if !reflect.DeepEqual(got, want) {
				t.Error("expected one remote definition with redacted credential and region test")
			}
		})
	}
}
