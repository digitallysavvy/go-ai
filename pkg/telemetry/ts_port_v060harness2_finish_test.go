package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type frIntegration struct {
	name string
	// generateTextSpans is the number of spans one generateText step exports
	// (TS: 2 for LegacyOpenTelemetry, 3 for OpenTelemetry).
	generateTextSpans int
	new               func(trace.Tracer) telemetry.TelemetryIntegration
}

func frIntegrations() []frIntegration {
	return []frIntegration{
		{"LegacyOpenTelemetry", 2, func(tr trace.Tracer) telemetry.TelemetryIntegration {
			return telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: tr})
		}},
		{"OpenTelemetry", 3, func(tr trace.Tracer) telemetry.TelemetryIntegration {
			return telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tr})
		}},
	}
}

func frTracer(t *testing.T) (*tracetest.SpanRecorder, trace.Tracer) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, tp.Tracer("finish-reason")
}

// errorCounter counts OnError events, the `{ onError }` integration of the TS
// tests.
type errorCounter struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	errors []error
}

func (c *errorCounter) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	c.mu.Lock()
	c.errors = append(c.errors, e.Error)
	c.mu.Unlock()
}

func (c *errorCounter) got() []error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]error(nil), c.errors...)
}

func frObjectSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}})
}

func frUsage() types.Usage {
	in, out, total := int64(7), int64(3), int64(10)
	return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total}
}

func frModel(text string, reason types.FinishReason) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: text, Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: reason, Usage: frUsage()}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			u := frUsage()
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: text},
				{Type: provider.ChunkTypeFinish, FinishReason: reason, Usage: &u},
			}), nil
		},
	}
}

func frWantStatus(t *testing.T, spans []sdktrace.ReadOnlySpan, reason types.FinishReason) {
	t.Helper()
	want := codes.Unset
	if reason == types.FinishReasonError {
		want = codes.Error
	}
	for _, s := range spans {
		if s.Status().Code != want {
			t.Errorf("span %q status = %v, want %v", s.Name(), s.Status().Code, want)
		}
	}
}

// TS: packages/otel/src/finish-reason-status.test.ts :: $name finish reason status > sets generateText span status from the final %s finish reason
func TestTSPortFinishReasonGenerateTextStatus(t *testing.T) {
	for _, integ := range frIntegrations() {
		for _, reason := range []types.FinishReason{types.FinishReasonError, types.FinishReasonStop} {
			t.Run(integ.name+"/"+string(reason), func(t *testing.T) {
				rec, tracer := frTracer(t)
				_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
					Model: frModel("response", reason), Prompt: "hi",
					Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integ.new(tracer)}},
				})
				if err != nil {
					t.Fatal(err)
				}
				spans := rec.Ended()
				if len(spans) != integ.generateTextSpans {
					t.Fatalf("spans = %d, want %d", len(spans), integ.generateTextSpans)
				}
				frWantStatus(t, spans, reason)
			})
		}
	}
}

// TS: packages/otel/src/finish-reason-status.test.ts :: $name finish reason status > %s > sets span status from the final %s finish reason
func TestTSPortFinishReasonObjectStatus(t *testing.T) {
	for _, integ := range frIntegrations() {
		for _, api := range []string{"generateObject", "streamObject"} {
			for _, reason := range []types.FinishReason{types.FinishReasonError, types.FinishReasonStop} {
				t.Run(integ.name+"/"+api+"/"+string(reason), func(t *testing.T) {
					rec, tracer := frTracer(t)
					tel := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integ.new(tracer)}}
					model := frModel(`{"value":"response"}`, reason)
					if api == "generateObject" {
						res, err := ai.GenerateObject(context.Background(), ai.GenerateObjectOptions{Model: model, Prompt: "hi", Schema: frObjectSchema(), Telemetry: tel}) //nolint:staticcheck // TS generateObject/streamObject parity
						if err != nil {
							t.Fatal(err)
						}
						if m, _ := res.Object.(map[string]interface{}); m["value"] != "response" {
							t.Errorf("object = %v", res.Object)
						}
					} else {
						res, err := ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Prompt: "hi", Schema: frObjectSchema(), Telemetry: tel}) //nolint:staticcheck // TS generateObject/streamObject parity
						if err != nil {
							t.Fatal(err)
						}
						if m, _ := res.Object.(map[string]interface{}); m["value"] != "response" {
							t.Errorf("object = %v", res.Object)
						}
					}
					spans := rec.Ended()
					if len(spans) != 2 {
						t.Fatalf("spans = %d, want 2", len(spans))
					}
					frWantStatus(t, spans, reason)
				})
			}
		}
	}
}

