package telemetry

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
)

// r112fmtcycleDiagnosticPanic publishes to a channel whose only subscriber
// panics with v and returns the text of the joined error.
func r112fmtcycleDiagnosticPanic(v any) string {
	ch := NewDiagnosticChannel()
	unsub := ch.Subscribe(func(context.Context, DiagnosticMessage) error { panic(v) })
	defer unsub()
	err := ch.Publish(context.Background(), DiagnosticMessage{})
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("telemetry.r112fmtcycleDiagnosticPanic", r112fmtcycleDiagnosticPanic))
	fmtcheck.Child(fmtcheck.ChainEntry("telemetry.r112fmtcycleDiagnosticPanicChain", r112fmtcycleDiagnosticPanic))
}

// A diagnostic subscriber that panics with a self-referential value used to be
// formatted with %v: a fatal stack overflow on the publishing goroutine
// (round 112, fmt class).
func TestR112fmtcycleDiagnosticSubscriberPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.Entry("telemetry.r112fmtcycleDiagnosticPanic", r112fmtcycleDiagnosticPanic))
	fmtcheck.Run(t, fmtcheck.ChainEntry("telemetry.r112fmtcycleDiagnosticPanicChain", r112fmtcycleDiagnosticPanic))
	if got := r112fmtcycleDiagnosticPanic("boom"); got != "diagnostic subscriber panic: boom" {
		t.Errorf("ordinary panic text changed: %q", got)
	}
}
