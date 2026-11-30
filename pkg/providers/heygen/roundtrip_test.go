package heygen

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/heygen", []jsonrt.Case{
		{Key: "pkg/providers/heygen.VideoAsset", Type: reflect.TypeFor[VideoAsset](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`{"type":"url","url":"https://example.test/a.png"}`, `{"type":"asset_id","assetId":"a1"}`, `{"type":"base64","mediaType":"image/png","data":"YWJj"}`}},
		{Key: "pkg/providers/heygen.heygenNumber", Type: reflect.TypeFor[heygenNumber]()},
	})
}
