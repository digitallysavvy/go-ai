// Package modelcatalog is the Go port of the language, embedding and Mantle
// model matrices of TS amazon-bedrock-model-catalog.ts (TS da02251aa0): each
// listed model ID is one row, and every other ID (regional and global
// inference profiles, ARNs, new models) falls back to cells derived from the
// model ID. The tables are hand-ported; a differential test compares every
// row with the TS source when the TS checkout is present.
//
// It is shared by pkg/providers/bedrock, bedrock/anthropic and bedrock/mantle.
package modelcatalog

// Capability is a TS ModelCapability cell: true, false or 'unknown'.
type Capability string

// Capability values.
const (
	CapTrue    Capability = "true"
	CapFalse   Capability = "false"
	CapUnknown Capability = "unknown"
)

// FunctionTools is the TS functionTools cell: 'unknown', false, [] (calls
// function tools) or ['streaming'] (also in a streamed response).
type FunctionTools string

// FunctionTools values.
const (
	ToolsUnknown   FunctionTools = "unknown"
	ToolsFalse     FunctionTools = "false"
	ToolsOnly      FunctionTools = "[]"
	ToolsStreaming FunctionTools = "['streaming']"
)

// ClaudeKind is the TS claude cell. ClaudeYes: a Claude model. ClaudeNo: not
// a Claude model. ClaudeUnknown: an application inference profile, which does
// not name its model; it is treated as a Claude model when a reasoning budget
// is set.
type ClaudeKind int

// ClaudeKind values.
const (
	ClaudeNo ClaudeKind = iota
	ClaudeYes
	ClaudeUnknown
)

// ReasoningEffortField is the request field that carries a reasoning effort.
type ReasoningEffortField string

// ReasoningEffortField values (TS AmazonBedrockReasoningEffortField).
const (
	// EffortReasoningDotEffort is a nested reasoning.effort, with any effort.
	EffortReasoningDotEffort ReasoningEffortField = "reasoning.effort"
	// EffortReasoningUnderscoreEffort is a flat reasoning_effort of low, medium or high.
	EffortReasoningUnderscoreEffort ReasoningEffortField = "reasoning_effort"
	// EffortReasoningConfig is reasoningConfig.maxReasoningEffort of low,
	// medium or high; reasoning is off unless an effort is sent.
	EffortReasoningConfig ReasoningEffortField = "reasoningConfig"
	// EffortUnknown: it is not known whether the model reasons.
	EffortUnknown ReasoningEffortField = "unknown"
)

// Setting names a call setting that a model rejects on the Converse API.
const (
	SettingTemperature   = "temperature"
	SettingTopP          = "topP"
	SettingStopSequences = "stopSequences"
)

// Tool call ID formats.
const (
	ToolCallIDAny     = "any"
	ToolCallIDMistral = "mistral"
)

// LanguageModelRow is one row of the language model matrix: a Claude row has
// the Claude cells only, any other row has the Converse cells only.
type LanguageModelRow struct {
	Image            Capability
	ObjectGeneration Capability
	FunctionTools    FunctionTools

	Claude ClaudeKind

	// Claude cells (Claude == ClaudeYes).
	AnthropicModelID       string
	StrictTools            bool
	NativeStructuredOutput bool
	ThinkingField          bool

	// Converse cells (Claude != ClaudeYes).
	ReasoningEffort  ReasoningEffortField
	RejectedSettings []string
	ToolCallIDFormat string
}

func claudeRow(image, objectGeneration Capability, tools FunctionTools, anthropicModelID string, strictTools, nativeStructuredOutput, thinkingField bool) LanguageModelRow {
	return LanguageModelRow{
		Image: image, ObjectGeneration: objectGeneration, FunctionTools: tools,
		Claude: ClaudeYes, AnthropicModelID: anthropicModelID,
		StrictTools: strictTools, NativeStructuredOutput: nativeStructuredOutput, ThinkingField: thinkingField,
	}
}

func converseRow(image, objectGeneration Capability, tools FunctionTools, effort ReasoningEffortField, rejected []string, toolCallIDFormat string) LanguageModelRow {
	return LanguageModelRow{
		Image: image, ObjectGeneration: objectGeneration, FunctionTools: tools,
		Claude: ClaudeNo, ReasoningEffort: effort, RejectedSettings: rejected, ToolCallIDFormat: toolCallIDFormat,
	}
}

func rejects(settings ...string) []string { return settings }

