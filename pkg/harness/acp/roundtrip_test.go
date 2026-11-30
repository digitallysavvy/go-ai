package acp

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/acp", []jsonrt.Case{
		{Key: "pkg/harness/acp.ColdSessionState", Type: reflect.TypeFor[ColdSessionState](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", Known: map[string]string{"zero": d1, "field Tools absent": d1, "field BuiltinTools absent": d1}},
		{Key: "pkg/harness/acp.ContentBlock", Type: reflect.TypeFor[ContentBlock](), Normalised: map[string]string{"Data": "written only for the shape the discriminator selects; the other shapes do not carry it", "MimeType": "written only for the shape the discriminator selects; the other shapes do not carry it", "Text": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Type": {"image", "text"}}},
		{Key: "pkg/harness/acp.StartMessage", Type: reflect.TypeFor[StartMessage](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", Discriminators: map[string][]string{"Type": {"image", "text"}}, OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/harness/acp.TurnStartConfig", Type: reflect.TypeFor[TurnStartConfig](), Open: "union / nested-state fields not yet classified, see cr-th-L.md (open list)", Discriminators: map[string][]string{"Type": {"image", "text"}}, Known: map[string]string{"zero": d1, "field Tools absent": d1, "field BuiltinTools absent": d1}},
		{Key: "pkg/harness/acp.providerAuthenticationCompatibility", Type: reflect.TypeFor[providerAuthenticationCompatibility](), OneWay: "marshal-only (sig M): authentication-profile digest payload (TS ACPProviderAuthenticationCompatibility), default decoder does not read env / credentialSource", Discriminators: map[string][]string{"Type": {"ai-gateway"}}},
	})
}

// d1 is defect D1 of cr-th-L.md (low): a nil Tools slice marshals as null and
// the decoder turns that into an empty slice.
const d1 = "D1 (low): nil tools marshal as null, decode returns an empty slice"
