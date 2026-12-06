//go:build !goexperiment.jsonv2

package ptrloop

import (
	"encoding/json"
	"testing"
)

// Where encoding/json stops on a pointer loop itself, Find says what it says
// (so a caller that tests for the error text, or its type, sees one error on
// every release), and Check leaves the loop to the encoder.
func TestFindSaysWhatTheEncoderSays(t *testing.T) {
	for name, v := range map[string]any{"self *any": selfAny(), "type P *P": selfNamed(), "ring": ring(), "in a map": map[string]any{"a": selfAny()}} {
		_, want := json.Marshal(v)
		got := Find(v)
		if want == nil || got == nil || got.Error() != want.Error() {
			t.Errorf("%s: Find = %v, json.Marshal = %v", name, got, want)
		}
		if Check(v) != nil {
			t.Errorf("%s: Check must leave the loop to the encoder here", name)
		}
	}
}
