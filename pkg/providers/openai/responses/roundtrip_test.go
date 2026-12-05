package responses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/openai/responses", []jsonrt.Case{
		{Key: "pkg/providers/openai/responses.FunctionToolDef", Type: reflect.TypeFor[FunctionToolDef]()},
		{Key: "pkg/providers/openai/responses.McpErrorValue", Type: reflect.TypeFor[McpErrorValue](), NotSerialized: map[string]string{"Message": "Raw wins: Message is written only when Raw is nil"}},
		{Key: "pkg/providers/openai/responses.ResponsesAPIUsage", Type: reflect.TypeFor[ResponsesAPIUsage](), NotSerialized: map[string]string{"Raw": "json:\"-\": raw wire map kept for pass-through"}},
		{Key: "pkg/providers/openai/responses.ShellNetworkPolicy", Type: reflect.TypeFor[ShellNetworkPolicy]()},
		{Key: "pkg/providers/openai/responses.ShellToolDefEnvironment", Type: reflect.TypeFor[ShellToolDefEnvironment]()},
		{Key: "pkg/providers/openai/responses.TextAnnotation", Type: reflect.TypeFor[TextAnnotation]()},
	})
}
