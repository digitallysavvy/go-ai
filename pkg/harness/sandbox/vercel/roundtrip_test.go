package vercel

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/sandbox/vercel", []jsonrt.Case{
		{Key: "pkg/harness/sandbox/vercel.PolicyRuleMatcher", Type: reflect.TypeFor[PolicyRuleMatcher]()},
		{Key: "pkg/harness/sandbox/vercel.apiNetworkPolicy", Type: reflect.TypeFor[apiNetworkPolicy]()},
		{Key: "pkg/harness/sandbox/vercel.createSandboxRequest", Type: reflect.TypeFor[createSandboxRequest]()},
	})
}
