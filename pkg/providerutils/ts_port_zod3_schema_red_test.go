//go:build tsportred

package providerutils_test

import "testing"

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
