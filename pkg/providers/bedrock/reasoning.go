package bedrock

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Effort maps only list the supported levels; the shared helper rounds the
// other levels to the closest supported one (TS 61a315e333).

// bedrockReasoningEffortMap mirrors TS amazonBedrockReasoningEffortMap
// (xhigh is added for Anthropic models that support it).
func bedrockReasoningEffortMap() map[types.ReasoningLevel]string {
	return map[types.ReasoningLevel]string{
		types.ReasoningLow:    "low",
		types.ReasoningMedium: "medium",
		types.ReasoningHigh:   "high",
		types.ReasoningMax:    "max",
	}
}

// novaReasoningEffortMap mirrors TS amazonNovaReasoningEffortMap.
var novaReasoningEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningLow:    "low",
	types.ReasoningMedium: "medium",
	types.ReasoningHigh:   "high",
}

// openAIGptOssReasoningEffortMap mirrors TS openAIGptOssReasoningEffortMap.
var openAIGptOssReasoningEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningLow:    "low",
	types.ReasoningMedium: "medium",
	types.ReasoningHigh:   "high",
}

// openAIReasoningEffortMap mirrors TS openAIReasoningEffortMap: the efforts
// of other OpenAI models are not known, so reasoning values are sent as is.
var openAIReasoningEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningNone:    "none",
	types.ReasoningMinimal: "minimal",
	types.ReasoningLow:     "low",
	types.ReasoningMedium:  "medium",
	types.ReasoningHigh:    "high",
	types.ReasoningXHigh:   "xhigh",
	types.ReasoningMax:     "max",
}

// reasoningEffortMaps are the efforts accepted by each request field that
// carries the effort (TS reasoningEffortMaps). The efforts of other OpenAI
// models are not known, so reasoning values are sent as is.
func reasoningEffortMaps(field modelcatalog.ReasoningEffortField) map[types.ReasoningLevel]string {
	switch field {
	case modelcatalog.EffortReasoningDotEffort:
		return openAIReasoningEffortMap
	case modelcatalog.EffortReasoningUnderscoreEffort:
		return openAIGptOssReasoningEffortMap
	case modelcatalog.EffortReasoningConfig:
		return novaReasoningEffortMap
	default:
		return bedrockReasoningEffortMap()
	}
}

// resolveBedrockReasoningConfig ports TS resolveAmazonBedrockReasoningConfig:
// it derives a reasoningConfig from the top-level Reasoning call option while
// preserving any explicit amazonBedrock.reasoningConfig provider option on a
// field-by-field basis (an explicit maxReasoningEffort, budgetTokens or type
// always wins, and a field that is explicitly provided is never mapped, so it
// produces no mapping warning). Portable reasoning is only mapped to
// reasoningConfig for non-Anthropic models with known reasoning support
// (OpenAI models, Nova 2 Lite) or when the caller already supplied an
// explicit reasoningConfig; other models emit an "unsupported" warning. A
// disabled provider-option reasoningConfig is preserved without deriving
// effort or budget. Which field carries the effort, and whether the model
// reasons at all, is the reasoningEffort cell of the model's matrix row.
func resolveBedrockReasoningConfig(reasoning *types.ReasoningLevel, existing *ReasoningConfig, isAnthropic bool, modelID string, warnings *[]types.Warning) *ReasoningConfig {
	if !providerutils.IsCustomReasoning(reasoning) {
		return existing
	}

	result := &ReasoningConfig{}
	if existing != nil {
		*result = *existing
	}

	// Do not derive effort or budget from portable reasoning when thinking
	// is explicitly disabled.
	if existing != nil && existing.Type == "disabled" {
		result.MaxReasoningEffort = ""
		result.BudgetTokens = nil
		return result
	}

	level := *reasoning
	modelConfig := modelcatalog.LanguageModel(modelID)
	// Reasoning in the reasoningConfig field is off unless an effort is sent.
	isOffWithoutEffort := modelConfig.ReasoningEffort == modelcatalog.EffortReasoningConfig
	sendsPortableReasoning := modelConfig.ReasoningEffort != modelcatalog.EffortUnknown || existing != nil

	switch {
	case isAnthropic:
		caps := anthropic.GetModelCapabilities(modelConfig.AnthropicModelID)
		switch {
		case level == types.ReasoningNone:
			result = &ReasoningConfig{Type: "disabled"}
		case caps.SupportsAdaptiveThinking:
			if existing == nil || existing.MaxReasoningEffort == "" {
				effortMap := bedrockReasoningEffortMap()
				if caps.SupportsXHighEffort {
					effortMap[types.ReasoningXHigh] = "xhigh"
				}
				effort, _ := providerutils.MapReasoningToProviderEffort(&level, effortMap, nil, warnings)
				result.MaxReasoningEffort = effort
			}
			if result.Type == "" {
				result.Type = "adaptive"
			}
		default:
			if existing == nil || existing.BudgetTokens == nil {
				budget := providerutils.MapReasoningToProviderBudget(level, providerutils.ReasoningBudgetOptions{
					MaxOutputTokens:    caps.MaxOutputTokens,
					MaxReasoningBudget: caps.MaxOutputTokens,
				}, warnings)
				result.BudgetTokens = &budget
			}
			if result.Type == "" {
				result.Type = "enabled"
			}
		}
	case level == types.ReasoningNone && isOffWithoutEffort:
		// Reasoning is off unless a reasoning effort is sent, so there is
		// nothing to add.
	case sendsPortableReasoning:
		if existing == nil || existing.MaxReasoningEffort == "" {
			// OpenAI efforts such as "none" are sent as reasoning_effort even
			// though the reasoningConfig provider option does not accept them.
			effort, _ := providerutils.MapReasoningToProviderEffort(&level, reasoningEffortMaps(modelConfig.ReasoningEffort), nil, warnings)
			result.MaxReasoningEffort = effort
		}
		if isOffWithoutEffort && result.Type == "" {
			result.Type = "enabled"
		}
	default:
		*warnings = append(*warnings, types.Warning{
			Type:    "unsupported",
			Feature: "reasoning",
			Details: "Portable reasoning is not supported for this model and will be ignored. If the model supports a provider-specific reasoning configuration, use providerOptions.amazonBedrock.reasoningConfig.",
		})
	}

	return result
}
