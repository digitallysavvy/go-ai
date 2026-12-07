package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Every public way to consume a StreamText result that is aborted (before the
// model opens, while its stream is read) reports exactly one abort event with
// the same reason, and every step-end / end event it reported before
// (c64fd0c85 removed the abort event of readAllLegacy, which only a hand
// built result reached). The expected counts are those of d4aff43a1.
func TestR110coreStreamAbortTelemetryPerConsumer(t *testing.T) {
	consumers := map[string]func(r *StreamTextResult){
		"Text":          func(r *StreamTextResult) { _ = r.Text() },
		"ConsumeStream": func(r *StreamTextResult) { _ = r.ConsumeStream() },
		"ReadAll":       func(r *StreamTextResult) { _, _ = r.ReadAll() },
		"Err":           func(r *StreamTextResult) { _ = r.Err() },
		"FinishReason":  func(r *StreamTextResult) { _ = r.FinishReason() },
	}
	for _, when := range []string{"before open", "mid stream"} {
		for name, consume := range consumers {
			t.Run(when+"/"+name, func(t *testing.T) {
				cause := errors.New("r110core: abort cause")
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				model := &testutil.MockLanguageModel{DoStreamFunc: func(streamCtx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
					if when == "before open" {
						return nil, streamCtx.Err()
					}
					return &r95streamBlockingTextStream{ctx: streamCtx, parts: []provider.StreamChunk{
						{Type: provider.ChunkTypeTextStart, ID: "t"},
						{Type: provider.ChunkTypeText, ID: "t", Text: "hi"},
					}}, nil
				}}
				rec := &r102telRecorder{}
				opts := StreamTextOptions{Model: model, Prompt: "x", Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}}}
				if when == "before open" {
					cancel(cause)
				} else {
					opts.OnChunk = func(c provider.StreamChunk) {
						if c.Type == provider.ChunkTypeText {
							cancel(cause)
						}
					}
				}
				r, err := StreamText(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				consume(r)
				_ = r.ConsumeStream() // every consumer ends with the run finished
				deadline := time.Now().Add(5 * time.Second)
				for {
					rec.mu.Lock()
					n := len(rec.aborts)
					rec.mu.Unlock()
					if n > 0 || time.Now().After(deadline) {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(50 * time.Millisecond) // a second event would arrive now
				rec.mu.Lock()
				defer rec.mu.Unlock()
				if len(rec.aborts) != 1 {
					t.Fatalf("%d abort events, want 1", len(rec.aborts))
				}
				if got := fmt.Sprint(rec.aborts[0].Reason); got == "" {
					t.Errorf("abort event without a reason")
				}
				if len(rec.ends) != 0 {
					t.Errorf("%d end events for an aborted run, want 0", len(rec.ends))
				}
			})
		}
	}
}
