package moonshot

// SupportsStructuredOutputs reports whether native json_schema response
// format is supported for modelID. Mirrors TS getModelStructuredOutputSupport
// in moonshotai-provider.ts: all known Moonshot models support structured
// output, and future IDs inherit that support instead of depending on a
// specific family name (TS #22497).
func SupportsStructuredOutputs(modelID string) bool {
	// TS requestConfig.language.supportsStructuredOutputs is true in every row,
	// listed or not (6ac3b8e2c9 / 45ddf7d244).
	return true
}
