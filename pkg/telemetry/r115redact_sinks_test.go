package telemetry

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r115redactDump renders every string a value holds (map keys, struct fields
// including unexported ones, behind pointers and interfaces) so a marker
// anywhere in an event is found. Depth and visited pointers bound the walk.
func r115redactDump(v interface{}) string {
	var b strings.Builder
	seen := map[uintptr]bool{}
	var walk func(rv reflect.Value, depth int)
	walk = func(rv reflect.Value, depth int) {
		if !rv.IsValid() || depth > 60 {
			return
		}
		switch rv.Kind() {
		case reflect.String:
			b.WriteString(rv.String())
			b.WriteByte('\n')
		case reflect.Pointer, reflect.Interface:
			if rv.IsNil() {
				return
			}
			if rv.Kind() == reflect.Pointer {
				if seen[rv.Pointer()] {
					return
				}
				seen[rv.Pointer()] = true
			}
			walk(rv.Elem(), depth+1)
		case reflect.Struct:
			for i := 0; i < rv.NumField(); i++ {
				walk(rv.Field(i), depth+1)
			}
		case reflect.Map:
			it := rv.MapRange()
			for it.Next() {
				walk(it.Key(), depth+1)
				walk(it.Value(), depth+1)
			}
		case reflect.Slice, reflect.Array:
			if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
				b.Write(rv.Bytes())
				b.WriteByte('\n')
				return
			}
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), depth+1)
			}
		}
	}
	walk(reflect.ValueOf(v), 0)
	return b.String()
}

// r115redactCapture is a custom integration that records every event it is
// handed (the integration sink).
type r115redactCapture struct {
	NoopTelemetryIntegration
	mu   *sync.Mutex
	seen *[]string
}

func (c r115redactCapture) add(v interface{}) {
	c.mu.Lock()
	*c.seen = append(*c.seen, r115redactDump(v))
	c.mu.Unlock()
}
func (c r115redactCapture) OnStart(ctx context.Context, e TelemetryStartEvent) context.Context {
	c.add(e)
	return ctx
}
func (c r115redactCapture) OnStepStart(ctx context.Context, e TelemetryStepStartEvent) context.Context {
	c.add(e)
	return ctx
}
func (c r115redactCapture) OnLanguageModelCallStart(ctx context.Context, e LanguageModelCallStartEvent) context.Context {
	c.add(e)
	return ctx
}
func (c r115redactCapture) OnLanguageModelCallEnd(_ context.Context, e LanguageModelCallEndEvent) {
	c.add(e)
}
func (c r115redactCapture) OnStepEnd(_ context.Context, e TelemetryStepEndEvent) { c.add(e) }
func (c r115redactCapture) OnEnd(_ context.Context, e TelemetryFinishEvent)      { c.add(e) }
func (c r115redactCapture) OnAbort(_ context.Context, e TelemetryAbortEvent)     { c.add(e) }

type r115redactInput struct {
	Tools      []types.Tool           // StepTools and call tools (typed)
	ToolsAny   interface{}            // call tools as JSON definitions or prepared definitions
	Body       interface{}            // request and response bodies
	ProviderOp map[string]interface{} // call provider options
	Headers    map[string]string      // request headers, response headers and a provider error's response headers
}

