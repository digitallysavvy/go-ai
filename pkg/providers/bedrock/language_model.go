package bedrock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/eventstream"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	tool "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// LanguageModel implements provider.LanguageModel for AWS Bedrock's Converse
// API. It mirrors the TypeScript SDK's AmazonBedrockChatLanguageModel
// (amazon-bedrock-chat-language-model.ts), posting to
// /model/{id}/converse and /model/{id}/converse-stream.
type LanguageModel struct {
	provider *Provider
	modelID  string
	options  *ModelOptions
}

// NewLanguageModel creates a new AWS Bedrock language model.
func NewLanguageModel(provider *Provider, modelID string, options ...*ModelOptions) *LanguageModel {
	var opts *ModelOptions
	if len(options) > 0 {
		opts = options[0]
	}
	return &LanguageModel{provider: provider, modelID: modelID, options: opts}
}

func (m *LanguageModel) SpecificationVersion() string { return "v4" }
func (m *LanguageModel) Provider() string             { return "amazon-bedrock" }
func (m *LanguageModel) ModelID() string              { return m.modelID }
func (m *LanguageModel) SupportsTools() bool          { return true }
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}
func (m *LanguageModel) SupportsImageInput() bool { return true }

func (m *LanguageModel) modelFamily() string {
	if m.options != nil {
		return m.options.ModelFamily
	}
	return ""
}

// converseArgs is the result of building a Converse request body, mirroring
// TS getArgs()'s return shape.
type converseArgs struct {
	Body                 map[string]interface{}
	Warnings             []types.Warning
	UsesJSONInstruction  bool
	UsesJSONResponseTool bool
	// ToolNames maps toolSpec names back to tool names (see
	// preparedTools.ToolNames).
	ToolNames map[string]string
}

