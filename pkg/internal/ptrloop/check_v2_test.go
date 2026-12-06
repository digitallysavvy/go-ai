//go:build goexperiment.jsonv2

package ptrloop

import "testing"

// Where encoding/json cannot stop on a pointer loop, Check reports it.
func TestCheckReportsTheLoop(t *testing.T) {
	for name, v := range map[string]any{"self *any": selfAny(), "type P *P": selfNamed(), "ring": ring()} {
		if Check(v) == nil {
			t.Errorf("%s: Check = nil", name)
		}
	}
}
