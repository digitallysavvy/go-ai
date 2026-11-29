package telemetry

import "github.com/digitallysavvy/go-ai/pkg/provider/types"

// SetStepResult fills the fields of the step-end event that TS takes from
// the StepResult it is (generate-text-events.ts GenerateTextStepEndEvent =
// StepResult): the model, the content and sources, the raw finish reason,
// the reasoning text, the static / dynamic tool call and tool result
// splits, the warnings, the request and response metadata and the steering
// messages. It leaves every other field alone (the callers keep filling
// those: ToolResults here also carries failed calls, for instance).
//
// The metadata keeps its Body: FireOnStepEnd redacts known credentials from
// it and drops it from the filtered copy (FilterEvent), and the caller's
// step result is never modified.
func (e *TelemetryStepFinishEvent) SetStepResult(s types.StepResult) {
	e.ModelProvider = s.Model.Provider
	e.ModelID = s.Model.ModelID
	e.Content = s.Content
	e.Sources = s.Sources
	e.RawFinishReason = s.RawFinishReason
	e.ReasoningText = s.ReasoningText
	e.StaticToolCalls = s.StaticToolCalls
	e.DynamicToolCalls = s.DynamicToolCalls
	e.StaticToolResults = s.StaticToolResults
	e.DynamicToolResults = s.DynamicToolResults
	e.Warnings = s.Warnings
	e.Request = s.Request
	e.Response = s.Response
	e.ExperimentalSteeringMessages = s.ExperimentalSteeringMessages
}

// SetEndFromSteps fills the fields of the generate-shaped root end event
// that TS GenerateTextEndEvent takes from the steps: stepNumber,
// rawFinishReason, reasoningText, request and response come from the final
// step, the static / dynamic splits span every step (as toolCalls and
// toolResults do), and steps and finalStep are the step results. stoppedBy
// and responseMessages are stored as given (the workflow agent's end event
// has neither). It does not touch Warnings, Content or the other fields the
// callers fill.
//
// With no steps only StoppedBy and ResponseMessages are set.
func (e *TelemetryFinishEvent) SetEndFromSteps(steps []types.StepResult, responseMessages []types.Message, stoppedBy string) {
	e.StoppedBy = stoppedBy
	e.ResponseMessages = responseMessages
	e.StaticToolCalls, e.DynamicToolCalls = nil, nil
	e.StaticToolResults, e.DynamicToolResults = nil, nil
	for _, step := range steps {
		e.StaticToolCalls = append(e.StaticToolCalls, step.StaticToolCalls...)
		e.DynamicToolCalls = append(e.DynamicToolCalls, step.DynamicToolCalls...)
		e.StaticToolResults = append(e.StaticToolResults, step.StaticToolResults...)
		e.DynamicToolResults = append(e.DynamicToolResults, step.DynamicToolResults...)
	}
	if len(steps) == 0 {
		e.Steps, e.FinalStep = nil, nil
		return
	}
	final := steps[len(steps)-1]
	e.StepNumber = final.StepNumber
	e.RawFinishReason = final.RawFinishReason
	e.ReasoningText = final.ReasoningText
	e.Request = final.Request
	e.FinalResponse = final.Response
	e.Steps = append([]types.StepResult(nil), steps...)
	e.FinalStep = &final
}