// getArgs ports TS amazon-bedrock-chat-language-model.ts#getArgs.
func (m *LanguageModel) getArgs(opts *provider.GenerateOptions) (*converseArgs, error) {
	warnings := []types.Warning{}
	// Go-typed option literals are read through their JSON form, once,
	// before any validation or type assertion.
	opts, err := normalizeCallOptions(opts)
	if err != nil {
		return nil, err
	}

	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}

	amazonBedrockOptions := cloneMap(bedrockProviderOptions(opts))
	anthropicOptions := bedrockProviderOptionMap(opts.ProviderOptions, "anthropic")

	// TS modelRequestConfig: the model's matrix row (or the fallback for an
	// unlisted ID). A Claude model extends a model of the Anthropic provider,
	// which the row names; the chat model asks for that model, not for the
	// Bedrock ID (TS da02251aa0).
	modelConfig := modelcatalog.LanguageModel(m.modelID)
	caps := anthropic.GetModelCapabilities(modelConfig.AnthropicModelID)

	if opts.FrequencyPenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty"})
	}
	if opts.PresencePenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "presencePenalty"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}

	temperature := opts.Temperature
	topP := opts.TopP
	topK := opts.TopK

	if caps.RejectsSamplingParameters {
		if temperature != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Details: fmt.Sprintf("temperature is not supported by %s and will be ignored", m.modelID)})
			temperature = nil
		}
		if topK != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK", Details: fmt.Sprintf("topK is not supported by %s and will be ignored", m.modelID)})
			topK = nil
		}
		if topP != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topP", Details: fmt.Sprintf("topP is not supported by %s and will be ignored", m.modelID)})
			topP = nil
		}
	}

	// A rejected temperature is removed below, so it is not clamped.
	shouldNormalizeTemperature := !modelConfig.RejectsSetting(modelcatalog.SettingTemperature)

	if shouldNormalizeTemperature && temperature != nil {
		if *temperature > 1 {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Details: providerutils.JSNumberString(*temperature) + " exceeds bedrock maximum of 1.0. clamped to 1.0"})
			clamped := 1.0
			temperature = &clamped
		} else if *temperature < 0 {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Details: providerutils.JSNumberString(*temperature) + " is below bedrock minimum of 0. clamped to 0"})
			clamped := 0.0
			temperature = &clamped
		}
	}

	if opts.ResponseFormat != nil && opts.ResponseFormat.Type != "" && opts.ResponseFormat.Type != "text" && opts.ResponseFormat.Type != "json" {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "responseFormat", Details: "Only text and json response formats are supported."})
	}

	// Determine reasoning budget tokens from provider options (used by
	// isAnthropicModelID's application-inference-profile ARN detection).
	var reasoningBudgetTokens *int
	if rc, ok := amazonBedrockOptions["reasoningConfig"].(map[string]interface{}); ok {
		if bt, ok := intOption(rc["budgetTokens"]); ok {
			reasoningBudgetTokens = &bt
		}
	}

	isAnthropic := isAnthropicModelID(m.modelID, m.modelFamily(), reasoningBudgetTokens)

	existingReasoningConfig := mergeReasoningConfigSources(m.options, amazonBedrockOptions)
	resolvedReasoningConfig := resolveBedrockReasoningConfig(opts.Reasoning, existingReasoningConfig, isAnthropic, m.modelID, &warnings)
	if resolvedReasoningConfig != nil {
		amazonBedrockOptions["reasoningConfig"] = reasoningConfigToMap(resolvedReasoningConfig)
	}

	structuredOutputMode := stringOption(amazonBedrockOptions["structuredOutputMode"])
	if structuredOutputMode == "" {
		structuredOutputMode = stringOption(anthropicOptions["structuredOutputMode"])
	}
	if structuredOutputMode == "" && m.options != nil {
		structuredOutputMode = m.options.StructuredOutputMode
	}
	if structuredOutputMode == "" {
		structuredOutputMode = "auto"
	}

	additionalModelRequestFields := map[string]interface{}{}
	// TS sends amazonBedrockOptions.additionalModelRequestFields whenever it
	// is set, so an empty providerOptions object (or one emptied by the
	// jsonTool output_config.format strip) still reaches the wire as {}.
	additionalFieldsProvided := false
	if m.options != nil {
		for k, v := range m.options.AdditionalModelRequestFields {
			additionalModelRequestFields[k] = v
		}
	}
	if raw, ok := amazonBedrockOptions["additionalModelRequestFields"].(map[string]interface{}); ok {
		additionalFieldsProvided = true
		for k, v := range raw {
			additionalModelRequestFields[k] = v
		}
	}

	if structuredOutputMode == "jsonTool" {
		if outputConfig, ok := additionalModelRequestFields["output_config"].(map[string]interface{}); ok {
			without := cloneMap(outputConfig)
			delete(without, "format")
			if len(without) > 0 {
				additionalModelRequestFields["output_config"] = without
			} else {
				delete(additionalModelRequestFields, "output_config")
			}
		}
	}

	// TS 22b44614a2: resolve the thinking type and effort actually sent.
	// Anthropic models get thinking {type: disabled} (Claude 3.5 and older
	// accept no thinking field at all); models that reject disabled thinking
	// fall back to between_tools or adaptive thinking with a warning, and
	// efforts above high are lowered where the thinking type rejects them.
	thinkingType := ""
	maxReasoningEffort := ""
	if resolvedReasoningConfig != nil {
		thinkingType = resolvedReasoningConfig.Type
		maxReasoningEffort = resolvedReasoningConfig.MaxReasoningEffort
	}
	if isAnthropic && thinkingType == "disabled" {
		hasExplicitDisabledThinking := existingReasoningConfig != nil && existingReasoningConfig.Type == "disabled"
		// TS additionalModelRequestFields?.output_config?.effort: any value
		// that is not null counts as set (z.record(z.string(), z.any())).
		outputConfigEffort := ""
		outputConfigEffortSet := false
		if oc, ok := additionalModelRequestFields["output_config"].(map[string]interface{}); ok {
			outputConfigEffort, _ = oc["effort"].(string)
			outputConfigEffortSet = oc["effort"] != nil
		}
		if !modelConfig.ThinkingField {
			// Claude 3.5 and earlier do not accept a thinking field, even
			// disabled.
			thinkingType = ""
		} else if caps.RejectsThinkingDisabled {
			thinkingType = "adaptive"
			if caps.SupportsBetweenToolsThinking {
				thinkingType = "between_tools"
			}
			if !hasExplicitDisabledThinking && thinkingType == "adaptive" {
				if maxReasoningEffort == "" && existingReasoningConfig != nil {
					maxReasoningEffort = existingReasoningConfig.MaxReasoningEffort
				}
				if maxReasoningEffort == "" && !outputConfigEffortSet {
					maxReasoningEffort = "low"
				}
			}
			w := types.Warning{
				Type:    "compatibility",
				Feature: "reasoning",
				Details: fmt.Sprintf("thinking cannot be disabled for %s. Using '%s' thinking instead.", m.modelID, thinkingType),
			}
			if hasExplicitDisabledThinking {
				w.Type = "unsupported"
				w.Feature = "providerOptions.amazonBedrock.reasoningConfig"
			}
			warnings = append(warnings, w)
		}
		effort := maxReasoningEffort
		if effort == "" {
			effort = outputConfigEffort
		}
		if ((thinkingType == "disabled" && caps.RejectsThinkingDisabledAboveHighEffort) || thinkingType == "between_tools") &&
			(effort == "xhigh" || effort == "max") {
			feature := "providerOptions.amazonBedrock.additionalModelRequestFields.output_config.effort"
			if maxReasoningEffort != "" {
				feature = "providerOptions.amazonBedrock.reasoningConfig.maxReasoningEffort"
			}
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: feature,
				Details: fmt.Sprintf("effort '%s' is not supported by %s with '%s' thinking. The effort has been lowered to 'high'.", effort, m.modelID, thinkingType),
			})
			maxReasoningEffort = "high"
		}
	}
	isThinkingEnabled := thinkingType == "enabled" || thinkingType == "adaptive" || thinkingType == "between_tools"

	modelSupportsNativeSO := bedrockSupportsNativeStructuredOutput(m.modelID) &&
		(caps.SupportsStructuredOutput || isThinkingEnabled || m.modelFamily() == "anthropic")

	responseFormatIsJSON := opts.ResponseFormat != nil && opts.ResponseFormat.Type == "json" && opts.ResponseFormat.Schema != nil

	// TS 2cd0a97424: auto mode uses native structured output only for a
	// schema it can represent (anthropic.SupportsNativeStructuredOutputSchema).
	useNativeStructuredOutput := isAnthropic && responseFormatIsJSON &&
		(structuredOutputMode == "outputFormat" || (structuredOutputMode == "auto" && modelSupportsNativeSO &&
			anthropic.SupportsNativeStructuredOutputSchema(opts.ResponseFormat.Schema)))

	useJSONInstructionForStructuredOutput := !useNativeStructuredOutput && isAnthropic && responseFormatIsJSON &&
		(caps.RejectsForcedToolUse ||
			((!caps.IsKnownModel || !caps.SupportsStructuredOutput) &&
				!bedrockSupportsNativeStructuredOutput(m.modelID) && structuredOutputMode != "jsonTool") ||
			(structuredOutputMode != "jsonTool" && !bedrockSupportsStrictTools(m.modelID) && len(opts.Tools) > 0))

	var jsonResponseTool *types.Tool
	if responseFormatIsJSON && !useNativeStructuredOutput && !useJSONInstructionForStructuredOutput {
		jsonResponseTool = &types.Tool{
			Type:        types.ToolTypeFunction,
			Name:        "json",
			Description: "Respond with a JSON object.",
			Parameters:  providerutils.ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema),
		}
	}

	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	toolsForPrep := opts.Tools
	toolChoiceForPrep := opts.ToolChoice
	hasToolChoice := opts.ToolChoice.Type != ""
	if jsonResponseTool != nil {
		// TS 2cd0a97424: with the JSON response tool, toolChoice none drops
		// the user tools and a named toolChoice keeps only that tool.
		toolsForPrep = nil
		for _, t := range opts.Tools {
			if opts.ToolChoice.Type == types.ToolChoiceNone || (opts.ToolChoice.Type == types.ToolChoiceTool && !prompt.ToolChoiceNamesTool(t, opts.ToolChoice.ToolName)) {
				continue
			}
			toolsForPrep = append(toolsForPrep, t)
		}
		toolsForPrep = append(toolsForPrep, *jsonResponseTool)
		toolChoiceForPrep = types.RequiredToolChoice()
		hasToolChoice = true
	}

	var disableParallelToolUse *bool
	if v, ok := anthropicOptions["disableParallelToolUse"].(bool); ok {
		disableParallelToolUse = &v
	} else if m.options != nil {
		disableParallelToolUse = m.options.DisableParallelToolUse
	}

	// TS passes prepareTools the budget of the reasoning config after
	// resolveAmazonBedrockReasoningConfig, which drops budgetTokens from a
	// disabled config under a custom reasoning level.
	toolsReasoningBudgetTokens := reasoningBudgetTokens
	if resolvedReasoningConfig != nil && resolvedReasoningConfig.BudgetTokens == nil {
		toolsReasoningBudgetTokens = nil
	}
	// The names of the caller's tools (typed Anthropic tools are renamed on the
	// wire and mapped back by name): a function tool sharing a name with
	// another tool is ambiguous.
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, err
	}
	prepared := prepareBedrockTools(toolsForPrep, toolChoiceForPrep, hasToolChoice, m.modelID, m.modelFamily(), toolsReasoningBudgetTokens, disableParallelToolUse, caps.RejectsForcedToolUse)
	if prepared.Err != nil {
		return nil, prepared.Err
	}
	warnings = append(warnings, prepared.Warnings...)
	for k, v := range prepared.AdditionalTools {
		additionalModelRequestFields[k] = v
	}

	// TS: anthropic_beta = [...providerOptions.anthropicBeta, ...tool betas]
	// whenever either is present. A caller may supply []string or
	// []interface{}.
	{
		var existing []interface{}
		betaProvided := false // TS: an empty (truthy) anthropicBeta array still sets anthropic_beta
		switch v := amazonBedrockOptions["anthropicBeta"].(type) {
		case []interface{}:
			betaProvided = true
			existing = append(existing, v...)
		case []string:
			betaProvided = true
			for _, b := range v {
				existing = append(existing, b)
			}
		}
		if betaProvided || len(prepared.Betas) > 0 {
			merged := existing
			if merged == nil {
				merged = []interface{}{}
			}
			for _, b := range prepared.Betas {
				merged = append(merged, b)
			}
			additionalModelRequestFields["anthropic_beta"] = merged
		}
	}

	var thinkingBudget *int
	thinkingDisplay := ""
	isAnthropicThinkingEnabled := isAnthropic && isThinkingEnabled
	if resolvedReasoningConfig != nil {
		if thinkingType == "enabled" {
			thinkingBudget = resolvedReasoningConfig.BudgetTokens
		}
		if thinkingType == "adaptive" {
			thinkingDisplay = resolvedReasoningConfig.Display
		}
	}

	inferenceConfig := map[string]interface{}{}
	maxTokens := opts.MaxTokens
	if maxTokens != nil {
		inferenceConfig["maxTokens"] = *maxTokens
	}
	if temperature != nil {
		inferenceConfig["temperature"] = *temperature
	}
	if topP != nil {
		inferenceConfig["topP"] = *topP
	}
	if topK != nil {
		inferenceConfig["topK"] = *topK
	}
	// TS: stopSequences != null (an empty list is still sent).
	if opts.StopSequences != nil {
		inferenceConfig["stopSequences"] = opts.StopSequences
	}

	if isAnthropic {
		if thinkingBudget != nil {
			if v, ok := inferenceConfig["maxTokens"].(int); ok {
				inferenceConfig["maxTokens"] = v + *thinkingBudget
			} else {
				inferenceConfig["maxTokens"] = *thinkingBudget + 4096
			}
			additionalModelRequestFields["thinking"] = map[string]interface{}{"type": "enabled", "budget_tokens": *thinkingBudget}
		} else if thinkingType == "adaptive" {
			thinking := map[string]interface{}{"type": "adaptive"}
			if thinkingDisplay != "" {
				thinking["display"] = thinkingDisplay
			}
			additionalModelRequestFields["thinking"] = thinking
		} else if thinkingType == "disabled" || thinkingType == "between_tools" {
			additionalModelRequestFields["thinking"] = map[string]interface{}{"type": thinkingType}
		}
	} else {
		// TS warns on reasoningConfig.budgetTokens whatever the thinking type.
		if resolvedReasoningConfig != nil && resolvedReasoningConfig.BudgetTokens != nil {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "budgetTokens", Details: "budgetTokens applies only to Anthropic models on Bedrock and will be ignored for this model."})
		}
		if thinkingType == "adaptive" {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "adaptive thinking", Details: "adaptive thinking type applies only to Anthropic models on Bedrock."})
		}
	}

	if maxReasoningEffort != "" {
		switch {
		case isAnthropic:
			outputConfig := map[string]interface{}{}
			if existing, ok := additionalModelRequestFields["output_config"].(map[string]interface{}); ok {
				outputConfig = cloneMap(existing)
			}
			outputConfig["effort"] = maxReasoningEffort
			additionalModelRequestFields["output_config"] = outputConfig
		case modelConfig.ReasoningEffort == modelcatalog.EffortReasoningUnderscoreEffort:
			additionalModelRequestFields["reasoning_effort"] = maxReasoningEffort
		case modelConfig.ReasoningEffort == modelcatalog.EffortReasoningDotEffort:
			reasoning := map[string]interface{}{}
			if existing, ok := additionalModelRequestFields["reasoning"].(map[string]interface{}); ok {
				reasoning = cloneMap(existing)
			}
			reasoning["effort"] = maxReasoningEffort
			additionalModelRequestFields["reasoning"] = reasoning
		default:
			rc := map[string]interface{}{}
			if thinkingType != "" && thinkingType != "adaptive" {
				rc["type"] = thinkingType
			}
			if thinkingBudget != nil {
				rc["budgetTokens"] = *thinkingBudget
			}
			rc["maxReasoningEffort"] = maxReasoningEffort
			additionalModelRequestFields["reasoningConfig"] = rc
		}
	}

	// Nova 2 Lite rejects inferenceConfig.maxTokens combined with high (or
	// higher) reasoning effort with an HTTP 400. Drop it and warn instead of
	// failing the request, mirroring TS amazon-bedrock-chat-language-model.ts.
	if modelConfig.ReasoningEffort == modelcatalog.EffortReasoningConfig && thinkingType == "enabled" &&
		(maxReasoningEffort == "high" || maxReasoningEffort == "xhigh" || maxReasoningEffort == "max") {
		if _, ok := inferenceConfig["maxTokens"]; ok {
			delete(inferenceConfig, "maxTokens")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "maxOutputTokens",
				Details: fmt.Sprintf("maxOutputTokens is not supported by %s when high reasoning is enabled and will be ignored", m.modelID),
			})
		}
	}

	// taskBudget (Anthropic's advisory task-level token budget, output_config.
	// task_budget) is not wired up in TS's amazon-bedrock-chat-language-
	// model.ts today (verified against ai@7.0.113: it has no `taskBudget`
	// handling at all, unlike anthropic-language-model.ts). Forwarding it here
	// via the same `anthropic` provider-options namespace Bedrock already
	// reads for disableParallelToolUse/structuredOutputMode gives Bedrock
	// Anthropic-model callers the same output_config.task_budget capability
	// the direct Anthropic provider has (pkg/providers/anthropic/request.go),
	// using the identical wire shape. It only activates when a caller
	// explicitly sets the option, so it cannot regress existing requests.
	if isAnthropic {
		// A taskBudget that is not an object with a string type and an integer
		// total (and an integer remaining when given) used to be ignored: the
		// request went out without the caller's token budget (round 117).
		if raw, present := anthropicOptions["taskBudget"]; present && raw != nil {
			tb, isObj := raw.(map[string]interface{})
			if !isObj {
				return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget: expected object, received %T", raw))
			}
			if t, isStr := tb["type"].(string); !isStr || t == "" {
				return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget.type: expected a non-empty string, received %T", tb["type"]))
			}
			if _, isInt := intOption(tb["total"]); !isInt {
				return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget.total: expected a number, received %T", tb["total"]))
			}
			if !isWholeNumber(tb["total"]) {
				return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget.total: expected an integer, received %v", tb["total"]))
			}
			if rem, present := tb["remaining"]; present && rem != nil {
				if _, isInt := intOption(rem); !isInt {
					return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget.remaining: expected a number, received %T", rem))
				}
				if !isWholeNumber(rem) {
					return nil, invalidProviderOptions("anthropic", fmt.Errorf("taskBudget.remaining: expected an integer, received %v", rem))
				}
			}
		}
		if taskBudgetOpt, ok := anthropicOptions["taskBudget"].(map[string]interface{}); ok {
			taskBudgetType, _ := taskBudgetOpt["type"].(string)
			total, hasTotal := intOption(taskBudgetOpt["total"])
			if taskBudgetType != "" && hasTotal {
				taskBudget := map[string]interface{}{"type": taskBudgetType, "total": total}
				if remaining, ok := intOption(taskBudgetOpt["remaining"]); ok {
					taskBudget["remaining"] = remaining
				}
				outputConfig := map[string]interface{}{}
				if existing, ok := additionalModelRequestFields["output_config"].(map[string]interface{}); ok {
					outputConfig = cloneMap(existing)
				}
				outputConfig["task_budget"] = taskBudget
				additionalModelRequestFields["output_config"] = outputConfig

				// The underlying Anthropic model gates output_config.task_budget
				// on the task-budgets-2026-03-13 beta (pkg/providers/anthropic/
				// request.go, anthropic-language-model.ts:984-986); Bedrock
				// forwards it to that same backend via additionalModelRequestFields.
				// anthropic_beta, so it must be added here too or the request will
				// be rejected server-side.
				additionalModelRequestFields["anthropic_beta"] = addAnthropicBeta(
					additionalModelRequestFields["anthropic_beta"], anthropic.BetaHeaderTaskBudgets)
			}
		}
	}

	if useNativeStructuredOutput {
		outputConfig := map[string]interface{}{}
		if existing, ok := additionalModelRequestFields["output_config"].(map[string]interface{}); ok {
			outputConfig = cloneMap(existing)
		}
		outputConfig["format"] = map[string]interface{}{
			"type":   "json_schema",
			"schema": tool.SanitizeAnthropicSchema(opts.ResponseFormat.Schema),
		}
		additionalModelRequestFields["output_config"] = outputConfig
	}

	if isAnthropicThinkingEnabled {
		if _, ok := inferenceConfig["temperature"]; ok {
			delete(inferenceConfig, "temperature")
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Details: "temperature is not supported when thinking is enabled"})
		}
		if _, ok := inferenceConfig["topP"]; ok {
			delete(inferenceConfig, "topP")
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topP", Details: "topP is not supported when thinking is enabled"})
		}
		if _, ok := inferenceConfig["topK"]; ok {
			delete(inferenceConfig, "topK")
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK", Details: "topK is not supported when thinking is enabled"})
		}
	}

	for _, feature := range modelConfig.RejectedSettings {
		if _, ok := inferenceConfig[feature]; ok {
			delete(inferenceConfig, feature)
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: feature, Details: fmt.Sprintf("%s is not supported by this OpenAI model on the Converse API", feature)})
		}
	}

	hasAnyTools := len(prepared.ToolConfig.Tools) > 0 || len(prepared.AdditionalTools) > 0
	filteredMessages := normalizePromptMessages(opts.Prompt)
	if !hasAnyTools {
		filtered, removed := filterToolContent(filteredMessages)
		filteredMessages = filtered
		if removed {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "toolContent",
				Details: "Tool calls and results removed from conversation because Bedrock does not support tool content without active tools.",
			})
		}
	}

	if useJSONInstructionForStructuredOutput {
		filteredMessages = injectBedrockJSONInstruction(filteredMessages, providerutils.ResponseFormatJSONSchemaOrdered(opts.ResponseFormat.Schema))
	}

	filteredMessages = renameBedrockToolCalls(filteredMessages, prepared.ToolNames)

	isMistral := isMistralModel(m.modelID)
	system, messages, err := convertToBedrockChatMessages(filteredMessages, isMistral)
	if err != nil {
		return nil, err
	}

	// TS always includes `system` (even as an empty array) in the Converse
	// command; match that here for wire-format parity.
	if system == nil {
		system = []map[string]interface{}{}
	}
	if messages == nil {
		messages = []map[string]interface{}{}
	}
	body := map[string]interface{}{
		"messages": messages,
		"system":   system,
	}
	if additionalFieldsProvided || len(additionalModelRequestFields) > 0 {
		body["additionalModelRequestFields"] = additionalModelRequestFields
	}
	if isAnthropic {
		body["additionalModelResponseFieldPaths"] = []string{"/delta/stop_sequence"}
	}
	if len(inferenceConfig) > 0 {
		body["inferenceConfig"] = inferenceConfig
	}
	if serviceTier := stringOption(amazonBedrockOptions["serviceTier"]); serviceTier != "" {
		body["serviceTier"] = map[string]interface{}{"type": serviceTier}
	} else if m.options != nil && m.options.ServiceTier != "" {
		body["serviceTier"] = map[string]interface{}{"type": m.options.ServiceTier}
	}
	// Forward any remaining, unrecognized amazonBedrock/bedrock provider
	// options verbatim (e.g. guardrailConfig), excluding the fields already
	// handled above.
	for _, key := range []string{"reasoningConfig", "additionalModelRequestFields", "serviceTier", "structuredOutputMode", "anthropicBeta"} {
		delete(amazonBedrockOptions, key)
	}
	for k, v := range amazonBedrockOptions {
		body[k] = v
	}
	if len(prepared.ToolConfig.Tools) > 0 {
		toolConfig := map[string]interface{}{"tools": prepared.ToolConfig.Tools}
		if prepared.ToolConfig.ToolChoice != nil {
			toolConfig["toolChoice"] = prepared.ToolConfig.ToolChoice
		}
		body["toolConfig"] = toolConfig
	}

	return &converseArgs{
		Body:                 body,
		Warnings:             warnings,
		UsesJSONInstruction:  useJSONInstructionForStructuredOutput,
		UsesJSONResponseTool: jsonResponseTool != nil,
		ToolNames:            prepared.ToolNames,
	}, nil
}