// r115redactFlow drives every event kind that carries a body, a tool list or
// provider options through the real Fire functions with: the legacy and the
// current OpenTelemetry integrations on in-memory exporters, a custom
// integration and a diagnostic subscriber. It returns the text of every sink.
func r115redactFlow(t *testing.T, id string, in r115redactInput) (spans, integration, subscriber string) {
	t.Helper()
	var mu sync.Mutex
	var seenInteg, seenDiag []string
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	set := &Settings{IsEnabled: Bool(true), Integrations: []TelemetryIntegration{
		NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("legacy")}),
		NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("new"), Headers: true}),
		r115redactCapture{mu: &mu, seen: &seenInteg},
	}}
	unsub := SubscribeDiagnostic(func(_ context.Context, msg DiagnosticMessage) error {
		mu.Lock()
		seenDiag = append(seenDiag, r115redactDump(msg.Event))
		mu.Unlock()
		return nil
	})
	defer unsub()
	meta := types.StepRequest{Body: in.Body}
	resp := types.StepResponse{Body: in.Body, Headers: in.Headers}
	step := types.StepResult{Request: meta, Response: resp}
	ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "m", ModelProvider: "openai.responses", ProviderOptions: in.ProviderOp, Headers: in.Headers})
	ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", StepTools: in.Tools})
	toolsAny := in.ToolsAny
	if toolsAny == nil && in.Tools != nil {
		toolsAny = in.Tools
	}
	ctx = FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.responses", Tools: toolsAny})
	FireOnLanguageModelCallEnd(ctx, LanguageModelCallEndEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.responses", FinishReason: "stop"})
	FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: id, OperationType: "ai.generateText", Request: meta, Response: resp})
	FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: id, OperationType: "ai.generateText", Request: meta, FinalResponse: resp, Steps: []types.StepResult{step}, FinalStep: &step})
	if in.Headers != nil {
		FireOnError(ctx, TelemetryErrorEvent{Settings: set, CallID: id, Error: &providererrors.ProviderError{Provider: "p", Message: "failed", ResponseHeaders: in.Headers}})
	}
	FireOnAbort(ctx, TelemetryAbortEvent{Settings: set, CallID: id, Steps: []types.StepResult{step}})
	_ = tp.Shutdown(context.Background())
	var sb strings.Builder
	for _, s := range rec.Ended() {
		for _, kv := range s.Attributes() {
			sb.WriteString(string(kv.Key))
			sb.WriteByte('=')
			sb.WriteString(kv.Value.String())
			sb.WriteByte('\n')
		}
		for _, ev := range s.Events() {
			sb.WriteString(ev.Name)
			for _, kv := range ev.Attributes {
				sb.WriteString(kv.Value.String())
			}
			sb.WriteByte('\n')
		}
		sb.WriteString(s.Status().Description)
	}
	mu.Lock()
	defer mu.Unlock()
	return sb.String(), strings.Join(seenInteg, "\n"), strings.Join(seenDiag, "\n")
}

func r115redactHas(s string) bool {
	return strings.Contains(r115redactNormalize(s), r115redactMarker)
}

// Proof A(b), sinks: the generator's marker at every redacted position of a
// body, a tool definition or the call provider options never reaches any
// span attribute / span event (legacy and current conventions), integration
// callback or diagnostic subscriber; and at an unredacted position it does
// reach the subscriber and the integration (nothing is over-redacted on the
// way).
func TestR115redactSinks(t *testing.T) {
	encs := map[string]bool{"string": true, "bytes": true, "escaped spelling": true, "json lines": true, "sse": true,
		"duplicate root key, credential first": true, "typed map": true, "double encoded": true, "array of bodies": true}
	runs := 0
	for _, tpl := range r115redactTemplates() {
		clean := r115redactClone(tpl.tree).(map[string]interface{})
		positions := r115redactPositions(tpl)
		for _, enc := range r115redactEncodings() {
			if !encs[enc.name] {
				continue
			}
			for n, pos := range positions {
				if n%5 != 0 && enc.name != "string" {
					continue
				}
				variant := pos.mutate().(map[string]interface{})
				body, dropped := enc.build(variant, clean)
				gone := pos.gone || (dropped != "" && len(pos.path) > 0 && pos.path[0] == dropped)
				id := fmt.Sprintf("r115sink-%d", runs)
				runs++
				spans, integ, diag := r115redactFlow(t, id, r115redactInput{Body: body})
				if r115redactHas(spans) {
					t.Errorf("%s / %s / %s: body marker in a span", tpl.name, enc.name, pos.desc)
				}
				if gone && (r115redactHas(integ) || r115redactHas(diag)) {
					t.Errorf("%s / %s / %s: body marker reached integration=%v subscriber=%v", tpl.name, enc.name, pos.desc, r115redactHas(integ), r115redactHas(diag))
				}
				if !gone && (!r115redactHas(integ) || !r115redactHas(diag)) {
					t.Errorf("%s / %s / %s: unredacted position missing from integration=%v subscriber=%v", tpl.name, enc.name, pos.desc, r115redactHas(integ), r115redactHas(diag))
				}
			}
		}
	}
	if runs < 300 {
		t.Fatalf("only %d sink runs", runs)
	}
}

