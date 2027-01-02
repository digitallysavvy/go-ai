package ai

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/telemetry/tracing-channel.test.ts (restricts runtime
// context on every tracing channel message): rerank messages, also for empty
// documents, carry only the IncludeRuntimeContext keys; callbacks keep the
// full context.
func TestRerankDiagnosticMessagesCarryAllowListedRuntimeContext(t *testing.T) {
	t.Parallel()
	for _, docs := range [][]string{{"sunny day at the beach"}, {}} {
		t.Run(fmt.Sprintf("docs=%d", len(docs)), func(t *testing.T) {
			t.Parallel()
			rec := newDiagContextRecorder(t)
			full := rec.runtimeContext()
			var start RerankOnStartEvent
			var end RerankOnFinishEvent
			_, err := Rerank(context.Background(), RerankOptions{
				Model:          &testutil.MockRerankingModel{},
				Documents:      docs,
				Query:          "weather",
				RuntimeContext: full,
				Telemetry:      rec.settings(),
				OnStart:        func(e RerankOnStartEvent) { start = e },
				OnEnd:          func(e RerankOnFinishEvent) { end = e },
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(start.RuntimeContext, full) || !reflect.DeepEqual(end.RuntimeContext, full) {
				t.Fatalf("callbacks must keep the full runtime context: %v / %v", start.RuntimeContext, end.RuntimeContext)
			}
			rec.check(t, telemetry.DiagnosticEventOnRerankStart, telemetry.DiagnosticEventOnRerankEnd)
		})
	}
}