// renameBedrockToolCalls sends the history's calls of an Anthropic provider
// tool under the toolSpec name the request declares for it (toolNames maps
// toolSpec name -> tool name). Messages are copied, never modified in place.
func renameBedrockToolCalls(messages []types.Message, toolNames map[string]string) []types.Message {
	if len(toolNames) == 0 {
		return messages
	}
	specName := make(map[string]string, len(toolNames))
	for spec, name := range toolNames {
		specName[name] = spec
	}
	out := make([]types.Message, len(messages))
	for i, msg := range messages {
		out[i] = msg
		if msg.Role != types.RoleAssistant {
			continue
		}
		var content []types.ContentPart
		for j, part := range msg.Content {
			tc, ok := part.(types.ToolCallContent)
			if !ok {
				continue
			}
			spec, ok := specName[tc.ToolName]
			if !ok {
				continue
			}
			if content == nil {
				content = append([]types.ContentPart(nil), msg.Content...)
			}
			tc.ToolName = spec
			content[j] = tc
		}
		if content != nil {
			out[i].Content = content
		}
		if len(msg.ToolCalls) > 0 {
			var calls []types.ToolCall
			for j, call := range msg.ToolCalls {
				if spec, ok := specName[call.ToolName]; ok {
					if calls == nil {
						calls = append([]types.ToolCall(nil), msg.ToolCalls...)
					}
					calls[j].ToolName = spec
				}
			}
			if calls != nil {
				out[i].ToolCalls = calls
			}
		}
	}
	return out
}

