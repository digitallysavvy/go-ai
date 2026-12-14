package jsonstr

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
	"providerutils/jsonstr.StdMarshalOmittingUnsupported": "ladder map",
	"providerutils/jsonstr.replaceNonFinite":              "ladder map",
	// the checked door (round 121) is encoding/json behind the loop check:
	// the encoder writes a value shared twice at every level once per path
	"providerutils/jsonstr.StdMarshal":       "ladder map",
	"providerutils/jsonstr.StdMarshalIndent": "ladder map",
	"providerutils/jsonstr.StdEncode":        "ladder map",
}
