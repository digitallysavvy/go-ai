package telemetry

import "testing"

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

// A runtime context or tool record whose marshaler panics is read as "not an
// object", not a crash.
func TestR113revcoreMarshalerPanicIsNotAnObject(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, _, ok := runtimeContextObject(r113revcorePanicker{}); ok {
		t.Error("runtimeContextObject: ok")
	}
	if _, ok := asToolRecord(r113revcorePanicker{}); ok {
		t.Error("asToolRecord: ok")
	}
}