// bedrockToolName maps a toolSpec name the model called back to the tool name.
func bedrockToolName(name string, toolNames map[string]string) string {
	if mapped, ok := toolNames[name]; ok {
		return mapped
	}
	return name
}

// bedrockProviderOptions extracts the amazonBedrock (falling back to legacy
// bedrock) provider-options map for a call.
func bedrockProviderOptions(opts *provider.GenerateOptions) map[string]interface{} {
	if opts == nil || opts.ProviderOptions == nil {
		return nil
	}
	if raw, ok := opts.ProviderOptions["amazonBedrock"].(map[string]interface{}); ok {
		return raw
	}
	if raw, ok := opts.ProviderOptions["bedrock"].(map[string]interface{}); ok {
		return raw
	}
	return nil
}

func mergeReasoningConfigSources(modelOptions *ModelOptions, amazonBedrockOptions map[string]interface{}) *ReasoningConfig {
	var result *ReasoningConfig
	if modelOptions != nil && modelOptions.ReasoningConfig != nil {
		clone := *modelOptions.ReasoningConfig
		result = &clone
	}
	if rc, ok := amazonBedrockOptions["reasoningConfig"].(map[string]interface{}); ok {
		if result == nil {
			result = &ReasoningConfig{}
		}
		if t, ok := rc["type"].(string); ok {
			result.Type = t
		}
		if bt, ok := intOption(rc["budgetTokens"]); ok {
			result.BudgetTokens = &bt
		}
		if e, ok := rc["maxReasoningEffort"].(string); ok {
			result.MaxReasoningEffort = e
		}
		if d, ok := rc["display"].(string); ok {
			result.Display = d
		}
	}
	return result
}

