package telemetry

import (
	"context"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 class sweep of W1: caller code that telemetry runs on the firing
// goroutine (often one the SDK started) must be routed for runtime.Goexit too:
// the firing goroutine goes on, and what the caller's code was asked for reads
// as failed (the redaction fails closed).

type r118gxMarshal struct{ Keep string }

func (r118gxMarshal) MarshalJSON() ([]byte, error) { runtime.Goexit(); return nil, nil }

type r118gxUnwrap struct{}

func (r118gxUnwrap) Error() string { return "e" }
func (r118gxUnwrap) Unwrap() error { runtime.Goexit(); return nil }

func TestR118infraCallCallerRoutesPanicAndGoexit(t *testing.T) {
	if guard.CallIsolated(context.Background(), "t", func() {}, nil) != nil {
		t.Error("a function that returns is not completed")
	}
	if guard.CallIsolated(context.Background(), "t", func() { panic("x") }, nil) == nil {
		t.Error("a panic reads as completed")
	}
	if guard.CallIsolated(context.Background(), "t", func() { runtime.Goexit() }, nil) == nil {
		t.Error("Goexit reads as completed")
	}
}

func TestR118infraIntegrationGoexitDoesNotEndTheFiringGoroutine(t *testing.T) {
	ran := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = guard.CallIsolated(context.Background(), "t", func() { runtime.Goexit() }, nil)
		_ = guard.CallIsolated(context.Background(), "t", func() { panic("x") }, nil)
		_ = guard.CallIsolated(context.Background(), "t", func() { ran++ }, nil)
		ran += 10
	}()
	<-done
	if ran != 11 {
		t.Errorf("the firing goroutine ended early (ran=%d)", ran)
	}
}

func TestR118infraEnrichSpanGoexitReadsAsNoAttributes(t *testing.T) {
	done := make(chan int, 1)
	go func() {
		got := customSpanAttributes(context.Background(), func(context.Context, EnrichSpanOptions) map[string]interface{} {
			runtime.Goexit()
			return map[string]interface{}{"k": "v"}
		}, nil, EnrichSpanOptions{})
		done <- len(got)
	}()
	if n := <-done; n != 0 {
		t.Errorf("%d attributes after Goexit", n)
	}
}

func TestR118infraDiagnosticHandlerGoexitIsAnError(t *testing.T) {
	ch := NewDiagnosticChannel()
	ch.Subscribe(func(context.Context, DiagnosticMessage) error { runtime.Goexit(); return nil })
	ok := 0
	ch.Subscribe(func(context.Context, DiagnosticMessage) error { ok++; return nil })
	err := ch.Publish(context.Background(), DiagnosticMessage{Type: DiagnosticEventOnStart})
	if err == nil || !strings.Contains(err.Error(), "ended its goroutine") {
		t.Errorf("err = %v", err)
	}
	if ok != 1 {
		t.Errorf("the other subscriber ran %d times", ok)
	}
}

// A caller's MarshalJSON / Unwrap that calls Goexit inside a redacted event: the
// redaction ends in the caller's goroutine with the value replaced, never with
// the credential delivered and never with the goroutine gone.
func TestR118infraRedactionGoexitInCallerMethodsFailsClosed(t *testing.T) {
	secret := r115redactMarker
	cases := map[string]any{
		"marshaler-in-body": map[string]any{"tools": r117telToolsList(), "x": r118gxMarshal{Keep: secret}},
		"marshaler-root":    r118gxMarshal{Keep: secret},
	}
	for name, body := range cases {
		done := make(chan any, 1)
		go func() { done <- r117telRedact(r116c3Event{Request: types.StepRequest{Body: body}}) }()
		out := <-done // the goroutine survived: a hang here is the defect
		if r117telHas(r117telReach(out.(r116c3Event).Request)) {
			t.Errorf("%s: a credential is reachable", name)
		}
	}
	// an error whose Unwrap calls Goexit, in an event's error field
	done := make(chan struct{})
	go func() {
		defer close(done)
		v, replaced := redactErrorValue(reflect.ValueOf(&struct{ E error }{r118gxUnwrap{}}).Elem().Field(0))
		if !replaced || !strings.Contains(v.Interface().(error).Error(), filteredErrorText) {
			t.Errorf("replaced=%v v=%v", replaced, v)
		}
	}()
	<-done
}
