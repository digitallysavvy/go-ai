package vercel

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Commands run in the remote sandbox VM: both views report processes
// isolated from the host, so StopPreviousBridge keeps the TS kill path there.
func TestSessionsReportProcessesIsolatedFromHost(t *testing.T) {
	restricted := NewSession(nil)
	network := &NetworkSession{Session: restricted}
	for _, s := range []any{restricted, network} {
		r, ok := s.(harness.ProcessIsolationReporter)
		if !ok || !r.ProcessesIsolatedFromHost(context.Background()) {
			t.Fatalf("%T does not report isolated processes", s)
		}
	}
}
