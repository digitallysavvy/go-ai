package mcp

import "testing"

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

func TestR113revcoreMarshalerPanicIsAnError(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, err := normalizeMCPInputSchema(r113revcorePanicker{}); err == nil {
		t.Fatal("normalizeMCPInputSchema: expected an error")
	}
}
