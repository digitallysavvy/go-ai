package perplexity

import (
	"strings"
	"testing"
)

// A state nested past the depth cap is reported as too deep, not as a
// reference cycle; a state holding itself still names the cycle.
func TestR106integCountDecisionImagesDepthCapIsNotACycle(t *testing.T) {
	var v interface{} = "leaf"
	for i := 0; i <= 10000; i++ {
		v = map[string]interface{}{"a": v}
	}
	_, err := countDecisionImages(v)
	if err == nil || strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), "10000 levels") {
		t.Fatalf("deep state: err = %v, want the depth cap named", err)
	}
	self := map[string]interface{}{}
	self["me"] = self
	_, err = countDecisionImages(self)
	if err == nil || !strings.Contains(err.Error(), "reference cycle") {
		t.Fatalf("cyclic state: err = %v, want reference cycle", err)
	}
}
