package heygen

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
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
	po := map[string]interface{}{"heygen": map[string]interface{}{"x": r116crprovLadder()}}
	m := &DecisionModel{}
	_, err := m.DoDecide(context.Background(), provider.DecisionCallOptions{ProviderOptions: po})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want too large", err)
	}
}
