package ai

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// StepEndCallback is the portable step-end callback shape: a function that
// receives an OnStepFinishEvent when an LLM step ends. It is a true type
// alias, so one function value is assignable, without conversion, to every
// field that takes this shape:
//
//   - GenerateTextOptions.OnStepEndEvent
//   - StreamTextOptions.OnStepEndEvent
//   - agent.AgentConfig.OnStepEndEvent
//   - agent.AgentGenerateOptions.OnStepEnd
//   - workflow.WorkflowAgent.OnStepEnd (and the workflow call options)
//   - harness.Callbacks.OnStepEnd
//
// It mirrors the TypeScript onStepEnd callback. The StepResult-shaped
// OnStepEnd on GenerateTextOptions and StreamTextOptions stays supported; see
// OnStepFinishEvent.StepResult and StepEndFromStepResult to move between the
// two shapes.
type StepEndCallback = func(ctx context.Context, e OnStepFinishEvent)

// EndCallback is the portable end-of-call callback shape: a function that
// receives an OnFinishEvent when a call has finished all its steps. It is a
// true type alias for the shape of GenerateTextOptions.OnEndEvent,
// StreamTextOptions.OnEndEvent, agent.AgentConfig.OnEndEvent,
// agent.AgentGenerateOptions.OnEnd and harness.Callbacks.OnEnd.
//
// The finish callbacks have the same split as the step-end callbacks: the
// event-shaped OnEndEvent and the result-shaped OnEnd, which receives
// (ctx, *GenerateTextResult, userContext). There is no conversion helper:
// the result carries more than the event, so the event cannot rebuild it.
type EndCallback = func(ctx context.Context, e OnFinishEvent)

// StepResult returns the step the event describes as a types.StepResult, the
// value the StepResult-shaped OnStepEnd receives for the same step.
//
// GenerateText and StreamText fill the event from the step result, so the
// two agree on every field the event carries. These StepResult fields are not
// carried by the event and stay at their zero value:
//
//   - ContextManagement (the Anthropic context-management metadata)
//
// The event's ExperimentalContext is a deprecated twin of RuntimeContext and
// is not read. ResponseMessages, the deprecated twin of Response.Messages, is
// set from Response.Messages as the agent loops do. Response headers come
// from Response.Headers, not the deprecated ResponseHeaders field.
//
// The slices, maps and interface values are shared with the event, not
// copied, and the event shares them with the call's own step result: the
// StepResult-shaped OnStepEnd callback gets the same backing arrays today. A
// callback must treat them as read-only; copy before modifying, or a later
// step, the result's Steps and the other callbacks see the change.
func (e OnStepFinishEvent) StepResult() types.StepResult {
	return types.StepResult{
		CallID:                       e.CallID,
		StepNumber:                   e.StepNumber,
		ExperimentalSteeringMessages: e.ExperimentalSteeringMessages,
		Model:                        e.Model,
		Text:                         e.Text,
		Content:                      e.Content,
		Reasoning:                    e.Reasoning,
		ReasoningText:                e.ReasoningText,
		Files:                        e.Files,
		ToolCalls:                    e.ToolCalls,
		StaticToolCalls:              e.StaticToolCalls,
		DynamicToolCalls:             e.DynamicToolCalls,
		ToolResults:                  e.ToolResults,
		StaticToolResults:            e.StaticToolResults,
		DynamicToolResults:           e.DynamicToolResults,
		FinishReason:                 e.FinishReason,
		RawFinishReason:              e.RawFinishReason,
		Usage:                        e.Usage,
		Performance:                  e.Performance,
		Warnings:                     e.Warnings,
		Sources:                      e.Sources,
		Request:                      types.StepRequest{Body: e.Request.Body, Messages: e.Request.Messages, URL: e.Request.URL},
		Response: types.StepResponse{
			ID:        e.Response.ID,
			Timestamp: e.Response.Timestamp,
			ModelID:   e.Response.ModelID,
			Headers:   e.Response.Headers,
			Messages:  e.Response.Messages,
			Body:      e.Response.Body,
		},
		ResponseMessages: e.Response.Messages,
		ProviderMetadata: e.ProviderMetadata,
		ToolsContext:     e.ToolsContext,
		RuntimeContext:   e.RuntimeContext,
	}
}

// StepEndFromStepResult adapts a function that takes a types.StepResult to the
// portable StepEndCallback shape. The adapter calls fn with the event's
// context and e.StepResult().
//
// It returns nil when fn is nil, so the result can be assigned to an option
// field without a nil check.
func StepEndFromStepResult(fn func(ctx context.Context, step types.StepResult)) StepEndCallback {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, e OnStepFinishEvent) {
		fn(ctx, e.StepResult())
	}
}
