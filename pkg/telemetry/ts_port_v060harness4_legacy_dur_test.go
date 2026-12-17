package telemetry_test

import (
	"context"
	"io"
	"math"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// l4Meters records the points written to a histogram.
type l4Meters struct {
	noop.MeterProvider
	mu     sync.Mutex
	points []float64
}

func (p *l4Meters) Meter(string, ...metric.MeterOption) metric.Meter { return &l4Meter{p: p} }

func (p *l4Meters) recorded() []float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]float64(nil), p.points...)
}

type l4Meter struct {
	noop.Meter
	p *l4Meters
}

func (m *l4Meter) Float64Histogram(string, ...metric.Float64HistogramOption) (metric.Float64Histogram, error) {
	return &l4Histogram{p: m.p}, nil
}

type l4Histogram struct {
	noop.Float64Histogram
	p *l4Meters
}

func (h *l4Histogram) Record(_ context.Context, v float64, _ ...metric.RecordOption) {
	h.p.mu.Lock()
	h.p.points = append(h.p.points, v)
	h.p.mu.Unlock()
}

// l4TimedStream is the TS stream of the duration test: the first chunks arrive
// 200 ms after the call starts, the rest 1400 ms later, once the test has seen
// that nothing was recorded yet. The clock is the synctest bubble's.
type l4TimedStream struct {
	step   int
	before func()
}

func (s *l4TimedStream) Next() (*provider.StreamChunk, error) {
	s.step++
	u := l4Usage()
	switch s.step {
	case 1:
		time.Sleep(200 * time.Millisecond)
		return &provider.StreamChunk{Type: provider.ChunkTypeText, ID: "0", Text: "hello"}, nil
	case 2:
		s.before()
		time.Sleep(1400 * time.Millisecond)
		return &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u}, nil
	}
	return nil, io.EOF
}
func (s *l4TimedStream) Read([]byte) (int, error) { return 0, io.EOF }
func (s *l4TimedStream) Close() error             { return nil }
func (s *l4TimedStream) Err() error               { return nil }

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > inference duration metrics > records the full streamed response duration once
func TestTSPortH4InferenceDurationStreamedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		meters := &l4Meters{}
		rec, tel := l4Run(t, nil)
		tel.IsEnabled = telemetry.Bool(true)
		_ = rec
		tel.Integrations = []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{MeterProvider: meters})}
		var early []float64
		model := l3Model()
		model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return &l4TimedStream{before: func() { early = meters.recorded() }}, nil
		}
		l4Consume(t, ai.StreamTextOptions{Model: model, Prompt: "hello", Telemetry: tel})
		if len(early) != 0 {
			t.Errorf("points before the finish chunk = %v, want none", early)
		}
		got := meters.recorded()
		if len(got) != 1 || math.Abs(got[0]-1.6) > 1e-9 {
			t.Errorf("recorded durations = %v, want one of 1.6 seconds", got)
		}
	})
}
