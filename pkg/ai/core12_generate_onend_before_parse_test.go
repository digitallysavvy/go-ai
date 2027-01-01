package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core12OrderOutput records each complete parse of the wrapped output.
type core12OrderOutput struct {
	outputProcessor
	record func(string)
	err    error
}

func (o core12OrderOutput) parseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) (interface{}, error) {
	o.record("parse")
	if o.err != nil {
		return nil, o.err
	}
	return o.outputProcessor.parseCompleteOutput(ctx, opts)
}

// core12OrderTelemetry records the telemetry end and error events.
type core12OrderTelemetry struct {
	telemetry.NoopTelemetryIntegration
	record func(string)
}

func (c core12OrderTelemetry) OnEnd(context.Context, telemetry.TelemetryFinishEvent) {
	c.record("telemetry end")
}

func (c core12OrderTelemetry) OnError(context.Context, telemetry.TelemetryErrorEvent) {
	c.record("telemetry error")
}

// TS generate-text.ts notifies [onEnd, telemetry.onEnd] first and parses the
// output afterwards, so the end event has no parsed output; a parse failure
// then reaches telemetry onError and is thrown.
func TestCore12GenerateTextOnEndBeforeOutputParse(t *testing.T) {
	parseErr := errors.New("parse failed")
	for _, tc := range []struct {
		name    string
		err     error
		want    []string
		wantOut interface{}
	}{
		{"parsed", nil, []string{"onEnd", "onEndEvent", "telemetry end", "parse"}, "hello"},
		{"parse error", parseErr, []string{"onEnd", "onEndEvent", "telemetry end", "parse", "telemetry error"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var events []string
			record := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{Text: "hello", FinishReason: types.FinishReasonStop}, nil
			}}
			var legacyOutput, eventOutput interface{} = "unset", "unset"
			res, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: model, Prompt: "hi",
				Output: core12OrderOutput{outputProcessor: &textOutput{}, record: record, err: tc.err},
				OnEnd: func(_ context.Context, r *GenerateTextResult, _ interface{}) {
					record("onEnd")
					legacyOutput = r.Output
				},
				OnEndEvent: func(_ context.Context, e OnFinishEvent) {
					record("onEndEvent")
					eventOutput = e.Output
				},
				Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{core12OrderTelemetry{record: record}}},
			})
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(events, tc.want) {
				t.Errorf("events %v, want %v", events, tc.want)
			}
			if legacyOutput != nil || eventOutput != nil {
				t.Errorf("end callbacks saw output %#v / %#v, want none (TS onEnd runs before the parse)", legacyOutput, eventOutput)
			}
			if tc.err != nil {
				if !errors.Is(err, parseErr) || res != nil {
					t.Fatalf("result %v, err %v; want the parse error", res, err)
				}
				return
			}
			if err != nil || res.Output != tc.wantOut {
				t.Fatalf("output %#v, err %v; want %#v", res.Output, err, tc.wantOut)
			}
		})
	}
}
