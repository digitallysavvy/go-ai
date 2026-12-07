package schema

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

// known hangs: a walker that expands shared containers with neither a memo nor a
// budget (CR section 4 of cr-r116-verify-budget-to-integrator.md). Delete an entry
// when its walker is fixed; an entry not listed here that hangs fails the test.
var r116verifybudgetKnownHangs = map[string]string{
	"schema.ApplyDefaults":            "ladder ptrN2",
	"schema.Validate":                 "ladder arr2",
	"schema.canonicalUniqueItemsKey":  "ladder map",
	"schema.cloneJSONValue":           "ladder map",
	"schema.cloneJSONValuePath":       "ladder map",
	"schema.normalizeForCanonicalKey": "ladder map",
}
