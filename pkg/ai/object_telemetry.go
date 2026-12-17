package ai

import (
	"context"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// objectTelemetryStep is the telemetry of the single model call of a
// generateObject/streamObject call. TS generateObject/streamObject send the
// telemetry dispatcher onStart, onObjectStepStart, onObjectStepEnd, then
// onEnd, or onError on failure: no step, language-model-call or step-error
// event (generate-object.ts, stream-object.ts). An integration's onError
// closes the spans the object step opened.
type objectTelemetryStep struct {
	// modelCallCtx is the context the provider call runs in: the one the
	// integrations returned from OnObjectStepStart.
	modelCallCtx  context.Context
	callID        string
	operationType string
	start         time.Time
}

// fireObjectStepStart sends the object step start to the telemetry
// integrations immediately before the provider call.
func fireObjectStepStart(
	ctx context.Context,
	operationType, callID string,
	model provider.LanguageModel,
	genOpts *provider.GenerateOptions,
	settings *telemetry.Options,
	providerOptions map[string]interface{},
	headers map[string]string,
) objectTelemetryStep {
	modelCallCtx := telemetry.FireOnObjectStepStart(ctx, telemetry.ObjectStepStartEvent{
		Settings:        settings,
		CallID:          callID,
		OperationType:   operationType,
		StepNumber:      0,
		ModelProvider:   model.Provider(),
		ModelID:         model.ModelID(),
		ProviderOptions: providerOptions,
		Headers:         headers,
		PromptMessages:  genOpts.Prompt.Messages,
		System:          genOpts.Prompt.System,
	})
	return objectTelemetryStep{modelCallCtx: modelCallCtx, callID: callID, operationType: operationType, start: time.Now()}
}

// fireObjectStepEnd sends the object step end, built from the step event the
// call's OnStepEnd callback received (TS notify([onStepEnd,
// telemetry.onObjectStepEnd]) with one event).
func fireObjectStepEnd(step objectTelemetryStep, settings *telemetry.Options, e ObjectOnStepFinishEvent) {
	telemetry.FireOnObjectStepEnd(step.modelCallCtx, telemetry.ObjectStepEndEvent{
		Settings:         settings,
		CallID:           step.callID,
		OperationType:    step.operationType,
		StepNumber:       e.StepNumber,
		ModelProvider:    e.Provider,
		ModelID:          e.ModelID,
		FinishReason:     string(e.FinishReason),
		Usage:            telemetryUsageFromUsage(e.Usage),
		ObjectText:       e.ObjectText,
		Reasoning:        e.Reasoning,
		Warnings:         e.Warnings,
		Request:          objectStepRequest(e.Request),
		Response:         objectStepResponse(e.Response),
		ProviderMetadata: e.ProviderMetadata,
		MsToFirstChunk:   e.MsToFirstChunk,
	})
}

// objectStepRequest is the request metadata without messages (TS
// Omit<LanguageModelRequestMetadata, 'messages'>).
func objectStepRequest(r GenerateStepRequest) types.StepRequest {
	return types.StepRequest{URL: r.URL, Body: r.Body}
}

// objectStepResponse is the response metadata without messages (TS
// Omit<LanguageModelResponseMetadata, 'messages'>).
func objectStepResponse(r GenerateStepResponse) types.StepResponse {
	return types.StepResponse{ID: r.ID, Timestamp: r.Timestamp, ModelID: r.ModelID, Headers: r.Headers, Body: r.Body}
}
