package tsrec

// Files of provider-utils whose TS units have no Go counterpart (searched
// under pkg/: no function with that job; the reasons name the TS unit).
func init() {
	zod3 := "zod3-to-json-schema converter (TS zod v3 schema definitions); Go has no zod and no port of this converter"
	pureFiles = append(pureFiles,
		pureFile{Pkg: "provider-utils", TestFile: "src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts", Spec: PureSpec{NoGo: map[string]string{
			"parseStringDef": zod3,
			"getRefs":        zod3,
		}}},
		pureFile{Pkg: "provider-utils", TestFile: "src/schema.test.ts", Spec: PureSpec{NoGo: map[string]string{
			"asSchema":                            "asSchema over zod / standard-schema objects; Go has no counterpart (pkg/schema validates plain JSON Schema maps)",
			"zodSchema":                           "zodSchema (zod v3/v4 to JSON Schema); Go has no zod",
			"addAdditionalPropertiesToJsonSchema": "addAdditionalPropertiesToJsonSchema; no Go function adds additionalProperties:false recursively",
			"safeParseJSON":                       "safeParseJSON with a Schema (validate function); Go has no counterpart",
			"getErrorMessage":                     "getErrorMessage of @ai-sdk/provider (string / Error.toString / JSON.stringify); no Go counterpart",
		}}},
	)
}