func reasoningConfigToMap(rc *ReasoningConfig) map[string]interface{} {
	if rc == nil {
		return nil
	}
	out := map[string]interface{}{}
	if rc.Type != "" {
		out["type"] = rc.Type
	}
	if rc.BudgetTokens != nil {
		out["budgetTokens"] = *rc.BudgetTokens
	}
	if rc.MaxReasoningEffort != "" {
		out["maxReasoningEffort"] = rc.MaxReasoningEffort
	}
	if rc.Display != "" {
		out["display"] = rc.Display
	}
	return out
}

// normalizePromptMessages folds a types.Prompt's simple-text or system-string
// forms into a unified message list, mirroring how the TS SDK's core prompt
// standardization builds a LanguageModelV4Prompt before calling into the
// provider.
func normalizePromptMessages(prompt types.Prompt) []types.Message {
	var messages []types.Message
	if prompt.System != "" {
		messages = append(messages, types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: prompt.System}}})
	}
	if prompt.IsMessages() {
		messages = append(messages, prompt.Messages...)
	} else if prompt.IsSimple() {
		messages = append(messages, types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: prompt.Text}}})
	}
	return messages
}

// filterToolContent removes tool-call and tool-result parts from non-system
// messages (dropping messages left empty), matching TS getArgs()'s
// hasAnyTools filtering. Returns the filtered messages and whether anything
// was removed.
func filterToolContent(messages []types.Message) ([]types.Message, bool) {
	// TS filters only when some message holds a tool call or result; otherwise
	// the prompt (empty messages included) is used as is. An assistant
	// message's legacy Message.ToolCalls count as tool-call parts (the
	// converter turns them into toolUse blocks).
	hasToolContent := false
	for _, msg := range messages {
		for _, part := range withLegacyToolCalls(msg) {
			switch part.(type) {
			case types.ToolCallContent, types.ToolResultContent:
				hasToolContent = true
			}
		}
	}
	if !hasToolContent {
		return messages, false
	}
	removed := false
	out := make([]types.Message, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == types.RoleSystem {
			out = append(out, msg)
			continue
		}
		content := withLegacyToolCalls(msg)
		filteredContent := make([]types.ContentPart, 0, len(content))
		for _, part := range content {
			switch part.(type) {
			case types.ToolCallContent, types.ToolResultContent:
				removed = true
			default:
				filteredContent = append(filteredContent, part)
			}
		}
		if len(filteredContent) > 0 {
			clone := msg
			clone.Content = filteredContent
			clone.ToolCalls = nil
			out = append(out, clone)
		} else if len(content) > 0 {
			removed = true
		}
	}
	return out, removed
}

// injectBedrockJSONInstruction ports TS provider-utils
// injectJsonInstructionIntoMessages for the Opus 4.7-style "JSON instruction"
// structured-output fallback.
func injectBedrockJSONInstruction(messages []types.Message, schema interface{}) []types.Message {
	const suffix = "You MUST answer with only a JSON object that matches the JSON schema above. Do not wrap it in markdown fences or include any other text."

	var existingText string
	hasSystem := len(messages) > 0 && messages[0].Role == types.RoleSystem
	if hasSystem {
		for _, part := range messages[0].Content {
			if t, ok := part.(types.TextContent); ok {
				existingText += t.Text
			}
		}
	}

	schemaJSON := jsonStringify(schema)

	lines := []string{}
	if existingText != "" {
		lines = append(lines, existingText, "")
	}
	lines = append(lines, "JSON schema:", schemaJSON, suffix)

	// TS spreads the existing system message ({...messages[0]}), keeping its
	// providerOptions (e.g. a cachePoint); only the content is replaced.
	newSystem := types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: strings.Join(lines, "\n")}}}
	if hasSystem {
		newSystem = messages[0]
		newSystem.Content = []types.ContentPart{types.TextContent{Text: strings.Join(lines, "\n")}}
	}

	if hasSystem {
		out := make([]types.Message, 0, len(messages))
		out = append(out, newSystem)
		out = append(out, messages[1:]...)
		return out
	}
	out := make([]types.Message, 0, len(messages)+1)
	out = append(out, newSystem)
	out = append(out, messages...)
	return out
}

// jsonObjectTextExtractor ports TS
// amazon-bedrock-chat-language-model.ts#JsonObjectTextExtractor: it
// incrementally extracts the JSON object substring from a text stream that
// may contain a leading/trailing instruction wrapper.
type jsonObjectTextExtractor struct {
	started, completed, inString, escaped bool
	depth                                 int
}

func (e *jsonObjectTextExtractor) process(text string) string {
	var result strings.Builder
	for _, ch := range text {
		if e.completed {
			break
		}
		if !e.started {
			if ch != '{' {
				continue
			}
			e.started = true
			e.depth = 1
			result.WriteRune(ch)
			continue
		}
		result.WriteRune(ch)
		if e.escaped {
			e.escaped = false
			continue
		}
		if ch == '\\' && e.inString {
			e.escaped = true
			continue
		}
		if ch == '"' {
			e.inString = !e.inString
			continue
		}
		if e.inString {
			continue
		}
		switch ch {
		case '{':
			e.depth++
		case '}':
			e.depth--
			if e.depth == 0 {
				e.completed = true
			}
		}
	}
	return result.String()
}

// ─── HTTP request construction ─────────────────────────────────────────────

