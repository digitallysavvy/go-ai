package ai

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexTelemetryStreamMeters struct {
	noop.MeterProvider
	mu     sync.Mutex
	points map[string][]float64
}

func (m *codexTelemetryStreamMeters) Meter(string, ...metric.MeterOption) metric.Meter {
	return codexTelemetryStreamMeter{meters: m}
}

type codexTelemetryStreamMeter struct {
	noop.Meter
	meters *codexTelemetryStreamMeters
}

func (m codexTelemetryStreamMeter) Float64Histogram(name string, options ...metric.Float64HistogramOption) (metric.Float64Histogram, error) {
	if name != telemetry.InferenceDurationMetricName {
		return noop.Meter{}.Float64Histogram(name, options...)
	}
	return codexTelemetryStreamHistogram{meters: m.meters}, nil
}

type codexTelemetryStreamHistogram struct {
	noop.Float64Histogram
	meters *codexTelemetryStreamMeters
}

func (h codexTelemetryStreamHistogram) Record(_ context.Context, value float64, options ...metric.RecordOption) {
	cfg := metric.NewRecordConfig(options)
	attrs := cfg.Attributes()
	errorType, _ := attrs.Value("error.type")
	h.meters.mu.Lock()
	defer h.meters.mu.Unlock()
	key := errorType.AsString()
	h.meters.points[key] = append(h.meters.points[key], value)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > stream errors > records failed stream attempts when streamRetries is %i
func TestTSPortCodexTelemetryRecordsStreamAttempts(t *testing.T) {
	for _, retries := range []int{0, 1} {
		t.Run(strconv.Itoa(retries), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				meters := &codexTelemetryStreamMeters{points: map[string][]float64{}}
				integration := telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{MeterProvider: meters})
				attempts := 0
				model := &testutil.MockLanguageModel{
					ProviderName: "openai.chat", ModelName: "test-model",
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
						attempts++
						if attempts == 1 {
							time.Sleep(500 * time.Millisecond)
							return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeError, Err: errors.New("provider failed")}}), nil
						}
						time.Sleep(750 * time.Millisecond)
						in, out, zero := int64(2), int64(1), int64(0)
						usage := types.Usage{
							InputTokens: &in, OutputTokens: &out,
							InputDetails:  &types.InputTokenDetails{NoCacheTokens: &in, CacheReadTokens: &zero, CacheWriteTokens: &zero},
							OutputDetails: &types.OutputTokenDetails{TextTokens: &out, ReasoningTokens: &zero},
						}
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeTextStart, ID: "0"},
							{Type: provider.ChunkTypeText, ID: "0", Text: "recovered"},
							{Type: provider.ChunkTypeTextEnd, ID: "0"},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: &usage},
						}), nil
					},
				}
				maxRetries := 0
				waits := &r112retryWaits{}
				result, err := StreamText(t.Context(), StreamTextOptions{
					Model: model, Prompt: "hello", MaxRetries: &maxRetries, StreamRetries: &retries,
					OnError:   func(context.Context, error) {},
					Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integration}},
					Internal:  &InternalOptions{retryWait: waits.wait},
				})
				if err != nil {
					t.Fatal(err)
				}
				_ = result.ConsumeStream()
				synctest.Wait()
				if attempts != retries+1 {
					t.Errorf("model calls = %d, want %d", attempts, retries+1)
				}
				if retries == 1 && result.Text() != "recovered" {
					t.Errorf("text = %q, want recovered", result.Text())
				}
				want := map[string][]float64{"_OTHER": {0.5}}
				if retries == 1 {
					want[""] = []float64{0.75}
				}
				meters.mu.Lock()
				defer meters.mu.Unlock()
				if !maps.EqualFunc(meters.points, want, func(got, want []float64) bool { return len(got) == 1 && got[0] == want[0] }) {
					t.Errorf("inference duration points by error type = %v, want %v", meters.points, want)
				}
			})
		})
	}
}
