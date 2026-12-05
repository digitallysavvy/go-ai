package jsonorder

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

// known hangs (the four ToJSONValue / Hinted.MarshalJSON entries were removed in crcore3: both check the size before the encoder): a writer with no error path that cannot reject a shared ladder
// (CR section 4 of cr-r116-verify-budget-to-integrator.md). Stringify is safe
// only because every caller in non-test pkg/ passes a decoded tree or a value
// the SDK built itself: TestR116crcoreStringifyCallers enumerates them and
// fails for a caller that is not in its reviewed list. An entry not listed
// here that hangs fails the test.
var r116verifybudgetKnownHangs = map[string]string{
	"internal/jsonorder.Stringify": "writer without an error path: callers pinned by TestR116crcoreStringifyCallers",
	"internal/jsonorder.stringify": "writer without an error path: callers pinned by TestR116crcoreStringifyCallers",
}
