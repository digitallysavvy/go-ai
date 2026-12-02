package codemode

import "testing"

type r113integPanicker struct{}

func (r113integPanicker) MarshalJSON() ([]byte, error) { panic("r113integ marshal") }

// Round 113 (revcore CR 3): interrupt values come from the caller's tool
// results; a MarshalJSON that panics is "not equal" / "not an interrupt",
// never a crash of the host.
func TestR113integInterruptMarshalerPanic(t *testing.T) {
	if jsonEqual(map[string]interface{}{"a": r113integPanicker{}}, map[string]interface{}{"a": 1}) {
		t.Error("jsonEqual with a panicking marshaler reported equal")
	}
	if got, ok := toInterrupt(map[string]interface{}{"type": "interrupt", "payload": r113integPanicker{}}); ok || got != nil {
		t.Errorf("toInterrupt = %v, %v; want not an interrupt", got, ok)
	}
}
