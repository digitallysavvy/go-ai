package telemetry_test

import (
	"context"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// A StreamText call whose context is cancelled before its stream is read is
// an abort: TS start() sees abortSignal.aborted, pull() runs abort() and
// notifies onAbort, whose span end sets no status. No span may end with an
// error status, and onAbort runs once.
func TestCore12StreamTextCancelledBeforeReadEndsSpansWithoutStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(t *testing.T) (*tracetest.SpanRecorder, *telemetry.Options)
	}{
		{"OpenTelemetry", h3Run},
		{"LegacyOpenTelemetry", func(t *testing.T) (*tracetest.SpanRecorder, *telemetry.Options) {
			return l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, tel := tc.run(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "Hello"}, {Type: provider.ChunkTypeFinish}}), nil
				}}
			var aborts atomic.Int32
			res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel,
				OnError:      func(context.Context, error) {},
				OnAbortEvent: func(context.Context, ai.GenerateTextAbortEvent) { aborts.Add(1) }})
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			_ = res.ConsumeStream()
			if n := aborts.Load(); n != 1 {
				t.Errorf("onAbort ran %d times, want 1", n)
			}
			rows := h3Rows(rec)
			if len(rows) == 0 {
				t.Fatal("no spans recorded")
			}
			for _, r := range rows {
				if !r.Ended || r.Status != codes.Unset {
					t.Errorf("span %+v: want ended with no status (TS onAbort sets none); all %+v", r, rows)
				}
			}
		})
	}
}
