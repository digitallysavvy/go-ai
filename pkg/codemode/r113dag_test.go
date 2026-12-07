package codemode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// A map whose "type" is not the interrupt type is not converted through its
// JSON text (2^k bytes for a shared ladder).
func TestR113dagReadInterruptValueSkipsTheJSONOfANonInterrupt(t *testing.T) {
	l := adversarial.LadderMap(40)
	if got := readInterruptValue(l, ContinuationSecurityOptions{}); got != nil {
		t.Fatalf("interrupt %v", got)
	}
	if got := readInterruptValue(map[string]interface{}{"type": "json", "value": l}, ContinuationSecurityOptions{}); got != nil {
		t.Fatalf("interrupt %v", got)
	}
	// Right type, any other spelling of the key: still converted (and then
	// rejected by the checks for want of a continuation).
	if _, ok := toInterrupt(map[string]interface{}{"TYPE": InterruptTypeValue}); !ok {
		t.Fatal("toInterrupt dropped a map")
	}
	if got := readInterruptValue(map[string]interface{}{"TYPE": InterruptTypeValue}, ContinuationSecurityOptions{}); got != nil {
		t.Fatalf("unsigned interrupt accepted: %v", got)
	}
}
