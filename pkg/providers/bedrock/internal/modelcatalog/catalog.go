package modelcatalog

import (
	"regexp"
	"strings"
)

// claudeStructuredOutput is the TS ClaudeStructuredOutput pair.
type claudeStructuredOutput struct{ strictTools, nativeStructuredOutput bool }

var (
	strictToolsAndNativeOutput  = claudeStructuredOutput{true, true}
	strictToolsOnly             = claudeStructuredOutput{true, false}
	noStrictToolsOrNativeOutput = claudeStructuredOutput{false, false}
)

// unlistedClaudeStructuredOutput lists Claude models by name, for unlisted IDs
// that name one of them with another regional prefix, release date, or
// Bedrock revision (TS unlistedClaudeStructuredOutput).
var unlistedClaudeStructuredOutput = map[string]claudeStructuredOutput{
	"claude-opus-4":     strictToolsAndNativeOutput,
	"claude-sonnet-4":   strictToolsAndNativeOutput,
	"claude-opus-4-1":   strictToolsAndNativeOutput,
	"claude-opus-4-5":   strictToolsAndNativeOutput,
	"claude-sonnet-4-5": strictToolsAndNativeOutput,
	"claude-haiku-4-5":  strictToolsOnly,
	"claude-opus-4-6":   strictToolsAndNativeOutput,
	"claude-sonnet-4-6": strictToolsOnly,
	"claude-opus-4-7":   noStrictToolsOrNativeOutput,
	"claude-opus-4-8":   noStrictToolsOrNativeOutput,
	"claude-opus-5":     strictToolsAndNativeOutput,
	"claude-sonnet-5":   strictToolsAndNativeOutput,
	"claude-opus-5-5":   strictToolsAndNativeOutput,
	"claude-sonnet-5-5": strictToolsAndNativeOutput,
	"claude-haiku-5-5":  strictToolsAndNativeOutput,
	"claude-fable-5":    noStrictToolsOrNativeOutput,
	"claude-fable-5-1":  noStrictToolsOrNativeOutput,
	"claude-fable-5-2":  noStrictToolsOrNativeOutput,
}

// The TS regexes end in a lookahead, (?=[-.:]|$) or (?=[:.]|$), which RE2 has
// not; a consumed group at the end matches the same IDs and the captured part
// is the same.
var (
	// /claude-(?:instant|v?2|3)(?=[-.:]|$)/
	legacyClaudeStructuredPattern = regexp.MustCompile(`claude-(?:instant|v?2|3)(?:[-.:]|$)`)
	// /claude-(?:instant|v?2|3-(?:5-)?(?:haiku|sonnet|opus))(?=[-.:]|$)/
	legacyClaudeThinkingPattern = regexp.MustCompile(`claude-(?:instant|v?2|3-(?:5-)?(?:haiku|sonnet|opus))(?:[-.:]|$)`)
	// /claude-[a-z]+-4-\d{1,2}(?=[-.:]|$)/
	claude4MinorPattern = regexp.MustCompile(`(claude-[a-z]+-4-\d{1,2})(?:[-.:]|$)`)
	// /(claude-[a-z]+-\d+(?:-\d{1,2})?)(?:-\d{8})?(?:-v\d+)?(?=[:.]|$)/
	claudeAliasPattern = regexp.MustCompile(`(claude-[a-z]+-\d+(?:-\d{1,2})?)(?:-\d{8})?(?:-v\d+)?(?:[:.]|$)`)
	// /^(?:[^.]+\.)?(openai\..+)$/ ('.' excludes the JS line terminators)
	openAIModelIDPattern = regexp.MustCompile(`^(?:[^.]+\.)?(openai\.[^\n\r\x{2028}\x{2029}]+)$`)
)

func unlistedClaudeStructuredOutputFor(modelID string) claudeStructuredOutput {
	// Bedrock does not restrict non-Claude models, opaque inference profiles,
	// and legacy Claude IDs.
	if !strings.Contains(modelID, "claude-") || legacyClaudeStructuredPattern.MatchString(modelID) {
		return strictToolsAndNativeOutput
	}
	// Normalize regional/provider prefixes, release dates, and Bedrock
	// revisions. Claude 4 minor-version IDs historically accept additional
	// suffixes; other aliases must end at a version, release date, or Bedrock
	// revision.
	canonical := ""
	if m := claude4MinorPattern.FindStringSubmatch(modelID); m != nil {
		canonical = m[1]
	} else if m := claudeAliasPattern.FindStringSubmatch(modelID); m != nil {
		canonical = m[1]
	}
	if v, ok := unlistedClaudeStructuredOutput[canonical]; canonical != "" && ok {
		return v
	}
	return noStrictToolsOrNativeOutput
}

