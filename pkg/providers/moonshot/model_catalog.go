package moonshot

import "strings"

// reasoningControl is how a model's reasoning is controlled (TS
// MoonshotAIReasoningControl, moonshotai-model-catalog.ts at 3435be9d27). Each
// value is one request behavior.
type reasoningControl string

const (
	// reasoningControlNone: the model does not reason.
	reasoningControlNone reasoningControl = "none"
	// reasoningControlThinking: the thinking field turns reasoning on or off.
	reasoningControlThinking reasoningControl = "thinking"
	// reasoningControlThinkingWithHistory is like thinking, and reasoning from
	// previous turns can be preserved.
	reasoningControlThinkingWithHistory reasoningControl = "thinking-with-history"
	// reasoningControlThinkingAlwaysOn: the thinking field is accepted, but
	// reasoning cannot be turned off.
	reasoningControlThinkingAlwaysOn reasoningControl = "thinking-always-on"
	// reasoningControlEffort: the model always reasons and reasoningEffort sets
	// how much; it does not accept the thinking field.
	reasoningControlEffort reasoningControl = "effort"
	// reasoningControlUnknown: nothing is known, so the settings are sent as
	// given and the API decides.
	reasoningControlUnknown reasoningControl = "unknown"
)

// capability is a TS ModelCapability: true, false or "unknown".
type capability int

const (
	capabilityUnknown capability = iota
	capabilityYes
	capabilityNo
)

// languageModelRow is one row of the TS language model matrix
// (languageModelDefinitions). Every capability that differs between models is
// one flat cell, every listed model fills in every cell, and nothing is derived
// from the model ID; only the resolution of an unlisted ID looks at it.
// TestPortprovbMoonshotMatrixMatchesTS compares every cell with the TS source.
type languageModelRow struct {
	// documented is false when nothing is documented for the model ID (image
	// and video input are then unknown).
	documented bool
	image      bool
	video      bool
	// requiredToolChoice: accepts the tool choice "required".
	requiredToolChoice bool
	// sampling: accepts temperature, topP and the frequency and presence
	// penalties.
	sampling  bool
	reasoning reasoningControl
	// dynamicTools: loads tools from a system message.
	dynamicTools capability
}

// languageModelMatrix is the language model matrix: model IDs by capability.
// To add a model, add a row and fill in every column.
var languageModelMatrix = map[string]languageModelRow{
	"moonshot-v1-auto":                {documented: true, image: false, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-8k":                  {documented: true, image: false, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-32k":                 {documented: true, image: false, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-128k":                {documented: true, image: false, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-8k-vision-preview":   {documented: true, image: true, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-32k-vision-preview":  {documented: true, image: true, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"moonshot-v1-128k-vision-preview": {documented: true, image: true, video: false, requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo},
	"kimi-k2.5":                       {documented: true, image: true, video: true, requiredToolChoice: true, sampling: false, reasoning: reasoningControlThinking, dynamicTools: capabilityNo},
	"kimi-k2.6":                       {documented: true, image: true, video: true, requiredToolChoice: false, sampling: false, reasoning: reasoningControlThinkingWithHistory, dynamicTools: capabilityNo},
	"kimi-k2.7-code":                  {documented: true, image: true, video: true, requiredToolChoice: false, sampling: false, reasoning: reasoningControlThinkingAlwaysOn, dynamicTools: capabilityNo},
	"kimi-k2.7-code-highspeed":        {documented: true, image: true, video: true, requiredToolChoice: false, sampling: false, reasoning: reasoningControlThinkingAlwaysOn, dynamicTools: capabilityNo},
	"kimi-k3":                         {documented: true, image: true, video: true, requiredToolChoice: true, sampling: false, reasoning: reasoningControlEffort, dynamicTools: capabilityYes},
	"kimi-k3.1-pro":                   {documented: true, image: true, video: true, requiredToolChoice: true, sampling: false, reasoning: reasoningControlEffort, dynamicTools: capabilityYes},
	"kimi-k3.1-pro-highspeed":         {documented: true, image: true, video: true, requiredToolChoice: true, sampling: false, reasoning: reasoningControlEffort, dynamicTools: capabilityYes},
}

// unlistedMoonshotV1Row is the row of an unlisted "moonshot-v1-*" ID, which
// does not reason.
var unlistedMoonshotV1Row = languageModelRow{
	requiredToolChoice: true, sampling: true, reasoning: reasoningControlNone, dynamicTools: capabilityNo,
}

// unknownModelRow is the row of every other unlisted ID.
var unknownModelRow = languageModelRow{
	requiredToolChoice: true, sampling: true, reasoning: reasoningControlUnknown, dynamicTools: capabilityUnknown,
}

// getLanguageModelRow is TS getMoonshotAILanguageModelEntry's row: the listed
// row, else the moonshot-v1 or unknown fallback. It is the only place that
// looks at the model ID.
func getLanguageModelRow(modelID string) languageModelRow {
	if row, ok := languageModelMatrix[modelID]; ok {
		return row
	}
	if strings.HasPrefix(modelID, "moonshot-v1-") {
		return unlistedMoonshotV1Row
	}
	return unknownModelRow
}
