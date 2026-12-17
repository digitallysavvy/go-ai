package telemetry_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// The legacy-open-telemetry.test.ts integration rows that snapshot the whole
// span list. testdata/legacy_open_telemetry_snapshots.json holds the vitest
// snapshots of packages/otel/src/__snapshots__/legacy-open-telemetry.test.ts.snap
// (ai@7.0.187), converted to JSON. Every attribute of every span, and every
// event, must equal the snapshot, except what TS fills from a test clock or
// its own test user agent (l3Clock): ai.request.headers.user-agent and the
// stream timings.

type l4Span struct {
	Name       string                 `json:"name"`
	Attributes map[string]interface{} `json:"attributes"`
	Events     []struct {
		Name       string                 `json:"name"`
		Attributes map[string]interface{} `json:"attributes"`
	} `json:"events"`
}

func l4Snapshot(t *testing.T, name string) []l4Span {
	t.Helper()
	b, err := os.ReadFile("testdata/legacy_open_telemetry_snapshots.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string][]l4Span
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	spans, ok := all["LegacyOpenTelemetry integration with "+name]
	if !ok {
		t.Fatalf("no snapshot %q", name)
	}
	return spans
}

// l4Norm turns recorded attribute values into the JSON form of a snapshot.
func l4Norm(v interface{}) interface{} {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case []string:
		out := make([]interface{}, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []int64:
		out := make([]interface{}, len(x))
		for i, s := range x {
			out[i] = float64(s)
		}
		return out
	case []float64:
		out := make([]interface{}, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return v
}

func l4Without(m map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m {
		if l3Clock[k] {
			continue
		}
		out[k] = l4Norm(v)
		if str, ok := v.(string); ok && k == "ai.schema" {
			// The call event carries the schema as a Go map, so its keys come
			// out sorted where TS keeps the zod order. The JSON is equal.
			var parsed interface{}
			if json.Unmarshal([]byte(str), &parsed) == nil {
				b, _ := json.Marshal(parsed)
				out[k] = string(b)
			}
		}
	}
	return out
}

// l4Check compares the started spans, in start order, with the snapshot. set
// overrides snapshot attributes by span index and key (nil deletes it), for
// the few values a Go type cannot hold.
func l4Check(t *testing.T, rec *tracetest.SpanRecorder, want []l4Span, set map[int]map[string]interface{}) {
	t.Helper()
	got := rec.Started()
	if len(got) != len(want) {
		var names []string
		for _, s := range got {
			names = append(names, s.Name())
		}
		t.Fatalf("spans = %v, want %d: %v", names, len(want), l4Names(want))
	}
	for i, w := range want {
		s := got[i]
		if s.Name() != w.Name {
			t.Errorf("span %d = %s, want %s", i, s.Name(), w.Name)
			continue
		}
		if s.EndTime().IsZero() {
			t.Errorf("span %d %s was not ended", i, w.Name)
		}
		attrs := map[string]interface{}{}
		for _, kv := range s.Attributes() {
			attrs[string(kv.Key)] = kv.Value.AsInterface()
		}
		wantAttrs := l4Without(w.Attributes)
		gotAttrs := l4Without(attrs)
		for k, v := range set[i] {
			if v == l4Ignore {
				delete(wantAttrs, k)
				delete(gotAttrs, k)
			} else if v == nil {
				delete(wantAttrs, k)
			} else {
				wantAttrs[k] = v
			}
		}
		l4Diff(t, fmt.Sprintf("span %d %s", i, w.Name), gotAttrs, wantAttrs)
		var gotEvents, wantEvents []string
		for _, e := range s.Events() {
			gotEvents = append(gotEvents, e.Name)
		}
		for _, e := range w.Events {
			wantEvents = append(wantEvents, e.Name)
		}
		if !reflect.DeepEqual(gotEvents, wantEvents) {
			t.Errorf("span %d %s events = %v, want %v", i, w.Name, gotEvents, wantEvents)
		}
	}
}

// l4Ignore, as an override, leaves the attribute out of both sides.
const l4Ignore = "\x00ignore"

func l4Names(spans []l4Span) []string {
	var out []string
	for _, s := range spans {
		out = append(out, s.Name)
	}
	return out
}

func l4Diff(t *testing.T, label string, got, want map[string]interface{}) {
	t.Helper()
	var keys []string
	seen := map[string]bool{}
	for k := range got {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range want {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g, gok := got[k]
		w, wok := want[k]
		switch {
		case !wok:
			t.Errorf("%s: unexpected attribute %s = %#v", label, k, g)
		case !gok:
			t.Errorf("%s: missing attribute %s (want %#v)", label, k, w)
		case !reflect.DeepEqual(g, w):
			t.Errorf("%s: %s = %#v, want %#v", label, k, g, w)
		}
	}
}

// l4Run is a recording tracer with the legacy integration; opts adjusts the
// telemetry options of the call.
func l4Run(t *testing.T, mod func(*telemetry.Options)) (*tracetest.SpanRecorder, *telemetry.Options) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	opts := &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})}}
	if mod != nil {
		mod(opts)
	}
	return rec, opts
}

// l4Usage is integrationTestUsage: input 3 (noCache 3), output 10 (text 10).
func l4Usage() types.Usage { return l3Usage() }

func l4SpanAttr(attrs []attribute.KeyValue, key string) interface{} {
	for _, kv := range attrs {
		if string(kv.Key) == key {
			return kv.Value.AsInterface()
		}
	}
	return nil
}
