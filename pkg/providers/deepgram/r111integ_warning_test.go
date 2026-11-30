package deepgram

import (
	"strings"
	"testing"
	"unsafe"
)

// cr-r111-infra T1: plain text comes back as the same string, not a copy, and
// costs no allocation (the doc's promise; the fast path's mutants survived
// every output test).
func TestR111integSanitizeWarningTextReturnsPlainTextUncopied(t *testing.T) {
	in := strings.Repeat("plain ", 8)
	out := sanitizeWarningText(in)
	if unsafe.StringData(out) != unsafe.StringData(in) {
		t.Fatal("plain text was copied")
	}
	if n := testing.AllocsPerRun(100, func() { _ = sanitizeWarningText(in) }); n != 0 {
		t.Fatalf("%v allocations for plain text, want 0", n)
	}
}
