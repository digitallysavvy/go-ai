package providerutils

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
	"providerutils.JSString":            "ladder slice",
	"providerutils.StringifyOrdered":    "ladder map",
	"providerutils.jsString":            "ladder slice",
	"providerutils.optionCleaner.clean": "ladder map",
	"providerutils.orderTree":           "ladder map",
}
