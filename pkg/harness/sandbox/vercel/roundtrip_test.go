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
		{Key: "pkg/harness/sandbox/vercel.apiNetworkPolicy", Type: reflect.TypeFor[apiNetworkPolicy](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", Normalised: map[string]string{"AllowList": "written only for the shape the discriminator selects; the other shapes do not carry it", "AllowMap": "written only for the shape the discriminator selects; the other shapes do not carry it", "Subnets": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Mode": {"custom", "allow-all"}}},
		{Key: "pkg/harness/sandbox/vercel.createSandboxRequest", Type: reflect.TypeFor[createSandboxRequest](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", Normalised: map[string]string{"NameSet": "presence flag (json:\"-\") set by the decoder when name is present"}, Discriminators: map[string][]string{"Mode": {"custom"}}},
	})
}
