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

// More provider-utils and ai files whose TS units have no Go function (searched
// by the TS name and by synonyms under pkg/: none does the same job), and
// units that exist only as unexported Go functions (needs-area-hook).
func init() {
	zod := "zod3-to-json-schema converter (TS zod v3 schema definitions); Go has no zod and no port of this converter"
	no := func(pkg, file string, units map[string]string) {
		pureFiles = append(pureFiles, pureFile{Pkg: pkg, TestFile: file, Spec: PureSpec{NoGo: units}})
	}
	no("provider-utils", "src/add-additional-properties-to-json-schema.test.ts", map[string]string{"addAdditionalPropertiesToJsonSchema": "no Go function adds additionalProperties:false recursively to a JSON schema"})
	no("ai", "src/prompt/data-content.test.ts", map[string]string{
		"convertDataContentToBase64String": "TS DataContent (string | Uint8Array | ArrayBuffer | Buffer) conversion; Go has typed FileData instead, no equivalent function",
		"convertDataContentToUint8Array":   "TS DataContent conversion; no Go equivalent function",
	})
	no("provider-utils", "src/parse-json.test.ts", map[string]string{
		"parseJSON":      "parseJSON with schema validation and TS error classes; no Go function",
		"safeParseJSON":  "safeParseJSON with schema validation; no Go function",
		"isParsableJson": "isParsableJson; no Go function",
	})
	no("provider-utils", "src/to-json-schema/zod3-to-json-schema/parsers/number.test.ts", map[string]string{"parseNumberDef": zod, "getRefs": zod})
	no("provider-utils", "src/to-json-schema/zod3-to-json-schema/parsers/native-enum.test.ts", map[string]string{"parseNativeEnumDef": zod, "getRefs": zod})
	no("provider-utils", "src/to-json-schema/zod3-to-json-schema/parsers/date.test.ts", map[string]string{"parseDateDef": zod, "getRefs": zod})
	no("provider-utils", "src/to-json-schema/zod3-to-json-schema/parsers/bigint.test.ts", map[string]string{"parseBigintDef": zod, "getRefs": zod})
	no("ai", "src/util/split-array.test.ts", map[string]string{"splitArray": "no Go function splits a slice into chunks of a size"})
	no("ai", "src/util/get-own.test.ts", map[string]string{"getOwn": "getOwn (own-property read on a JS object); no Go meaning"})
	no("provider-utils", "src/remove-undefined-entries.test.ts", map[string]string{"removeUndefinedEntries": "removeUndefinedEntries (drop undefined values of a JS record); Go maps have no undefined"})
	no("provider-utils", "src/is-json-serializable.test.ts", map[string]string{"isJSONSerializable": "isJSONSerializable over JS values; no Go function"})
	no("ai", "src/prompt/standardize-prompt.test.ts", map[string]string{"standardizePrompt": "standardizePrompt; Go only has validateStandardizedPromptInput (pkg/ai/instructions.go), which validates and does not return the standardized prompt"})
	no("ai", "src/util/merge-abort-signals.test.ts", map[string]string{"mergeAbortSignals": "AbortSignal merging; Go uses context.Context"})
	no("ai", "src/prompt/prepare-language-model-call-options.test.ts", map[string]string{"prepareLanguageModelCallOptions": "no Go function validates and returns call options as one step"})
	no("provider-utils", "src/is-provider-reference.test.ts", map[string]string{"isProviderReference": "isProviderReference (type guard on a JS value); Go has the typed ProviderReference"})
	no("provider-utils", "src/resolve.test.ts", map[string]string{"resolve": "resolve of a value, promise or function; no Go function"})

	hook := func(pkg, file string, units map[string]string) {
		pureFiles = append(pureFiles, pureFile{Pkg: pkg, TestFile: file, Spec: PureSpec{NeedsHook: units}})
	}
	hook("ai", "src/util/get-potential-start-index.test.ts", map[string]string{"getPotentialStartIndex": "pkg/middleware.getPotentialStartIndex is unexported"})
	hook("ai", "src/generate-text/calculate-tokens-per-second.test.ts", map[string]string{"calculateTokensPerSecond": "pkg/ai.calculateTokensPerSecond (performance.go) is unexported"})
	hook("ai", "src/util/canonical-hash.test.ts", map[string]string{
		"canonicalJSON": "pkg/ai.canonicalJSON (tool_approval_signature.go) is unexported",
		"hashCanonical": "pkg/ai.hashCanonical (tool_approval_signature.go) is unexported",
	})
}
