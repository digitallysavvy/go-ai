package telemetry

import (
	"context"
	"fmt"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

// A runtime context or tool record whose marshaler panics is read as "not an
// object", not a crash.
func TestR113revcoreMarshalerPanicIsNotAnObject(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, _, ok := runtimeContextObject(r113revcorePanicker{}); ok {
		t.Error("runtimeContextObject: ok")
	}
	if out, changed := redactBody(r113revcorePanicker{}); !changed || out != redactedToolValue {
		t.Errorf("redactBody: %v %v", out, changed)
	}
}

type r113revcoreMCPConfig struct {
	ServerURL     string `json:"server_url"`
	Authorization string `json:"authorization"`
	Hook          func()
}

// A typed provider tool config with a func member is read like any other
// provider option (the member is omitted) so its credentials are redacted
// instead of being passed through unredacted.
func TestR113revcoreRedactToolConfigWithFuncMember(t *testing.T) {
	tool := types.Tool{ProviderID: "openai.mcp", ProviderOptions: &r113revcoreMCPConfig{ServerURL: "https://x", Authorization: r114integFakeSecret("sk-", "FAKE-secret-token-value-1234567890"), Hook: func() {}}}
	out, changed := redactTool(tool)
	if !changed {
		t.Fatalf("not redacted: %#v", out.ProviderOptions)
	}
	if m, _ := out.ProviderOptions.(map[string]interface{}); m["authorization"] != "[redacted]" {
		t.Fatalf("authorization kept: %#v", out.ProviderOptions)
	}
}

// End to end: a provider tool whose typed config holds a func member reaches
// the span exporter with its credentials redacted (never raw).
func TestR113revcoreFuncMemberToolConfigRedactedInSpans(t *testing.T) {
	secret := r114integFakeSecret("sk-", "r113-FAKE-secret-token-value-1234567890")
	for _, legacy := range []bool{true, false} {
		for _, where := range []string{"options", "args"} {
			tool := types.Tool{Type: types.ToolTypeProviderDefined, Name: "connector", ProviderID: "openai.mcp"}
			cfg := &r113revcoreMCPConfig{ServerURL: "https://x", Authorization: secret, Hook: func() {}}
			if where == "options" {
				tool.ProviderOptions = cfg
			} else {
				tool.ProviderArgs = map[string]interface{}{"server_url": "https://x", "authorization": secret, "hook": func() {}}
			}
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			var integ TelemetryIntegration
			if legacy {
				integ = NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})
			} else {
				integ = NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t")})
			}
			set := &Settings{Integrations: []TelemetryIntegration{integ}}
			id := t.Name() + where
			ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "m", ModelProvider: "openai.responses"})
			ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", StepTools: []types.Tool{tool}})
			ctx = FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.responses", Tools: []types.Tool{tool}})
			FireOnLanguageModelCallEnd(ctx, LanguageModelCallEndEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.responses", FinishReason: "stop"})
			FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
			FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
			_ = tp.Shutdown(context.Background())
			for _, s := range rec.Ended() {
				for _, kv := range s.Attributes() {
					if strings.Contains(kv.Value.String(), secret) {
						t.Errorf("legacy=%v %s: %s leaks in span attribute %s", legacy, where, secret, kv.Key)
					}
				}
			}
		}
	}
}

// A diagnostic subscriber receives the redacted tool config, not the raw one,
// when the typed config holds a func member.
func TestR113revcoreFuncMemberToolConfigRedactedForSubscribers(t *testing.T) {
	secret := r114integFakeSecret("sk-", "r113-FAKE-secret-token-value-1234567890")
	var seen []string
	unsub := SubscribeDiagnostic(func(_ context.Context, msg DiagnosticMessage) error {
		var tools []types.Tool
		switch e := msg.Event.(type) {
		case LanguageModelCallStartEvent:
			tools, _ = e.Tools.([]types.Tool)
		case *LanguageModelCallStartEvent:
			tools, _ = e.Tools.([]types.Tool)
		case TelemetryStepStartEvent:
			tools = e.StepTools
		case *TelemetryStepStartEvent:
			tools = e.StepTools
		}
		for _, tl := range tools {
			seen = append(seen, fmt.Sprintf("%+v", tl.ProviderOptions))
			if c, ok := tl.ProviderOptions.(*r113revcoreMCPConfig); ok {
				seen = append(seen, c.Authorization)
			}
		}
		return nil
	})
	defer unsub()
	tool := types.Tool{Type: types.ToolTypeProviderDefined, Name: "connector", ProviderID: "openai.mcp",
		ProviderOptions: &r113revcoreMCPConfig{ServerURL: "https://x", Authorization: secret, Hook: func() {}}}
	set := &Settings{IsEnabled: Bool(true)}
	id := t.Name()
	ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
	ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, StepTools: []types.Tool{tool}})
	FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: set, CallID: id, Tools: []types.Tool{tool}})
	if len(seen) == 0 {
		t.Fatal("subscriber saw no event")
	}
	for _, s := range seen {
		if strings.Contains(s, secret) {
			t.Fatalf("subscriber received the raw credential: %.200s", s)
		}
	}
}

// A redaction step that cannot read a value fails closed: the value is
// replaced, never passed on raw.
func TestR113revcoreRedactionFailsClosed(t *testing.T) {
	tool := types.Tool{ProviderID: "openai.mcp", ProviderOptions: r113revcorePanicker{}}
	if out, changed := redactTool(tool); !changed || out.ProviderOptions != "[redacted]" {
		t.Errorf("redactTool: changed=%v options=%#v", changed, out.ProviderOptions)
	}
	// r116 verify-redact-normal: member by member again (the partial view)
	out, changed := redactValue([]interface{}{r113revcorePanicker{}, map[string]interface{}{"id": "openai.mcp", "args": r113revcorePanicker{}}}, scopeTools)
	list, _ := out.([]interface{})
	if !changed || len(list) != 2 || list[0] != "[redacted]" || list[1].(map[string]interface{})["args"] != "[redacted]" {
		t.Errorf("redactToolDefinitions: changed=%v list=%#v", changed, list)
	}
	if body, changed := redactBody(r113revcorePanicker{}); !changed || body != "[redacted]" {
		t.Errorf("redactBody: changed=%v body=%#v", changed, body)
	}
}
