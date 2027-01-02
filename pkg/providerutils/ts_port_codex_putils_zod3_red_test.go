//go:build tsportred

package providerutils_test

import (
	"math/big"
	"testing"
)

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/bigint.test.ts :: bigint > should be possible to use bigint
func TestCodexPutilsZod3RedBigInt(t *testing.T) {
	type input struct {
		V big.Int `json:"v"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"integer","format":"int64"}`)
}
