package telemetry

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ObjectStepStartEvent is passed to ObjectStepStartHandler.OnObjectStepStart
// when the single model call of GenerateObject / StreamObject begins (TS
// GenerateObjectStepStartEvent, Telemetry.onObjectStepStart). Object calls
// fire no step or language-model-call events: OnStart, this event, the
// matching ObjectStepEndEvent, then OnEnd, or OnError on failure.
type ObjectStepStartEvent struct {
	Settings *Settings
	// CallID identifies the call (see TelemetryStartEvent.CallID).
	CallID string
	// OperationType is "ai.generateObject" or "ai.streamObject". TS keeps it
	// in the integration's call state from onStart; Go also sends it here.
	OperationType string
	// StepNumber is always 0: an object call has one step.
	StepNumber    int
	ModelProvider string
	ModelID       string
	// ProviderOptions and Headers are the call's options (TS
	// providerOptions, headers).
	ProviderOptions map[string]interface{}
	Headers         map[string]string
	// PromptMessages and System are the provider prompt (TS promptMessages,
	// a LanguageModelV4Prompt whose leading system message is System). Both
	// are inputs: hidden when inputs are not recorded.
	PromptMessages []types.Message
	System         string

	// AIVersion is set by FireOnObjectStepStart (TS aiVersion).
	AIVersion string
}

// ObjectStepEndEvent is passed to ObjectStepEndHandler.OnObjectStepEnd when
// the model call of GenerateObject / StreamObject has returned, with the raw
// result before JSON parsing and schema validation (TS
// GenerateObjectStepEndEvent, Telemetry.onObjectStepEnd).
type ObjectStepEndEvent struct {
	Settings      *Settings
	CallID        string
	OperationType string
	StepNumber    int
	ModelProvider string
	ModelID       string
	FinishReason  string
	Usage         TelemetryUsage
	// ObjectText is the model's raw text (an output).
	ObjectText string
	// Reasoning is the model's reasoning text, "" when none (an output).
	Reasoning string
	Warnings  []types.Warning
	// Request and Response are the request and response metadata, without
	// messages (TS Omit<..., 'messages'>).
	Request          types.StepRequest
	Response         types.StepResponse
	ProviderMetadata map[string]interface{}
	// MsToFirstChunk is the time from the start of the stream to its first
	// chunk; nil for GenerateObject (TS msToFirstChunk: undefined).
	MsToFirstChunk *int64

	// AIVersion is set by FireOnObjectStepEnd (TS aiVersion).
	AIVersion string
}

// ObjectStepStartHandler is implemented by an integration that observes the
// model call of GenerateObject / StreamObject (TS onObjectStepStart). The
// returned context is the one the provider call runs in.
type ObjectStepStartHandler interface {
	OnObjectStepStart(ctx context.Context, e ObjectStepStartEvent) context.Context
}

// ObjectStepEndHandler is implemented by an integration that observes the end
// of the model call of GenerateObject / StreamObject (TS onObjectStepEnd).
type ObjectStepEndHandler interface {
	OnObjectStepEnd(ctx context.Context, e ObjectStepEndEvent)
}

// StepStartEvent returns e as the step-start event object calls fired before
// v0.6.0, for an integration that handled them in OnStepStart.
func (e ObjectStepStartEvent) StepStartEvent() TelemetryStepStartEvent {
	return TelemetryStepStartEvent{
		Settings:       e.Settings,
		CallID:         e.CallID,
		OperationType:  e.OperationType,
		StepNumber:     e.StepNumber,
		ModelProvider:  e.ModelProvider,
		ModelID:        e.ModelID,
		PromptMessages: e.PromptMessages,
		System:         e.System,
		AIVersion:      e.AIVersion,
	}
}

// StepEndEvent returns e as the step-end event object calls fired before
// v0.6.0, for an integration that handled them in OnStepEnd: Text is the
// object text; the reasoning, warnings, request and response metadata, which
// that event did not carry, are left out (only their response id, model and
// timestamp are kept, as before).
func (e ObjectStepEndEvent) StepEndEvent() TelemetryStepEndEvent {
	return TelemetryStepEndEvent{
		Settings:          e.Settings,
		CallID:            e.CallID,
		OperationType:     e.OperationType,
		StepNumber:        e.StepNumber,
		FinishReason:      e.FinishReason,
		Usage:             e.Usage,
		Text:              e.ObjectText,
		ProviderMetadata:  e.ProviderMetadata,
		ResponseID:        e.Response.ID,
		ResponseModelID:   e.Response.ModelID,
		ResponseTimestamp: e.Response.Timestamp,
		Performance:       LanguageModelCallPerformance{TimeToFirstOutputMs: e.MsToFirstChunk},
		AIVersion:         e.AIVersion,
	}
}