// TS: packages/otel/src/finish-reason-status.test.ts :: $name finish reason status > reports a %s setup failure to telemetry once
func TestTSPortFinishReasonSetupFailureReportedOnce(t *testing.T) {
	setupErr := errors.New("provider setup failed")
	for _, integ := range frIntegrations() {
		for _, api := range []string{"streamText", "streamObject"} {
			t.Run(integ.name+"/"+api, func(t *testing.T) {
				rec, tracer := frTracer(t)
				counter := &errorCounter{}
				model := &testutil.MockLanguageModel{StructuredSupport: true,
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return nil, setupErr }}
				zero := 0
				tel := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integ.new(tracer), counter}}
				if api == "streamText" {
					res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "hi", MaxRetries: &zero, Telemetry: tel, OnError: func(context.Context, error) {}})
					if err == nil {
						_ = res.ConsumeStream()
					}
				} else {
					_, _ = ai.StreamObject(context.Background(), ai.StreamObjectOptions{Model: model, Prompt: "hi", Schema: frObjectSchema(), MaxRetries: &zero, Telemetry: tel}) //nolint:staticcheck // TS generateObject/streamObject parity
				}
				errs := counter.got()
				if len(errs) != 1 || !errors.Is(errs[0], setupErr) {
					t.Fatalf("OnError calls = %v, want exactly one with the setup error", errs)
				}
				want := 2
				if api == "streamText" && integ.name == "OpenTelemetry" {
					want = 3
				}
				spans := rec.Ended()
				if len(spans) != want {
					t.Fatalf("spans = %d, want %d", len(spans), want)
				}
				for _, s := range spans {
					if s.Status().Code != codes.Error {
						t.Errorf("span %q status = %v, want Error", s.Name(), s.Status().Code)
					}
				}
			})
		}
	}
}

// gatedStream delivers its chunks, then holds the stream open until release.
type gatedStream struct {
	first   []provider.StreamChunk
	last    []provider.StreamChunk
	gate    chan struct{}
	started chan struct{}
	i       int
	once    sync.Once
}

func (g *gatedStream) Next() (*provider.StreamChunk, error) {
	if g.i < len(g.first) {
		g.i++
		return &g.first[g.i-1], nil
	}
	g.once.Do(func() { close(g.started) })
	select {
	case <-g.gate:
	case <-time.After(30 * time.Second):
		return nil, errors.New("gate never released")
	}
	if j := g.i - len(g.first); j < len(g.last) {
		g.i++
		return &g.last[j], nil
	}
	return nil, io.EOF
}
func (g *gatedStream) Err() error   { return nil }
func (g *gatedStream) Close() error { return nil }

// TS: packages/otel/src/finish-reason-status.test.ts :: $name finish reason status > waits for streamText completion and uses the final %s finish reason
func TestTSPortFinishReasonWaitsForStreamTextCompletion(t *testing.T) {
	for _, integ := range frIntegrations() {
		for _, reason := range []types.FinishReason{types.FinishReasonError, types.FinishReasonStop} {
			t.Run(integ.name+"/"+string(reason), func(t *testing.T) {
				rec, tracer := frTracer(t)
				counter := &errorCounter{}
				u := frUsage()
				stream := &gatedStream{
					gate: make(chan struct{}), started: make(chan struct{}),
					first: []provider.StreamChunk{
						{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-id", ModelID: "response-model"}},
						{Type: provider.ChunkTypeError, Err: errors.New("provider stream error")},
					},
					last: []provider.StreamChunk{{Type: provider.ChunkTypeFinish, FinishReason: reason, Usage: &u}},
				}
				model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return stream, nil }}
				res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "hi", OnError: func(context.Context, error) {},
					Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integ.new(tracer), counter}}})
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- res.ConsumeStream() }()
				select {
				case <-stream.started:
				case <-time.After(30 * time.Second):
					t.Fatal("stream never reached the gate")
				}
				if n := len(rec.Ended()); n != 0 {
					t.Errorf("%d spans ended before the stream finished", n)
				}
				close(stream.gate)
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					t.Fatal("stream did not finish")
				}
				if got := res.FinishReason(); got != reason {
					t.Errorf("finishReason = %q, want %q", got, reason)
				}
				if errs := counter.got(); len(errs) != 0 {
					t.Errorf("OnError calls = %v, want none", errs)
				}
				spans := rec.Ended()
				if len(spans) != integ.generateTextSpans {
					t.Fatalf("spans = %d, want %d", len(spans), integ.generateTextSpans)
				}
				frWantStatus(t, spans, reason)
				var found bool
				for _, s := range spans {
					attrs := map[string]interface{}{}
					for _, kv := range s.Attributes() {
						attrs[string(kv.Key)] = kv.Value.AsInterface()
					}
					if _, ok := attrs["gen_ai.response.id"]; !ok {
						continue
					}
					found = true
					if attrs["gen_ai.response.id"] != "response-id" || attrs["gen_ai.response.model"] != "response-model" ||
						attrs["gen_ai.usage.input_tokens"] != int64(7) || attrs["gen_ai.usage.output_tokens"] != int64(3) {
						t.Errorf("response span attributes = %v", attrs)
					}
					if fr, _ := attrs["gen_ai.response.finish_reasons"].([]string); len(fr) != 1 || fr[0] != string(reason) {
						t.Errorf("finish_reasons = %v, want [%s]", attrs["gen_ai.response.finish_reasons"], reason)
					}
				}
				if !found {
					t.Error("no span carries gen_ai.response.id")
				}
			})
		}
	}
}

