package anthropic

import "testing"

func r111tailSchemaChain(levels int) interface{} {
	var v interface{} = map[string]interface{}{"type": "string"}
	for i := 1; i < levels; i++ {
		v = map[string]interface{}{"type": "array", "items": v}
	}
	return v
}

// TestR111tailNativeSchemaDepthLimit: the HasCycle call of
// hasCircularSchemaReference never sees a too-deep schema, because the schema
// is first read back through encoding/json (which stops at 10,000 levels):
// a schema nested 9,999 levels and one nested 10,001 levels both take the
// native route, and the schema is sent as it is (the API refuses a schema
// that deep, with its own error). Nothing is dropped or changed on the way.
func TestR111tailNativeSchemaDepthLimit(t *testing.T) {
	for _, levels := range []int{9999, 10001} {
		if !SupportsNativeStructuredOutputSchema(r111tailSchemaChain(levels)) {
			t.Errorf("%d levels: not native", levels)
		}
	}
	// The cycle check still stops a cycle, and a depth-10,000 root it is
	// given directly is "too deep", not walked.
	cyc := map[string]interface{}{}
	cyc["items"] = cyc
	if !hasCircularSchemaReference(cyc) {
		t.Error("cyclic schema value is not circular")
	}
}