// converseURL builds the Converse (or Converse-stream) endpoint URL and
// returns the raw wire path used both for the actual HTTP request-target and
// for AWS SigV4 canonicalization. Ports TS getUrl(): encodeURIComponent(id)
// so ARNs (which may contain '/' and ':') survive as a single path segment.
func (m *LanguageModel) converseURL(baseURL, suffix string) (*url.URL, string, error) {
	return bedrockModelURL(baseURL, m.modelID, suffix)
}

// bedrockModelURL builds `${baseURL}/model/${encodeURIComponent(modelID)}${suffix}`
// as an opaque URL so the percent-encoding (and any base URL path prefix)
// reaches the wire and the SigV4 canonicalization exactly like TS.
func bedrockModelURL(baseURL, modelID, suffix string) (*url.URL, string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, "", err
	}
	rawPath := strings.TrimSuffix(base.EscapedPath(), "/") + "/model/" + jsEncodeURIComponent(modelID) + suffix
	reqURL := &url.URL{Scheme: base.Scheme, Host: base.Host, Opaque: rawPath}
	return reqURL, rawPath, nil
}

func (m *LanguageModel) newConverseRequest(ctx context.Context, suffix string, body []byte, callHeaders map[string]string) (*http.Request, error) {
	baseURL, err := m.provider.runtimeBaseURL()
	if err != nil {
		return nil, err
	}
	// Build the request against the plain base URL first so http.NewRequest
	// sets up Host/ContentLength/GetBody correctly, then swap in the opaque,
	// doubly-escapable raw path so literal percent-encoding (e.g. an
	// application-inference-profile ARN's '/' and ':') survives on the wire.
	// Go's url.URL otherwise decodes %2F/%3A back into '/' and ':' when
	// populating .Path.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	reqURL, _, err := m.converseURL(baseURL, suffix)
	if err != nil {
		return nil, err
	}
	req.URL = reqURL
	req.Host = reqURL.Host
	// TS postJsonToApi sets only Content-Type (no Accept; the "Accept
	// header" known difference).
	req.Header.Set("Content-Type", "application/json")
	m.provider.applyRequestHeaders(req, callHeaders)
	if err := m.provider.authenticateRequest(ctx, req, body); err != nil {
		return nil, err
	}
	return req, nil
}

// ─── DoGenerate ─────────────────────────────────────────────────────────────

func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	args, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := jsonstr.Marshal(args.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := m.newConverseRequest(ctx, "/converse", bodyBytes, opts.Headers)
	if err != nil {
		return nil, err
	}

	httpClient := m.provider.Client().HTTPClient()
	resp, err := internalhttp.WithFetchRedirects(httpClient).Do(req)
	if err != nil {
		return nil, providerErrorFromTransport(req.Context(), err)
	}
	defer resp.Body.Close() //nolint:errcheck

	respBody, err := readJSONResponseBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, bedrockConverseGenerateAPIErrorText(resp.StatusCode, fileutil.ResponseStatusText(resp), respBody, providerutils.ExtractHeaders(resp.Header))
	}

	// TS createJsonResponseHandler(AmazonBedrockResponseSchema).
	if err := bedrockValidator(zbConverse)(resp.StatusCode, resp.Header, respBody); err != nil {
		return nil, err
	}
	result, err := m.convertConverseResponse(respBody, args.UsesJSONInstruction, args.UsesJSONResponseTool)
	if err != nil {
		return nil, err
	}
	if len(args.ToolNames) > 0 {
		for i := range result.ToolCalls {
			result.ToolCalls[i].ToolName = bedrockToolName(result.ToolCalls[i].ToolName, args.ToolNames)
		}
		for i, part := range result.Content {
			if tc, ok := part.(types.ToolCallContent); ok {
				tc.ToolName = bedrockToolName(tc.ToolName, args.ToolNames)
				result.Content[i] = tc
			}
		}
	}
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Header)
	result.RawRequest = args.Body
	if result.ResponseMetadata == nil {
		result.ResponseMetadata = &types.ResponseMetadata{}
	}
	result.ResponseMetadata.ID = providerutils.FetchHeaderText(resp.Header, "x-amzn-requestid")
	result.ResponseMetadata.ModelID = m.modelID
	result.ResponseMetadata.Headers = result.ResponseHeaders
	if dateHeader := providerutils.FetchHeaderText(resp.Header, "date"); dateHeader != "" {
		// TS new Date(responseHeaders['date']): Date.parse.
		if ms, ok := jsdate.Parse(dateHeader); ok {
			result.ResponseMetadata.Timestamp = time.UnixMilli(ms)
		}
	}
	result.Warnings = args.Warnings
	return result, nil
}

// providerErrorFromTransport maps a failed raw http.Client Do call to the TS
// postJsonToApi / handleFetchError result (provider-utils
// handle-fetch-error.ts:42-100): a rejected fetch (a signing or credential
// failure of the provider's transport) is returned unchanged, cancellation
// and timeouts stay as they are, and a network failure is the retryable
// "Cannot connect to API: <cause>" APICallError, here a ProviderError.
// ctx is the request's context: TransportErrorCtx classifies first, so a
// dial or response-header timeout while ctx is live is the retryable connect
// error (TS RETRYABLE_NETWORK_ERROR_CODES), not an abort.
func providerErrorFromTransport(ctx context.Context, err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause
	}
	mapped := internalhttp.TransportErrorCtx(ctx, err)
	if mapped == err {
		return err // TS handleFetchError: an abort or timeout is returned unchanged
	}
	return providererrors.NewProviderError("amazon-bedrock", 0, "", mapped.Error(), mapped)
}

// ─── Response conversion ────────────────────────────────────────────────────

