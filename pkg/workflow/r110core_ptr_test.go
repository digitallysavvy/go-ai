package workflow

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

type r110coreSelfPtr *r110coreSelfPtr

func TestR110coreSelfPointerRuntimeContextEnds(t *testing.T) {
	var p r110coreSelfPtr
	p = &p
	done := make(chan struct{})
	go func() {
		workflowTelemetryRuntimeContext(&ai.TelemetrySettings{IncludeRuntimeContext: map[string]bool{"a": true}}, p)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("workflowTelemetryRuntimeContext did not return for a self-referencing named pointer")
	}
}