// unlistedClaudeRow is TS getUnlistedClaudeCells: the Anthropic provider
// resolves the Bedrock model ID with its own fallback for unlisted IDs.
func unlistedClaudeRow(modelID string) LanguageModelRow {
	structured := unlistedClaudeStructuredOutputFor(modelID)
	return LanguageModelRow{
		Claude:                 ClaudeYes,
		AnthropicModelID:       modelID,
		StrictTools:            structured.strictTools,
		NativeStructuredOutput: structured.nativeStructuredOutput,
		ThinkingField:          !legacyClaudeThinkingPattern.MatchString(modelID),
	}
}

// unlistedLanguageModelRow is TS getUnlistedLanguageModelRow: the fallback
// for language model IDs that are not listed in the matrix, such as regional
// and global inference profiles, ARNs, and new models.
func unlistedLanguageModelRow(modelID string) LanguageModelRow {
	var row LanguageModelRow
	if strings.Contains(modelID, "anthropic") {
		row = unlistedClaudeRow(modelID)
	} else {
		openAIModelID := ""
		if m := openAIModelIDPattern.FindStringSubmatch(modelID); m != nil {
			openAIModelID = m[1]
		}
		openAIGptOss := strings.HasPrefix(openAIModelID, "openai.gpt-oss-")

		row.Claude = ClaudeNo
		if strings.Contains(modelID, ":application-inference-profile/") {
			row.Claude = ClaudeUnknown
		}
		switch {
		case openAIModelID != "" && openAIGptOss:
			row.ReasoningEffort = EffortReasoningUnderscoreEffort
		case openAIModelID != "":
			row.ReasoningEffort = EffortReasoningDotEffort
		case strings.Contains(modelID, "amazon.nova-2-lite-v1:0"):
			row.ReasoningEffort = EffortReasoningConfig
		default:
			row.ReasoningEffort = EffortUnknown
		}
		switch {
		case openAIModelID == "":
			row.RejectedSettings = nil
		case openAIGptOss:
			row.RejectedSettings = []string{SettingStopSequences}
		default:
			row.RejectedSettings = []string{SettingTemperature, SettingTopP, SettingStopSequences}
		}
		row.ToolCallIDFormat = ToolCallIDAny
		if strings.Contains(modelID, "mistral.") {
			row.ToolCallIDFormat = ToolCallIDMistral
		}
	}
	row.Image, row.ObjectGeneration, row.FunctionTools = CapUnknown, CapUnknown, ToolsUnknown
	return row
}

// LanguageModelConfig is the request configuration of a language model: TS
// getAmazonBedrockLanguageModelEntry(modelId).requestConfig.language plus the
// strict tools and native structured output cells of its capabilities.
type LanguageModelConfig struct {
	// Claude: ClaudeYes for a Claude model, ClaudeUnknown for an application
	// inference profile.
	Claude ClaudeKind
	// AnthropicModelID is the model ID in the Anthropic provider that this
	// model extends.
	AnthropicModelID string
	// ThinkingField: the model accepts the thinking field (Claude 3.5 and
	// earlier reject it).
	ThinkingField bool
	// StrictTools: Bedrock accepts strict on the tools of this model.
	StrictTools bool
	// NativeStructuredOutput: Bedrock accepts native structured output.
	NativeStructuredOutput bool
	ReasoningEffort        ReasoningEffortField
	RejectedSettings       []string
	ToolCallIDFormat       string
}

// claudeConverseCells is the request behavior of a Claude model for the cells
// that only other models declare: nothing is rejected or normalized.
var claudeConverseCells = LanguageModelRow{
	ReasoningEffort:  EffortUnknown,
	RejectedSettings: nil,
	ToolCallIDFormat: ToolCallIDAny,
}

// LanguageModel returns the request configuration of a language model ID: the
// row of a listed ID, or the fallback derived from the ID (TS
// getAmazonBedrockLanguageModelEntry + createLanguageModelEntry).
func LanguageModel(modelID string) LanguageModelConfig {
	row, listed := languageModelRows[modelID]
	if !listed {
		row = unlistedLanguageModelRow(modelID)
	}
	// A row of another model has no Claude cells. They are still needed when
	// the modelFamily 'anthropic' provider setting treats the model as a
	// Claude model, and are then resolved like those of an unlisted model ID.
	claude := row
	converse := claudeConverseCells
	if row.Claude != ClaudeYes {
		claude = unlistedClaudeRow(modelID)
		converse = row
	}
	return LanguageModelConfig{
		Claude:                 row.Claude,
		AnthropicModelID:       claude.AnthropicModelID,
		ThinkingField:          claude.ThinkingField,
		StrictTools:            claude.StrictTools,
		NativeStructuredOutput: claude.NativeStructuredOutput,
		ReasoningEffort:        converse.ReasoningEffort,
		RejectedSettings:       converse.RejectedSettings,
		ToolCallIDFormat:       converse.ToolCallIDFormat,
	}
}

