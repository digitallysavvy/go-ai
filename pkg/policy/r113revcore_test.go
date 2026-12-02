package policy

import "testing"

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

func TestR113revcoreMarshalerPanicDoesNotCrash(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if isSameOPAInput(r113revcorePanicker{}, r113revcorePanicker{}) {
		t.Fatal("inputs that cannot be encoded are not the same input")
	}
}
