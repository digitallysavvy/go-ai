package tsrec

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// The r121 death cell of this package: FromGo hands a Go unit's result to
// the checked jsonstr door, so a value that reaches itself through pointers
// and interfaces alone is Opaque, not a fatal stack overflow of the encoder
// (Go 1.27). The cell runs in a child process, so a regression fails the
// cell instead of ending the test binary.
func TestR121TSRecDeath(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "FromGo-pointer-loop", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			if o, ok := FromGo(loop).(*Opaque); !ok || o.Kind != "unmarshalable" {
				t.Fatalf("FromGo = %#v, want Opaque unmarshalable", FromGo(loop))
			}
		}},
	})
}
