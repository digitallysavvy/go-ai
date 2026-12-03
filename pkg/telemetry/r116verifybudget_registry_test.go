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
	"telemetry.getProviderUsageAttributes":          "ladder map",
	"telemetry.getProviderUsageAttributes.addValue": "ladder map",
	"telemetry.legacyMergeObjects":                  "ladder map",
	"telemetry.legacyMergeObjectsPath":              "ladder map",
	"telemetry.redactByokValue":                     "ladder map",
	"telemetry.redactByokValuePath":                 "ladder map",
	"telemetry.runtimeContextAccumulator.add":       "ladder map",
}
