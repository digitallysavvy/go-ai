package anthropic

import "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"

// This file mirrors amazon-bedrock-anthropic-model-support.ts (TS
// da02251aa0): Bedrock validates its own Messages schema, and each Claude row
// of the language model matrix declares whether Bedrock accepts strict tools
// and native structured output for it. Non-Claude models, opaque inference
// profile IDs and legacy Claude IDs are not restricted; an unlisted Claude ID
// is looked up by name (TS #22487).

// supportsStrictTools reports whether Bedrock accepts tool.strict for modelID.
func supportsStrictTools(modelID string) bool {
	return modelcatalog.LanguageModel(modelID).StrictTools
}

// supportsNativeStructuredOutput reports whether Bedrock reliably supports
// output_config.format for modelID.
func supportsNativeStructuredOutput(modelID string) bool {
	return modelcatalog.LanguageModel(modelID).NativeStructuredOutput
}
