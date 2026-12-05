package panicvals

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Every kind is printable by cycleguard.PanicText without ending the goroutine.
func TestAllKindsHavePanicText(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range All() {
		if seen[v.Name] {
			t.Fatalf("duplicate kind %s", v.Name)
		}
		seen[v.Name] = true
		if cycleguard.PanicText(v.V) == "" && v.Name != "string" {
			t.Errorf("%s: empty text", v.Name)
		}
	}
	if len(seen) < 8 {
		t.Fatalf("%d kinds", len(seen))
	}
}