type bedrockConverseToolUse struct {
	ToolUseID string          `json:"toolUseId"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type bedrockConverseReasoningContent struct {
	ReasoningText *struct {
		Text      string `json:"text"`
		Signature string `json:"signature"`
	} `json:"reasoningText"`
	RedactedReasoning *struct {
		Data string `json:"data"`
	} `json:"redactedReasoning"`
	// RedactedContent is a pointer: TS `'redactedContent' in part` keeps
	// an empty value.
	RedactedContent *string `json:"redactedContent"`
}

type bedrockConverseContentBlock struct {
	Text             *string                          `json:"text"`
	CitationsContent *bedrockCitationsContent         `json:"citationsContent"`
	ToolUse          *bedrockConverseToolUse          `json:"toolUse"`
	ReasoningContent *bedrockConverseReasoningContent `json:"reasoningContent"`
}

type bedrockCitationsContent struct {
	Content []struct {
		Text *string `json:"text"`
	} `json:"content"`
}

type bedrockConverseResponse struct {
	Output struct {
		Message struct {
			Content []bedrockConverseContentBlock `json:"content"`
			Role    string                        `json:"role"`
		} `json:"message"`
	} `json:"output"`
	StopReason                    string                       `json:"stopReason"`
	AdditionalModelResponseFields *bedrockAdditionalRespFields `json:"additionalModelResponseFields"`
	Trace                         json.RawMessage              `json:"trace"`
	PerformanceConfig             map[string]interface{}       `json:"performanceConfig"`
	ServiceTier                   map[string]interface{}       `json:"serviceTier"`
	Usage                         json.RawMessage              `json:"usage"`
}

type bedrockAdditionalRespFields struct {
	Delta *struct {
		StopSequence *string `json:"stop_sequence"`
	} `json:"delta"`
}

func (m *LanguageModel) convertConverseResponse(body []byte, usesJSONInstruction, usesJSONResponseTool bool) (*types.GenerateResult, error) {
	var resp bedrockConverseResponse
	if err := jsonexact.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("failed to decode Bedrock Converse response: %w", err)
	}
	result := &types.GenerateResult{RawResponse: json.RawMessage(body)}
	isMistral := isMistralModel(m.modelID)

	var extractor *jsonObjectTextExtractor
	if usesJSONInstruction {
		extractor = &jsonObjectTextExtractor{}
	}

	isJSONResponseFromTool := false

	// ordered keeps text, reasoning and tool calls in the order the model
	// produced them (TS builds a single ordered content array); it is only
	// surfaced on result.Content when something other than text is present.
	var ordered []types.ContentPart
	hasNonText := false

	for _, part := range resp.Output.Message.Content {
		var textParts []string
		if part.Text != nil {
			textParts = append(textParts, *part.Text)
		} else if part.CitationsContent != nil {
			for _, c := range part.CitationsContent.Content {
				if c.Text != nil {
					textParts = append(textParts, *c.Text)
				}
			}
		}
		for _, text := range textParts {
			if extractor != nil {
				text = extractor.process(text)
			}
			result.Text += text
			ordered = append(ordered, types.TextContent{Text: text})
		}

		if rc := part.ReasoningContent; rc != nil {
			var reasoning types.ContentPart
			switch {
			case rc.ReasoningText != nil:
				r := types.ReasoningContent{Text: rc.ReasoningText.Text}
				if rc.ReasoningText.Signature != "" {
					r.Signature = rc.ReasoningText.Signature
					// TS: providerMetadata.{amazonBedrock,bedrock}.signature.
					r.ProviderMetadata = mustMarshalProviderMetadata(map[string]interface{}{
						"amazonBedrock": map[string]interface{}{"signature": rc.ReasoningText.Signature},
						"bedrock":       map[string]interface{}{"signature": rc.ReasoningText.Signature},
					})
				}
				reasoning = r
			case rc.RedactedReasoning != nil:
				reasoning = types.ReasoningContent{
					RedactedData: rc.RedactedReasoning.Data,
					ProviderMetadata: mustMarshalProviderMetadata(map[string]interface{}{
						"amazonBedrock": map[string]interface{}{"redactedData": rc.RedactedReasoning.Data},
						"bedrock":       map[string]interface{}{"redactedData": rc.RedactedReasoning.Data},
					}),
				}
			case rc.RedactedContent != nil:
				reasoning = types.ReasoningContent{
					ProviderMetadata: mustMarshalProviderMetadata(map[string]interface{}{
						"amazonBedrock": map[string]interface{}{"redactedContent": *rc.RedactedContent},
						"bedrock":       map[string]interface{}{"redactedContent": *rc.RedactedContent},
					}),
				}
			}
			if reasoning != nil {
				ordered = append(ordered, reasoning)
				hasNonText = true
			}
		}

		if part.ToolUse != nil {
			if usesJSONResponseTool && part.ToolUse.Name == "json" {
				isJSONResponseFromTool = true
				// TS: text = JSON.stringify(toolUse.input), appended after any
				// text the model produced before the tool call.
				jsonText := converseInputText(part.ToolUse.Input, false)
				if len(ordered) > 0 {
					hasNonText = true // several text parts: keep the ordered content
				}
				result.Text += jsonText
				ordered = append(ordered, types.TextContent{Text: jsonText})
				continue
			}
			var args map[string]interface{}
			_ = jsonexact.Unmarshal(part.ToolUse.Input, &args)
			if args == nil {
				args = map[string]interface{}{}
			}
			// TS: toolUseId || generateId(), name ?? `tool-${generateId()}`.
			// The schema requires a string name, so an empty name is kept
			// (only a nullish one would fall back).
			rawID := part.ToolUse.ToolUseID
			if rawID == "" {
				rawID = streaming.GenerateID()
			}
			name := part.ToolUse.Name
			call := types.ToolCall{
				ID:        normalizeToolCallID(rawID, isMistral),
				ToolName:  name,
				Arguments: args,
				// TS: input: JSON.stringify(toolUse.input ?? {}), wire key order.
				RawArguments: converseInputText(part.ToolUse.Input, true),
			}
			result.ToolCalls = append(result.ToolCalls, call)
			ordered = append(ordered, types.ToolCallContent{ToolCallID: call.ID, ToolName: call.ToolName, Arguments: args, Input: call.RawArguments})
			hasNonText = true
		}
	}
	// TS reports every text block (and every citation text) as its own part.
	if len(ordered) > 1 {
		hasNonText = true
	}
	if hasNonText {
		result.Content = ordered
	}

	var stopSequence *string
	if resp.AdditionalModelResponseFields != nil && resp.AdditionalModelResponseFields.Delta != nil {
		stopSequence = resp.AdditionalModelResponseFields.Delta.StopSequence
	}

	var usageMap map[string]interface{}
	_ = jsonexact.Unmarshal(resp.Usage, &usageMap)
	result.Usage = convertBedrockConverseUsage(resp.Usage)

	result.FinishReason = mapBedrockFinishReason(resp.StopReason, isJSONResponseFromTool)
	result.RawFinishReason = resp.StopReason

	metadataPayload := map[string]interface{}{}
	if len(resp.Trace) > 0 && string(resp.Trace) != "null" {
		// TS: `response.trace && typeof response.trace === 'object'`.
		var trace interface{}
		if jsonexact.Unmarshal(resp.Trace, &trace) == nil {
			switch trace.(type) {
			case map[string]interface{}, []interface{}:
				metadataPayload["trace"] = trace
			}
		}
	}
	if len(resp.PerformanceConfig) > 0 {
		metadataPayload["performanceConfig"] = schemaKeys(resp.PerformanceConfig, "latency")
	}
	if len(resp.ServiceTier) > 0 {
		metadataPayload["serviceTier"] = schemaKeys(resp.ServiceTier, "type")
	}
	if usageMap != nil {
		usageMeta := map[string]interface{}{}
		// TS spreads each field only when it is `!= null`.
		if v := usageMap["cacheWriteInputTokens"]; v != nil {
			usageMeta["cacheWriteInputTokens"] = v
		}
		if v := usageMap["cacheDetails"]; v != nil {
			usageMeta["cacheDetails"] = v
		}
		if len(usageMeta) > 0 {
			metadataPayload["usage"] = usageMeta
		}
	}
	if isJSONResponseFromTool {
		metadataPayload["isJsonResponseFromTool"] = true
	}
	if stopSequence != nil {
		metadataPayload["stopSequence"] = *stopSequence
	} else {
		metadataPayload["stopSequence"] = nil
	}
	// TS emits providerMetadata whenever trace, usage, performanceConfig,
	// serviceTier, the json-tool flag or a stop sequence is present; usage is a
	// required response field, so it is always emitted (stopSequence: null).
	if usageMap != nil || len(metadataPayload) > 1 || metadataPayload["stopSequence"] != nil {
		result.ProviderMetadata = map[string]interface{}{
			"amazonBedrock": metadataPayload,
			"bedrock":       metadataPayload,
		}
	}

	return result, nil
}

// converseInputText is TS JSON.stringify(toolUse.input) (orEmpty: of
// `toolUse.input ?? {}`), keeping the wire key order: a non-object input
// (z.unknown()) gives its own JSON text, a null one "null" ("{}" with
// orEmpty).
func converseInputText(raw json.RawMessage, orEmpty bool) string {
	if v, ok := jsonorder.Parse(raw); ok && (v != nil || !orEmpty) {
		return jsonorder.Stringify(v)
	}
	return "{}"
}

// schemaKeys returns the keys of a decoded z.object value that its TS schema
// declares (zod strips the others, e.g. performanceConfig {latency} and
// serviceTier {type}); a non-object value is returned as is.
func schemaKeys(v interface{}, keys ...string) interface{} {
	m, ok := v.(map[string]interface{})
	if !ok {
		return v
	}
	out := make(map[string]interface{}, len(keys))
	for _, k := range keys {
		if val, present := m[k]; present {
			out[k] = val
		}
	}
	return out
}

func mustMarshalProviderMetadata(v interface{}) json.RawMessage {
	data, err := jsonstr.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}

func mapBedrockFinishReason(stopReason string, isJSONResponseFromTool bool) types.FinishReason {
	// TS map-amazon-bedrock-finish-reason.ts handles only these five values;
	// the other members of BEDROCK_STOP_REASONS ('stop', 'length',
	// 'content-filter', 'tool-calls') fall through to 'other'.
	switch stopReason {
	case "stop_sequence", "end_turn":
		return types.FinishReasonStop
	case "max_tokens":
		return types.FinishReasonLength
	case "content_filtered", "guardrail_intervened":
		return types.FinishReasonContentFilter
	case "tool_use":
		if isJSONResponseFromTool {
			return types.FinishReasonStop
		}
		return types.FinishReasonToolCalls
	default:
		return types.FinishReasonOther
	}
}

// convertBedrockConverseUsage ports TS convert-amazon-bedrock-usage.ts.
func convertBedrockConverseUsage(raw json.RawMessage) types.Usage {
	// TS createNullLanguageModelUsage: nothing is known without a usage object.
	if len(raw) == 0 || string(raw) == "null" {
		return types.Usage{}
	}
	var usage struct {
		InputTokens           int `json:"inputTokens"`
		OutputTokens          int `json:"outputTokens"`
		CacheReadInputTokens  int `json:"cacheReadInputTokens"`
		CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
	}
	// TS z.number(): a fractional count decodes (truncated into the int
	// Usage fields) instead of zeroing the field.
	_ = providerutils.UnmarshalChunk(raw, &usage)

	inputTokens := int64(usage.InputTokens)
	outputTokens := int64(usage.OutputTokens)
	cacheReadTokens := int64(usage.CacheReadInputTokens)
	cacheWriteTokens := int64(usage.CacheWriteInputTokens)
	totalInput := inputTokens + cacheReadTokens + cacheWriteTokens
	totalTokens := totalInput + outputTokens

	result := types.Usage{
		InputTokens:  &totalInput,
		OutputTokens: &outputTokens,
		TotalTokens:  &totalTokens,
		InputDetails: &types.InputTokenDetails{
			NoCacheTokens:    &inputTokens,
			CacheReadTokens:  &cacheReadTokens,
			CacheWriteTokens: &cacheWriteTokens,
		},
		OutputDetails: &types.OutputTokenDetails{TextTokens: &outputTokens},
	}

	var rawMap map[string]interface{}
	if jsonexact.Unmarshal(raw, &rawMap) == nil {
		result.Raw = rawMap
	}

	return result
}

// ─── DoStream ───────────────────────────────────────────────────────────────

func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	args, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := jsonstr.Marshal(args.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := m.newConverseRequest(ctx, "/converse-stream", bodyBytes, opts.Headers)
	if err != nil {
		return nil, err
	}

	httpClient := m.provider.Client().HTTPClient()
	resp, err := internalhttp.WithFetchRedirects(httpClient).Do(req)
	if err != nil {
		return nil, providerErrorFromTransport(req.Context(), err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := readResponseBody(resp.Body)
		resp.Body.Close() //nolint:errcheck
		return nil, bedrockAPIErrorText(resp.StatusCode, fileutil.ResponseStatusText(resp), respBody, providerutils.ExtractHeaders(resp.Header))
	}
	// fetch gives a 204 / 205 a null body: TS
	// amazon-bedrock-event-stream-response-handler.ts:19 throws
	// EmptyResponseBodyError, which postToApi wraps in "Failed to process
	// successful response".
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusResetContent {
		resp.Body.Close() //nolint:errcheck
		return nil, internalhttp.SuccessfulResponseFailure(resp, &providererrors.EmptyResponseBodyError{})
	}

	stream := &bedrockConverseStream{
		decoder:              eventstream.NewDecoder(resp.Body),
		body:                 resp.Body,
		isMistral:            isMistralModel(m.modelID),
		usesJSONResponseTool: args.UsesJSONResponseTool,
		warnings:             args.Warnings,
		modelID:              m.modelID,
		responseHeaders:      providerutils.ExtractHeaders(resp.Header),
		requestID:            providerutils.FetchHeaderText(resp.Header, "x-amzn-requestid"),
		contentBlocks:        map[int]*bedrockStreamContentBlock{},
		finishReason:         types.FinishReasonInterrupted,
		requestBody:          args.Body,
		includeRawChunks:     opts.IncludeRawChunks,
		toolNames:            args.ToolNames,
	}
	if dateHeader := providerutils.FetchHeaderText(resp.Header, "date"); dateHeader != "" {
		if ms, ok := jsdate.Parse(dateHeader); ok {
			ts := time.UnixMilli(ms)
			stream.responseTimestamp = &ts
		}
	}
	if extract := args.UsesJSONInstruction; extract {
		stream.extractor = &jsonObjectTextExtractor{}
	}
	return stream, nil
}

// isWholeNumber reports whether a numeric option is an integer that the int
// the request carries holds exactly: a fraction was truncated and a number
// beyond the double-exact range converted to an unspecified int (round 118).
func isWholeNumber(v interface{}) bool {
	var f float64
	switch n := v.(type) {
	case float32:
		f = float64(n)
	case float64:
		f = n
	case json.Number:
		if _, err := n.Int64(); err == nil {
			return true
		}
		var err error
		if f, err = n.Float64(); err != nil {
			return false
		}
	default:
		return true // integer kinds: intOption already accepted them
	}
	return f == math.Trunc(f) && f >= -(1<<53) && f <= 1<<53
}
