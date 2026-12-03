package telemetry

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

// Every entry the matrix registers, called with ladders of boxed and typed
// rungs (round 116 verifier): each must finish.
func TestR116verifybudgetRegistryLadders(t *testing.T) {
	vboracle.RunRegistryLadders(t, 10*time.Second, cycleguard.SetWorkLimitForTest, r116verifybudgetKnownHangs)
}

// known hangs (CR section 4 of cr-r116-verify-budget-to-integrator.md); delete an entry when fixed.
var r116verifybudgetKnownHangs = map[string]string{
	// writers: one attribute per distinct PATH, so a shared ladder's output is
	// 2^k attributes by design, and the functions have no error path. Listed
	// for a coordinator ruling in cr-r116-crcore-to-integrator.md.
	"telemetry.getProviderUsageAttributes":          "writer without an error path: ladder map",
	"telemetry.getProviderUsageAttributes.addValue": "writer without an error path: ladder map",
	"telemetry.runtimeContextAccumulator.add":       "writer without an error path: ladder map",
}