// Tool definitions: the forwarded provider tool template as typed tools
// (ProviderArgs), as JSON definitions and as prepared ordered definitions;
// the marker at every redacted position of the args must not reach a sink.
func TestR115redactSinksToolDefinitions(t *testing.T) {
	var tpl r115redactTemplate
	for _, c := range r115redactTemplates() {
		if c.name == "gateway forwarded provider tools" {
			tpl = c
		}
	}
	runs := 0
	for _, pos := range r115redactPositions(tpl) {
		variant := pos.mutate().(map[string]interface{})
		list, ok := variant["tools"].([]interface{})
		if !ok {
			continue // the marker replaced the list itself: not a tool list
		}
		var typed []types.Tool
		var ordered []*jsonorder.Object
		shaped := true
		for _, item := range list {
			def, ok := item.(map[string]interface{})
			if !ok {
				shaped = false
				break
			}
			tool := types.Tool{Name: fmt.Sprint(def["name"])}
			ord := jsonorder.New()
			keys := make([]string, 0, len(def))
			for k := range def {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				ord.Set(k, def[k])
			}
			if def["type"] == "provider" {
				tool.Type = types.ToolTypeProviderDefined
				tool.ProviderID, _ = def["id"].(string)
				tool.ProviderArgs, _ = def["args"].(map[string]interface{})
			} else {
				tool.Type = "function"
			}
			typed = append(typed, tool)
			ordered = append(ordered, ord)
		}
		if !shaped {
			continue
		}
		for form, in := range map[string]r115redactInput{
			"typed":   {Tools: typed},
			"json":    {ToolsAny: list},
			"ordered": {ToolsAny: ordered},
			"options": {Tools: r115redactToolsWithOptions(typed)},
		} {
			runs++
			spans, integ, diag := r115redactFlow(t, fmt.Sprintf("r115tools-%d", runs), in)
			if pos.gone {
				if r115redactHas(spans) || r115redactHas(integ) || r115redactHas(diag) {
					t.Errorf("%s / %s: marker reached a sink (span=%v integration=%v subscriber=%v)", form, pos.desc, r115redactHas(spans), r115redactHas(integ), r115redactHas(diag))
				}
			} else if form != "typed" && form != "options" && !r115redactHas(diag) {
				t.Errorf("%s / %s: unredacted position missing from the subscriber", form, pos.desc)
			}
		}
	}
	if runs < 100 {
		t.Fatalf("only %d tool runs", runs)
	}
}

// r115redactToolsWithOptions moves each provider tool's args into the typed
// config (ProviderOptions) the OpenAI constructors keep there.
func r115redactToolsWithOptions(in []types.Tool) []types.Tool {
	out := make([]types.Tool, len(in))
	for i, tl := range in {
		if tl.ProviderArgs != nil && strings.HasPrefix(tl.ProviderID, "openai.") {
			tl.ProviderOptions, tl.ProviderArgs = tl.ProviderArgs, nil
		}
		out[i] = tl
	}
	return out
}

// Call provider options: the Gateway BYOK values in a call's ProviderOptions
// reach no sink; the other provider options do.
func TestR115redactSinksCallProviderOptions(t *testing.T) {
	var tpl r115redactTemplate
	for _, c := range r115redactTemplates() {
		if c.name == "gateway byok" {
			tpl = c
		}
	}
	runs := 0
	for _, pos := range r115redactPositions(tpl) {
		if len(pos.path) == 0 || pos.path[0] != "providerOptions" {
			continue
		}
		po, ok := pos.mutate().(map[string]interface{})["providerOptions"].(map[string]interface{})
		if !ok {
			continue
		}
		runs++
		spans, integ, diag := r115redactFlow(t, fmt.Sprintf("r115po-%d", runs), r115redactInput{ProviderOp: po})
		if pos.gone && (r115redactHas(spans) || r115redactHas(integ) || r115redactHas(diag)) {
			t.Errorf("%s: BYOK marker reached a sink (span=%v integration=%v subscriber=%v)", pos.desc, r115redactHas(spans), r115redactHas(integ), r115redactHas(diag))
		}
		if !pos.gone && !r115redactHas(diag) {
			t.Errorf("%s: unredacted provider option missing from the subscriber", pos.desc)
		}
	}
	if runs < 10 {
		t.Fatalf("only %d runs", runs)
	}
}

func r115redactHasText(s, sub string) bool { return strings.Contains(r115redactNormalize(s), sub) }