// TS: packages/otel/src/tool-credential-redaction.test.ts :: %s tool credentials > redacts unannotated provider definitions in %s without changing model arguments
func TestTSPortToolCredentialRedactionEndToEnd(t *testing.T) {
	const sample = "sample-value"
	newTools := func() []types.Tool {
		policy := func() map[string]interface{} {
			return map[string]interface{}{"type": "allowlist", "allowedDomains": []interface{}{"example.com"},
				"domainSecrets": []interface{}{map[string]interface{}{"domain": "example.com", "name": "EXAMPLE", "value": sample}}}
		}
		return []types.Tool{
			{Type: types.ToolTypeProviderDefined, Name: "remote", ProviderID: "openai.mcp", ProviderArgs: map[string]interface{}{
				"serverLabel": "example", "serverUrl": "https://example.com/mcp", "authorization": sample,
				"headers": map[string]interface{}{"X-Example": sample}}},
			{Type: types.ToolTypeProviderDefined, Name: "python", ProviderID: "openai.code_interpreter", ProviderArgs: map[string]interface{}{
				"container": map[string]interface{}{"networkPolicy": policy()}}},
			{Type: types.ToolTypeProviderDefined, Name: "terminal", ProviderID: "openai.shell", ProviderArgs: map[string]interface{}{
				"environment": map[string]interface{}{"type": "containerAuto", "networkPolicy": policy()}}},
			{Type: types.ToolTypeProviderDefined, Name: "connector", ProviderID: "google.mcp_server", ProviderArgs: map[string]interface{}{
				"name": "local-mcp", "url": "https://example.com/mcp",
				"headers": map[string]interface{}{"Authorization": "Bearer " + sample, "X-Custom-Key": sample}}},
		}
	}
	for _, integ := range frIntegrations() {
		attr := "ai.prompt.tools"
		if integ.name == "OpenTelemetry" {
			attr = "gen_ai.tool.definitions"
		}
		for _, op := range []string{"generateText", "streamText"} {
			t.Run(integ.name+"/"+op, func(t *testing.T) {
				rec, tracer := frTracer(t)
				tools := newTools()
				original := jsonOfTools(t, newTools())
				model := frModel("OK", types.FinishReasonStop)
				model.ToolSupport = true
				tel := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integ.new(tracer)}}
				var text string
				if op == "generateText" {
					res, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "Reply OK.", Tools: tools, ToolChoice: types.NoneToolChoice(), Telemetry: tel})
					if err != nil {
						t.Fatal(err)
					}
					text = res.Text
				} else {
					res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "Reply OK.", Tools: tools, ToolChoice: types.NoneToolChoice(), Telemetry: tel})
					if err != nil {
						t.Fatal(err)
					}
					if err := res.ConsumeStream(); err != nil {
						t.Fatal(err)
					}
					text = res.Text()
				}
				if text != "OK" {
					t.Fatalf("text = %q", text)
				}
				var definitions []string
				for _, s := range rec.Ended() {
					for _, kv := range s.Attributes() {
						if string(kv.Key) == attr {
							definitions = append(definitions, kv.Value.String())
						}
					}
				}
				if len(definitions) != 1 {
					t.Fatalf("%s attributes = %d, want 1", attr, len(definitions))
				}
				d := definitions[0]
				if strings.Contains(d, sample) {
					t.Errorf("credential leaked: %s", d)
				}
				for _, want := range []string{"[redacted]", "example.com", "X-Example", "remote", "google.mcp_server", "local-mcp"} {
					if !strings.Contains(d, want) {
						t.Errorf("%s missing from %s", want, d)
					}
				}
				if got := jsonOfTools(t, tools); got != original {
					t.Errorf("tool arguments changed:\n%s\n%s", original, got)
				}
				calls := model.GenerateCalls
				if op == "streamText" {
					calls = model.StreamCalls
				}
				if len(calls) != 1 || jsonOfTools(t, calls[0].Tools) != original {
					t.Errorf("model received changed tools")
				}
			})
		}
	}
}

func jsonOfTools(t *testing.T, tools []types.Tool) string {
	t.Helper()
	b, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
