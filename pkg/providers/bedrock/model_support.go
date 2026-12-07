package bedrock

import "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"

// isAnthropicModelID reports whether modelID (optionally combined with an
// explicit ModelFamily setting and a reasoning budget) identifies an
// Anthropic Claude model on Bedrock. Ports TS
// amazon-bedrock-anthropic-model-support.ts#isAnthropicModel: a listed ID
// answers from its matrix row, any other ID from the fallback derived from
// the ID (modelcatalog, TS da02251aa0).
func isAnthropicModelID(modelID, modelFamily string, reasoningBudgetTokens *int) bool {
	claude := modelcatalog.LanguageModel(modelID).Claude
	return modelFamily == "anthropic" ||
		claude == modelcatalog.ClaudeYes ||
		(claude == modelcatalog.ClaudeUnknown && reasoningBudgetTokens != nil)
}

// Bedrock validates its own Messages schema. Each Claude row of the matrix
// declares whether Bedrock accepts strict tools and native structured output
// for it; non-Claude models, opaque inference profile IDs and legacy Claude
// IDs are not restricted, and an unlisted Claude ID is looked up by name
// (TS #22487, da02251aa0).

// bedrockSupportsStrictTools reports whether modelID supports the `strict`
// tool flag on Bedrock's Converse API (TS supportsStrictTools).
func bedrockSupportsStrictTools(modelID string) bool {
	return modelcatalog.LanguageModel(modelID).StrictTools
}

// bedrockSupportsNativeStructuredOutput reports whether modelID reliably
// supports native structured output (output_config.format) on Bedrock (TS
// supportsNativeStructuredOutput).
func bedrockSupportsNativeStructuredOutput(modelID string) bool {
	return modelcatalog.LanguageModel(modelID).NativeStructuredOutput
}