// RejectsSetting reports whether the model rejects a call setting.
func (c LanguageModelConfig) RejectsSetting(setting string) bool {
	for _, s := range c.RejectedSettings {
		if s == setting {
			return true
		}
	}
	return false
}

// Embedding model families.
const (
	EmbeddingFamilyTitan  = "titan"
	EmbeddingFamilyNova   = "nova"
	EmbeddingFamilyCohere = "cohere"
)

// EmbeddingModelRow is one row of the embedding model matrix.
type EmbeddingModelRow struct {
	Family            string
	DefaultDimensions int
	CustomDimensions  bool
}

// embeddingModelRows is TS embeddingModelDefinitions.
var embeddingModelRows = map[string]EmbeddingModelRow{
	"amazon.titan-embed-text-v1":   {Family: "titan", DefaultDimensions: 1536, CustomDimensions: false},
	"amazon.titan-embed-text-v2:0": {Family: "titan", DefaultDimensions: 1024, CustomDimensions: true},
	"amazon.nova-embed-text-v2:0":  {Family: "nova", DefaultDimensions: 1024, CustomDimensions: true},
	"cohere.embed-english-v3":      {Family: "cohere", DefaultDimensions: 1024, CustomDimensions: false},
	"cohere.embed-multilingual-v3": {Family: "cohere", DefaultDimensions: 1024, CustomDimensions: false},
	"cohere.embed-v4:0":            {Family: "cohere", DefaultDimensions: 1536, CustomDimensions: true},
}

// EmbeddingFamily returns the family of a listed embedding model ID from its
// row. For every other model ID, the family is derived from the model ID (TS
// getAmazonBedrockEmbeddingModelFamily).
func EmbeddingFamily(modelID string) string {
	if row, ok := embeddingModelRows[modelID]; ok {
		return row.Family
	}
	switch {
	case strings.Contains(modelID, "amazon.nova-") && strings.Contains(modelID, "embed"):
		return EmbeddingFamilyNova
	case strings.Contains(modelID, "cohere.embed-"):
		return EmbeddingFamilyCohere
	default:
		return EmbeddingFamilyTitan
	}
}

// Mantle routes.
const (
	MantleRouteOpenAIV1 = "openai/v1"
	MantleRouteV1       = "v1"
)

// MantleModelRow is one row of the Mantle model matrix. Every model has Chat
// Completions.
type MantleModelRow struct {
	// Responses: also available on the Responses API.
	Responses bool
	// Route is the path of the endpoint that serves the model.
	Route string
}

// mantleModelRows is TS mantleModelDefinitions.
var mantleModelRows = map[string]MantleModelRow{
	"openai.gpt-oss-20b":            {Responses: true, Route: "v1"},
	"openai.gpt-oss-120b":           {Responses: true, Route: "v1"},
	"openai.gpt-oss-safeguard-20b":  {Responses: false, Route: "v1"},
	"openai.gpt-oss-safeguard-120b": {Responses: false, Route: "v1"},
}

// MantleRoute returns the route of a listed Mantle model ID from its row. For
// every other model ID, the route is derived from the model ID (TS
// getAmazonBedrockMantleRoute: /^(?:openai\.gpt-(?!oss-)|google\.gemma-4|xai\.)/).
func MantleRoute(modelID string) string {
	if row, ok := mantleModelRows[modelID]; ok {
		return row.Route
	}
	if (strings.HasPrefix(modelID, "openai.gpt-") && !strings.HasPrefix(modelID, "openai.gpt-oss-")) ||
		strings.HasPrefix(modelID, "google.gemma-4") || strings.HasPrefix(modelID, "xai.") {
		return MantleRouteOpenAIV1
	}
	return MantleRouteV1
}

// ListedLanguageModelIDs returns the IDs of the language model matrix (TS
// keyof languageModelDefinitions) as a set.
func ListedLanguageModelIDs() map[string]struct{} {
	ids := make(map[string]struct{}, len(languageModelRows))
	for id := range languageModelRows {
		ids[id] = struct{}{}
	}
	return ids
}
