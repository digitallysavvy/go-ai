package tool

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/openai/tool", []jsonrt.Case{
		{Key: "pkg/providers/openai/tool.CodeInterpreterNetworkPolicy", Type: reflect.TypeFor[CodeInterpreterNetworkPolicy](), Normalised: map[string]string{"AllowedDomains": "written only for the shape the discriminator selects; the other shapes do not carry it", "DomainSecrets": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Type": {"allowlist"}}},
	})
}
