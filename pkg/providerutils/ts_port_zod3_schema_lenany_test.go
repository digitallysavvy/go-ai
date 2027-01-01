package providerutils_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type tsPortStrLenMinMax struct {
	V string `json:"v" validate:"min=20,max=25,len=15"`
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to use length with min and max constraints
// TS lets the later .length(15) overwrite maxLength only and keeps minLength 20
// (an unsatisfiable schema); SchemaFor intersects len with min and max the
// same way.
func TestTSPortZod3StringLengthWithMinAndMax(t *testing.T) {
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[tsPortStrLenMinMax](t), "v"), `{"type":"string","minLength":20,"maxLength":15}`)
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/zod3-to-json-schema.test.ts :: zod3-to-json-schema > should return the schema directly in the root if no name is passed
// Go idiom: z.any() is interface{}. The schema is exactly the TS value: the
// draft-07 "$schema" member and nothing else (any JSON value).
func TestTSPortZod3AnyAtRoot(t *testing.T) {
	data, ok, err := schema.MarshalSchema(ai.SchemaFor[any]())
	if err != nil || !ok {
		t.Fatalf("MarshalSchema = %s, %v, %v", data, ok, err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"$schema": "http://json-schema.org/draft-07/schema#"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("schema = %s, want {\"$schema\": draft-07} only", data)
	}
}
