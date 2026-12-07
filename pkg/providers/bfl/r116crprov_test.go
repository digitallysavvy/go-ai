package bfl

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A provider option over the work budget is an error with zero requests, never
// options read as absent.
func r116crprovLadder() map[string]interface{} {
	below := map[string]interface{}{"leaf": "x"}
	for i := 0; i < 14; i++ {
		below = map[string]interface{}{"a": below, "b": below}
	}
	return below
}

func TestR116crprovTooLargeOptions(t *testing.T) {
	t.Cleanup(cycleguard.SetWorkLimitForTest(4096))
	po := map[string]interface{}{"blackForestLabs": map[string]interface{}{"x": r116crprovLadder()}}
	err := validateBFLImageOptions("flux-pro-1.1", po)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want too large", err)
	}
}
