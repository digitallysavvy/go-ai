//go:build tsportred

package providerutils_test

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type tsPortStrLenMinMax struct {
	V string `json:"v" validate:"min=20,max=25,len=15"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to use length with min and max constraints
// Red under tag tsportred (reported, not fixed): TS lets the later .length(15)
// overwrite maxLength only and keeps minLength 20 (an unsatisfiable schema);
// SchemaFor lets len override both bounds ({minLength:15,maxLength:15}).
func TestTSPortZod3StringLengthWithMinAndMax(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrLenMinMax](t), "v"), `{"type":"string","minLength":20,"maxLength":15}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/zod3-to-json-schema.test.ts :: zod3-to-json-schema > should return the schema directly in the root if no name is passed
// Go idiom: z.any() is interface{}; the schema is the empty JSON Schema (any
// value). The TS "$schema" member is not asserted.
// Red under tag tsportred (reported, not fixed): SchemaFor[any]() marshals as
// {"type":"object"} where TS gives {} (any value).
func TestTSPortZod3AnyAtRoot(t *testing.T) {
	data, ok, err := schema.MarshalSchema(ai.SchemaFor[any]())
	if err != nil || !ok {
		t.Fatalf("MarshalSchema = %s, %v, %v", data, ok, err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("schema = %s, want {}", data)
	}
}
