package telemetry

// Round 120 (migration slice mcore): DiagnosticChannel.Publish waits for its
// subscribers; a subscriber that faults with a panic value whose text is made
// late is reported in the returned error (recorded in the done of its guard
// before the wait is released), never a clean nil.

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r120mcSlowPanic struct{ consumerDone <-chan struct{} }

func (p r120mcSlowPanic) Error() string {
	select {
	case <-p.consumerDone:
	case <-time.After(2 * time.Second):
	}
	return "r120mcore slow panic value"
}

func TestR120mcoreDiagnosticSubscriberFaultIsReported(t *testing.T) {
	values := []panicvals.Value{{Name: "slow"}}
	values = append(values, panicvals.All()...)
	values = append(values, panicvals.Value{Name: "goexit"})
	for _, pv := range values {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r120mcSlowPanic{consumerDone}
			switch pv.Name {
			case "slow":
			case "goexit":
				v = nil
			default:
				v = pv.V
			}
			c := NewDiagnosticChannel()
			c.Subscribe(func(context.Context, DiagnosticMessage) error {
				if v == nil {
					runtime.Goexit()
				}
				panic(v)
			})
			err := c.Publish(context.Background(), DiagnosticMessage{})
			close(consumerDone)
			if err == nil {
				t.Fatal("a subscriber faulted, Publish returned no error")
			}
		})
	}
}
