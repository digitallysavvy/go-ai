package middleware

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r112fmtcycleExample formats a tool input example whose input holds v.
func r112fmtcycleExample(v any) string {
	return defaultFormatExample(types.ToolInputExample{Input: map[string]interface{}{"v": v}}, 0)
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("middleware.r112fmtcycleExample", func(v any) string {
		// the fallback text of a value that cannot be encoded as JSON
		return r112fmtcycleExample(v)
	}))
}

// An example input that cannot be encoded as JSON (a cycle) fell back to %v,
// a fatal stack overflow (round 112, fmt class).
func TestR112fmtcycleToolInputExampleFallback(t *testing.T) {
	e := fmtcheck.Entry("middleware.r112fmtcycleExample", r112fmtcycleExample)
	// the text for a cyclic input is the map's own marker (the wrapper map
	// holds the cyclic value), so only the survival of every kind is asserted
	e.Check = nil
	fmtcheck.Run(t, e)
	if got := r112fmtcycleExample("x"); got != `{"v":"x"}` {
		t.Errorf("ordinary example text changed: %q", got)
	}
}
