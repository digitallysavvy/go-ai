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

// known hangs: a walker that expands shared containers with neither a memo nor a
// budget (CR section 4 of cr-r116-verify-budget-to-integrator.md). Delete an entry
// when its walker is fixed; an entry not listed here that hangs fails the test.
// REMAINING after cr-r116-crcore (see cr-r116-crcore-to-integrator.md): Stringify /
// stringify are writers with no error path (public callers: langchain transport,
// cohere, prodia, bfl, google video; all pass decoded trees); isCyclic is a check
// with a box ladder (struct / array values by value have no memo); reorder is
// reached only with Parse output (decoded, never shared); nullNonFiniteDepth and
// replaceNonFinite are depth-dependent clones reached from ToJSONValue with a
// caller value.
var r116verifybudgetKnownHangs = map[string]string{
	"internal/jsonorder.Stringify":          "writer without an error path: ladder map",
	"internal/jsonorder.isCyclic":           "check without a box memo: ladder boxN2",
	"internal/jsonorder.isCyclic.walk":      "check without a box memo: ladder map",
	"internal/jsonorder.nullNonFiniteDepth": "depth-dependent clone: ladder map",
	"internal/jsonorder.reorder":            "reached only with decoded trees: ladder map",
	"internal/jsonorder.replaceNonFinite":   "depth-dependent clone: ladder map",
	"internal/jsonorder.stringify":          "writer without an error path: ladder map",
}
