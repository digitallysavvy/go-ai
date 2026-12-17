package harness

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Object calls (GenerateObject / StreamObject) send the reporters the object
// step events, not step events: the reporters show the object step as they
// showed its step before.
func TestCore8ReportersHandleObjectSteps(t *testing.T) {
	ctx := context.Background()
	t.Run("trace tree", func(t *testing.T) {
		var out strings.Builder
		r := NewTraceTreeReporter(TraceTreeReporterOptions{Write: func(s string) { out.WriteString(s) }})
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "c", OperationType: "ai.generateObject", ModelID: "m"})
		r.OnObjectStepStart(ctx, telemetry.ObjectStepStartEvent{CallID: "c", OperationType: "ai.generateObject"})
		r.OnObjectStepEnd(ctx, telemetry.ObjectStepEndEvent{CallID: "c", OperationType: "ai.generateObject"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "c"})
		lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
		if len(lines) != 3 || !strings.HasPrefix(lines[1], "- ai.generateObject m ") ||
			!strings.HasPrefix(lines[2], "  - step 1 ") || !strings.HasSuffix(lines[2], "ms") {
			t.Fatalf("tree = %q", out.String())
		}
	})
	t.Run("file", func(t *testing.T) {
		r, dir := newTestReporter(t, false)
		start := reporterStart("c")
		start.Settings = reporterSettings()
		r.OnStart(ctx, start)
		r.OnObjectStepStart(ctx, telemetry.ObjectStepStartEvent{CallID: "c", Settings: reporterSettings()})
		r.OnObjectStepEnd(ctx, telemetry.ObjectStepEndEvent{CallID: "c", Settings: reporterSettings(), ObjectText: `{"a":1}`, Reasoning: "kept out"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "c", Settings: reporterSettings()})
		lines := readEventLines(t, dir)
		if got := kinds(lines); !reflect.DeepEqual(got, []string{"turn-start", "step-start", "step-finish", "turn-finish"}) {
			t.Fatalf("kinds = %v", got)
		}
		output, _ := lines[2]["output"].([]any)
		if len(output) != 1 {
			t.Fatalf("step-finish output = %v, want the object text only", lines[2]["output"])
		}
		if part, _ := output[0].(map[string]any); part["type"] != "text" || part["text"] != `{"a":1}` {
			t.Fatalf("step-finish output = %v", output)
		}
	})
}
