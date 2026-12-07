package qjs

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The text of a recovered panic value in an error is at most cycleguard.MaxText
// bytes (plus the fixed prefix); short texts are unchanged.
func TestRecoveredPanicErrorTextIsBounded(t *testing.T) {
	big := strings.Repeat("x", 4<<20)
	for name, err := range map[string]error{
		"AnyToError string":  AnyToError(big),
		"AnyToError value":   AnyToError([]string{big}),
		"newProxyErr string": newProxyErr(7, big),
		"newProxyErr value":  newProxyErr(7, []string{big}),
	} {
		if len(err.Error()) > cycleguard.MaxText+64 || !strings.Contains(err.Error(), "[Output truncated: ") {
			t.Errorf("%s: %d bytes", name, len(err.Error()))
		}
	}
	if got := AnyToError("boom").Error(); got != "recovered from panic: boom" {
		t.Errorf("short text changed: %q", got)
	}
	if got := newProxyErr(7, 42).Error(); got != "functionProxy [7]: 42" {
		t.Errorf("short text changed: %q", got)
	}
}