// languageModelRows is the language model matrix (TS languageModelDefinitions):
// model IDs by capability. To add a model, add a row and fill in every column.
var languageModelRows = map[string]LanguageModelRow{
	"amazon.titan-tg1-large":                       converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"amazon.titan-text-express-v1":                 converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"anthropic.claude-v2":                          claudeRow(CapFalse, CapFalse, ToolsFalse, "claude-2.0", true, true, false),
	"anthropic.claude-v2:1":                        claudeRow(CapFalse, CapFalse, ToolsFalse, "claude-2.1", true, true, false),
	"anthropic.claude-instant-v1":                  claudeRow(CapFalse, CapFalse, ToolsFalse, "claude-instant-1.2", true, true, false),
	"anthropic.claude-sonnet-5":                    claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-5", true, true, true),
	"anthropic.claude-sonnet-5-5":                  claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-5-5", true, true, true),
	"anthropic.claude-haiku-5-5":                   claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-haiku-5-5", true, true, true),
	"anthropic.claude-fable-5":                     claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5", false, false, true),
	"anthropic.claude-fable-5-1":                   claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-1", false, false, true),
	"anthropic.claude-fable-5-2":                   claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-2", false, false, true),
	"anthropic.claude-opus-5":                      claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-5", true, true, true),
	"anthropic.claude-opus-5-5":                    claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-5-5", true, true, true),
	"anthropic.claude-opus-4-8":                    claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-8", false, false, true),
	"anthropic.claude-opus-4-7":                    claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-7", false, false, true),
	"anthropic.claude-opus-4-6-v1":                 claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-6", true, true, true),
	"anthropic.claude-sonnet-4-6-v1":               claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-4-6", true, false, true),
	"anthropic.claude-opus-4-5-20251101-v1:0":      claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-5-20251101", true, true, true),
	"anthropic.claude-haiku-4-5-20251001-v1:0":     claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-haiku-4-5-20251001", true, false, true),
	"anthropic.claude-sonnet-4-5-20250929-v1:0":    claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-sonnet-4-5-20250929", true, true, true),
	"anthropic.claude-sonnet-4-20250514-v1:0":      claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-sonnet-4-20250514", true, true, true),
	"anthropic.claude-opus-4-20250514-v1:0":        claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-opus-4-20250514", true, true, true),
	"anthropic.claude-opus-4-1-20250805-v1:0":      claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-opus-4-1-20250805", true, true, true),
	"anthropic.claude-3-7-sonnet-20250219-v1:0":    claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-3-7-sonnet-20250219", true, true, true),
	"anthropic.claude-3-5-sonnet-20240620-v1:0":    claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-5-sonnet-20240620", true, true, false),
	"anthropic.claude-3-5-sonnet-20241022-v2:0":    claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-5-sonnet-20241022", true, true, false),
	"anthropic.claude-3-5-haiku-20241022-v1:0":     claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-3-5-haiku-20241022", true, true, false),
	"anthropic.claude-3-sonnet-20240229-v1:0":      claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-sonnet-20240229", true, true, false),
	"anthropic.claude-3-haiku-20240307-v1:0":       claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-haiku-20240307", true, true, false),
	"anthropic.claude-3-opus-20240229-v1:0":        claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-opus-20240229", true, true, false),
	"cohere.command-text-v14":                      converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"cohere.command-light-text-v14":                converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"cohere.command-r-v1:0":                        converseRow(CapFalse, CapFalse, ToolsOnly, EffortUnknown, nil, "any"),
	"cohere.command-r-plus-v1:0":                   converseRow(CapFalse, CapFalse, ToolsOnly, EffortUnknown, nil, "any"),
	"meta.llama3-70b-instruct-v1:0":                converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-8b-instruct-v1:0":                 converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-1-405b-instruct-v1:0":             converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-1-70b-instruct-v1:0":              converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-1-8b-instruct-v1:0":               converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-2-11b-instruct-v1:0":              converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-2-1b-instruct-v1:0":               converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-2-3b-instruct-v1:0":               converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"meta.llama3-2-90b-instruct-v1:0":              converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"mistral.mistral-7b-instruct-v0:2":             converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "mistral"),
	"mistral.mixtral-8x7b-instruct-v0:1":           converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "mistral"),
	"mistral.mistral-large-2402-v1:0":              converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "mistral"),
	"mistral.mistral-small-2402-v1:0":              converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "mistral"),
	"openai.gpt-oss-120b-1:0":                      converseRow(CapFalse, CapTrue, ToolsStreaming, EffortReasoningUnderscoreEffort, rejects("stopSequences"), "any"),
	"openai.gpt-oss-20b-1:0":                       converseRow(CapFalse, CapTrue, ToolsStreaming, EffortReasoningUnderscoreEffort, rejects("stopSequences"), "any"),
	"amazon.titan-text-lite-v1":                    converseRow(CapFalse, CapFalse, ToolsFalse, EffortUnknown, nil, "any"),
	"us.amazon.nova-premier-v1:0":                  converseRow(CapTrue, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.amazon.nova-pro-v1:0":                      converseRow(CapTrue, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.amazon.nova-micro-v1:0":                    converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.amazon.nova-lite-v1:0":                     converseRow(CapTrue, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.anthropic.claude-3-sonnet-20240229-v1:0":   claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-sonnet-20240229", true, true, false),
	"us.anthropic.claude-3-opus-20240229-v1:0":     claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-opus-20240229", true, true, false),
	"us.anthropic.claude-3-haiku-20240307-v1:0":    claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-haiku-20240307", true, true, false),
	"us.anthropic.claude-3-5-sonnet-20240620-v1:0": claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-5-sonnet-20240620", true, true, false),
	"us.anthropic.claude-3-5-haiku-20241022-v1:0":  claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-3-5-haiku-20241022", true, true, false),
	"us.anthropic.claude-3-5-sonnet-20241022-v2:0": claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-3-5-sonnet-20241022", true, true, false),
	"us.anthropic.claude-3-7-sonnet-20250219-v1:0": claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-3-7-sonnet-20250219", true, true, true),
	"us.anthropic.claude-sonnet-5":                 claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-5", true, true, true),
	"us.anthropic.claude-sonnet-5-5":               claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-5-5", true, true, true),
	"us.anthropic.claude-haiku-5-5":                claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-haiku-5-5", true, true, true),
	"us.anthropic.claude-fable-5":                  claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5", false, false, true),
	"us.anthropic.claude-fable-5-1":                claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-1", false, false, true),
	"us.anthropic.claude-fable-5-2":                claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-2", false, false, true),
	"us.anthropic.claude-opus-5":                   claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-5", true, true, true),
	"us.anthropic.claude-opus-5-5":                 claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-5-5", true, true, true),
	"us.anthropic.claude-opus-4-8":                 claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-8", false, false, true),
	"us.anthropic.claude-opus-4-7":                 claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-7", false, false, true),
	"us.anthropic.claude-opus-4-6-v1":              claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-6", true, true, true),
	"us.anthropic.claude-sonnet-4-6-v1":            claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-sonnet-4-6", true, false, true),
	"us.anthropic.claude-opus-4-5-20251101-v1:0":   claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-opus-4-5-20251101", true, true, true),
	"us.anthropic.claude-sonnet-4-5-20250929-v1:0": claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-sonnet-4-5-20250929", true, true, true),
	"us.anthropic.claude-sonnet-4-20250514-v1:0":   claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-sonnet-4-20250514", true, true, true),
	"us.anthropic.claude-opus-4-20250514-v1:0":     claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-opus-4-20250514", true, true, true),
	"us.anthropic.claude-opus-4-1-20250805-v1:0":   claudeRow(CapTrue, CapTrue, ToolsStreaming, "claude-opus-4-1-20250805", true, true, true),
	"us.anthropic.claude-haiku-4-5-20251001-v1:0":  claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-haiku-4-5-20251001", true, false, true),
	"global.anthropic.claude-fable-5-1":            claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-1", false, false, true),
	"global.anthropic.claude-fable-5-2":            claudeRow(CapUnknown, CapUnknown, ToolsUnknown, "claude-fable-5-2", false, false, true),
	"us.meta.llama3-2-11b-instruct-v1:0":           converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-2-3b-instruct-v1:0":            converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-2-90b-instruct-v1:0":           converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-2-1b-instruct-v1:0":            converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-1-8b-instruct-v1:0":            converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-1-70b-instruct-v1:0":           converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama3-3-70b-instruct-v1:0":           converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.deepseek.r1-v1:0":                          converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.mistral.pixtral-large-2502-v1:0":           converseRow(CapTrue, CapTrue, ToolsStreaming, EffortUnknown, nil, "mistral"),
	"us.meta.llama4-scout-17b-instruct-v1:0":       converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"us.meta.llama4-maverick-17b-instruct-v1:0":    converseRow(CapFalse, CapTrue, ToolsStreaming, EffortUnknown, nil, "any"),
	"amazon.nova-2-lite-v1:0":                      converseRow(CapUnknown, CapUnknown, ToolsUnknown, EffortReasoningConfig, nil, "any"),
}
