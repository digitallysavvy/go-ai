package alibaba

// supportsJsonSchemaOutput reports whether modelID supports Alibaba's native
// JSON Schema response_format mode, mirroring the TypeScript SDK's catalog row
// cell jsonSchema (listed IDs) and its prefix rule for unlisted IDs such as
// dated snapshots (6ac3b8e2c9). The prefixes are in
// unlistedJSONSchemaModelPrefixes.
// https://www.alibabacloud.com/help/en/model-studio/qwen-structured-output#supported-models
func supportsJsonSchemaOutput(modelID string) bool {
	return getLanguageModelRow(modelID).jsonSchema
}
