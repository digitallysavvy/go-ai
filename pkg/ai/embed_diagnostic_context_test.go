package ai

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

var diagContextSeq atomic.Int64

// diagContextRecorder subscribes to the process-wide diagnostic channel and
// keeps every message whose event carries a RuntimeContext with this
// recorder's requestId, so parallel tests do not see each other's events.
type diagContextRecorder struct {
	token string
	mu    sync.Mutex
	got   map[telemetry.DiagnosticEventType][]interface{}
}

func newDiagContextRecorder(t *testing.T) *diagContextRecorder {
	t.Helper()
	r := &diagContextRecorder{
		token: fmt.Sprintf("request-%d", diagContextSeq.Add(1)),
		got:   map[telemetry.DiagnosticEventType][]interface{}{},
	}
	unsubscribe := telemetry.SubscribeDiagnostic(func(_ context.Context, msg telemetry.DiagnosticMessage) error {
		rc, ok := diagEventRuntimeContext(msg.Event)
		if !ok || rc["requestId"] != r.token {
			return nil
		}
		r.mu.Lock()
		r.got[msg.Type] = append(r.got[msg.Type], rc)
		r.mu.Unlock()
		return nil
	})
	t.Cleanup(unsubscribe)
	return r
}

func diagEventRuntimeContext(event interface{}) (map[string]interface{}, bool) {
	v := reflect.ValueOf(event)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	f := v.FieldByName("RuntimeContext")
	if !f.IsValid() || !f.CanInterface() {
		return nil, false
	}
	rc, ok := f.Interface().(map[string]interface{})
	return rc, ok
}

// runtimeContext is the caller's runtime context: one allow-listed key and
// one that the allowlist leaves out.
func (r *diagContextRecorder) runtimeContext() map[string]interface{} {
	return map[string]interface{}{"requestId": r.token, "accessToken": "token-not-allow-listed"}
}

func (r *diagContextRecorder) settings() *TelemetrySettings {
	return &TelemetrySettings{IsEnabled: telemetry.Bool(true), IncludeRuntimeContext: map[string]bool{"requestId": true}}
}

// check asserts that each wanted event type was published at least once and
// that every published runtime context holds only the allow-listed key.
func (r *diagContextRecorder) check(t *testing.T, want ...telemetry.DiagnosticEventType) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, typ := range want {
		if len(r.got[typ]) == 0 {
			t.Errorf("no %s message with the runtime context was published", typ)
		}
	}
	allowed := map[string]interface{}{"requestId": r.token}
	for typ, list := range r.got {
		for _, rc := range list {
			if !reflect.DeepEqual(rc, allowed) {
				t.Errorf("%s published runtime context %v, want only %v", typ, rc, allowed)
			}
		}
	}
}

// TS: packages/ai/src/telemetry/tracing-channel.test.ts (restricts runtime
// context on every tracing channel message): embed and embedMany messages
// carry only the IncludeRuntimeContext keys; callbacks keep the full context.
func TestEmbedDiagnosticMessagesCarryAllowListedRuntimeContext(t *testing.T) {
	t.Parallel()
	for _, many := range []bool{false, true} {
		t.Run(fmt.Sprintf("many=%v", many), func(t *testing.T) {
			t.Parallel()
			rec := newDiagContextRecorder(t)
			full := rec.runtimeContext()
			var start EmbedOnStartEvent
			var end EmbedOnFinishEvent
			model := &batchEmbeddingModel{}
			var err error
			if many {
				_, err = EmbedMany(context.Background(), EmbedManyOptions{Model: model, Inputs: []string{"a", "b"}, RuntimeContext: full, Telemetry: rec.settings(),
					OnStart: func(e EmbedOnStartEvent) { start = e }, OnEnd: func(e EmbedOnFinishEvent) { end = e }})
			} else {
				_, err = Embed(context.Background(), EmbedOptions{Model: model, Input: "a", RuntimeContext: full, Telemetry: rec.settings(),
					OnStart: func(e EmbedOnStartEvent) { start = e }, OnEnd: func(e EmbedOnFinishEvent) { end = e }})
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(start.RuntimeContext, full) || !reflect.DeepEqual(end.RuntimeContext, full) {
				t.Fatalf("callbacks must keep the full runtime context: %v / %v", start.RuntimeContext, end.RuntimeContext)
			}
			rec.check(t, telemetry.DiagnosticEventOnEmbedStart, telemetry.DiagnosticEventOnEmbedEnd)
		})
	}
}