// FireOnObjectStepStart sends e to every registered integration that
// implements ObjectStepStartHandler, threading ctx through them, after the
// recording flags and credential redaction have filtered it (FilterEvent).
// The provider call runs in the returned ctx. The `ai:telemetry` diagnostic
// message (onObjectStepStart) is published by GenerateObject / StreamObject
// with their callback event, so this function publishes none.
func FireOnObjectStepStart(ctx context.Context, e ObjectStepStartEvent) context.Context {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return ctx
	}
	e = FilterEvent(e, e.Settings)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(ObjectStepStartHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { ctx = handler.OnObjectStepStart(ctx, e) }, nil)
		}
	}
	return ctx
}

// FireOnObjectStepEnd sends e to every registered integration that implements
// ObjectStepEndHandler, after FilterEvent. Like FireOnObjectStepStart it
// publishes no diagnostic message (GenerateObject / StreamObject publish
// onObjectStepFinish with their callback event).
func FireOnObjectStepEnd(ctx context.Context, e ObjectStepEndEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(ObjectStepEndHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnObjectStepEnd(ctx, e) }, nil)
		}
	}
}

// OnObjectStepStart opens the "chat {model}" span of an object call under the
// root span (TS OpenTelemetry.onObjectStepStart); no step span.
func (i OpenTelemetry) OnObjectStepStart(ctx context.Context, e ObjectStepStartEvent) context.Context {
	return i.OnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{
		Settings:      e.Settings,
		CallID:        e.CallID,
		ModelProvider: e.ModelProvider,
		ModelID:       e.ModelID,
		Prompt:        types.Prompt{System: e.System, Messages: e.PromptMessages},
		System:        e.System,
		AIVersion:     e.AIVersion,
	})
}

// OnObjectStepEnd records the response on the chat span of an object call and
// ends it (TS OpenTelemetry.onObjectStepEnd): gen_ai.response.model is the
// response's model (the requested one when the response names none).
func (i OpenTelemetry) OnObjectStepEnd(ctx context.Context, e ObjectStepEndEvent) {
	modelID := e.Response.ModelID
	if modelID == "" {
		modelID = e.ModelID
	}
	var content []types.ContentPart
	if e.ObjectText != "" {
		content = []types.ContentPart{types.TextContent{Text: e.ObjectText}}
	}
	i.OnLanguageModelCallEnd(ctx, LanguageModelCallEndEvent{
		Settings:         e.Settings,
		CallID:           e.CallID,
		ModelProvider:    e.ModelProvider,
		ModelID:          modelID,
		FinishReason:     e.FinishReason,
		Usage:            e.Usage,
		Content:          content,
		ResponseID:       e.Response.ID,
		ProviderMetadata: e.ProviderMetadata,
		RequestURL:       e.Request.URL,
		AIVersion:        e.AIVersion,
	})
}

// OnObjectStepStart opens the doGenerate / doStream span of an object call
// (TS LegacyOpenTelemetry.onObjectStepStart).
func (i LegacyOpenTelemetry) OnObjectStepStart(ctx context.Context, e ObjectStepStartEvent) context.Context {
	return i.OnStepStart(ctx, e.StepStartEvent())
}

// OnObjectStepEnd records the object step result and ends its span (TS
// LegacyOpenTelemetry.onObjectStepEnd).
func (i LegacyOpenTelemetry) OnObjectStepEnd(ctx context.Context, e ObjectStepEndEvent) {
	i.OnStepEnd(ctx, e.StepEndEvent())
}

var (
	_ ObjectStepStartHandler = OpenTelemetry{}
	_ ObjectStepEndHandler   = OpenTelemetry{}
	_ ObjectStepStartHandler = LegacyOpenTelemetry{}
	_ ObjectStepEndHandler   = LegacyOpenTelemetry{}
)
