package harnessutil

import (
	"testing"
	"time"
)

// Round 118 harness: the package's tests raise the guard's deadlines (init in
// r116integ_caps_test.go); the product values captured before that must be the
// documented ones, and the helper that restores them must really restore them
// (so the one test that runs at product defaults does).
func TestR118harnessProductCapsAreTheDocumentedOnes(t *testing.T) {
	want := [4]time.Duration{30 * time.Second, 15 * time.Second, 10 * time.Second, 10 * time.Second}
	if r116integProductCaps != want {
		t.Fatalf("product caps = %v, want %v", r116integProductCaps, want)
	}
	t.Run("restored", func(t *testing.T) {
		r116integUseProductCaps(t)
		got := [4]time.Duration{guardedWriteCapWrite, guardedWriteCapProbe, guardedWriteCapReplaceable, guardedWriteCapSize}
		if got != want {
			t.Fatalf("caps in a product-default test = %v, want %v", got, want)
		}
	})
}
