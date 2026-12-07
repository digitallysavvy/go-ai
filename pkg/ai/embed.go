package ai

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// newCallID generates the call ID that correlates start/finish events: "call-"
// plus 24 random alphanumerics, the TS createIdGenerator({prefix: 'call',
// size: 24}) default every AI SDK operation uses for callId.
func newCallID() string { return newPrefixedID("call") }

// newTextID is TS generateText/streamText's default generateId,
// createIdGenerator({prefix: 'aitxt', size: 24}): generated response,
// approval and part IDs.
func newTextID() string { return newPrefixedID("aitxt") }

// newObjectID is TS generateObject/streamObject's default generateId,
// createIdGenerator({prefix: 'aiobj', size: 24}).
func newObjectID() string { return newPrefixedID("aiobj") }

// newPrefixedID returns prefix, "-" and 24 random alphanumerics.
func newPrefixedID(prefix string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = defaultIDAlphabet[int(b[i])%len(defaultIDAlphabet)]
	}
	return prefix + "-" + string(b)
}

func warningsOrEmpty(warnings []types.Warning) []types.Warning {
	if warnings == nil {
		return []types.Warning{}
	}
	return warnings
}

// EmbedOnStartEvent is emitted before calling the embedding model.
type EmbedOnStartEvent struct {
	// CallID is a unique identifier for this embedding call, correlates with EmbedOnFinishEvent.
	CallID string
	// OperationID is the canonical operation name (e.g. "ai.embed").
	OperationID string
	// Provider and ModelID identify the model.
	Provider string
	ModelID  string
	// RuntimeContext is the user-defined runtime context passed via the
	// options (unfiltered; telemetry only receives IncludeRuntimeContext keys).
	RuntimeContext interface{}
	// Values are the input texts being embedded (single value for Embed,
	// multiple for EmbedMany).
	Values []string
	// Dimensions is the requested output dimensions, when specified.
	Dimensions *int
	// MaxRetries is the configured retry limit (0 if not set).
	MaxRetries int
	// Ctx is the context passed to Embed / EmbedMany.
	Ctx context.Context
	// Headers are any extra HTTP headers forwarded to the model.
	Headers map[string]string
	// ProviderOptions holds provider-specific options keyed by provider name.
	// Example: map[string]interface{}{"openai": map[string]interface{}{"dimensions": 256}}
	ProviderOptions map[string]interface{}
	// TelemetryEnabled indicates whether telemetry is active for this call.
	TelemetryEnabled bool
	// IsEnabled mirrors TelemetryEnabled for TS SDK API parity.
	IsEnabled bool
	// RecordInputs indicates whether inputs are recorded in telemetry.
	RecordInputs bool
	// RecordOutputs indicates whether outputs are recorded in telemetry.
	RecordOutputs bool
	// FunctionID is the telemetry function identifier for grouping related operations.
	FunctionID string
	// Metadata holds additional telemetry key-value pairs.
	Metadata map[string]any
}

// EmbedOnFinishEvent is emitted after the embedding model returns.
type EmbedOnFinishEvent struct {
	// CallID matches the CallID in the corresponding EmbedOnStartEvent.
	CallID string
	// OperationID is the canonical operation name.
	OperationID string
	// Provider and ModelID identify the model.
	Provider string
	ModelID  string
	// RuntimeContext is the user-defined runtime context passed via the
	// options (unfiltered; telemetry only receives IncludeRuntimeContext keys).
	RuntimeContext interface{}
	// Value echoes the input(s) that were embedded (single string for Embed, slice for EmbedMany).
	Value []string
	// Embeddings contains the resulting vectors (one per input value).
	Embeddings [][]float64
	// Usage reports token consumption for this call.
	Usage types.EmbeddingUsage
	// Warnings are any non-fatal warnings emitted by the provider.
	Warnings []types.Warning
	// ProviderMetadata holds arbitrary provider-specific JSON metadata.
	ProviderMetadata json.RawMessage
	// Responses holds the HTTP response metadata from the provider.
	// Length 1 for Embed; one entry per batch request for EmbedMany.
	Responses []types.EmbeddingResponse
	// IsEnabled indicates whether telemetry was active for this call.
	IsEnabled bool
	// RecordInputs indicates whether inputs are recorded in telemetry.
	RecordInputs bool
	// RecordOutputs indicates whether outputs are recorded in telemetry.
	RecordOutputs bool
	// FunctionID is the telemetry function identifier.
	FunctionID string
	// Metadata holds additional telemetry key-value pairs.
	Metadata map[string]any
}

// EmbedStartEvent is the canonical name for EmbedOnStartEvent (TS parity,
// 29d8cf4 event renames).
type EmbedStartEvent = EmbedOnStartEvent

// EmbedEndEvent is the canonical name for EmbedOnFinishEvent (TS parity,
// 29d8cf4 event renames).
type EmbedEndEvent = EmbedOnFinishEvent

// EmbedOptions contains options for embedding generation
type EmbedOptions struct {
	// Model to use for embedding
	Model provider.EmbeddingModel

	// Input text to embed
	Input string

	// MaxRetries is the number of times to retry a model call on a retryable
	// provider failure (HTTP 408/409/429/5xx), with exponential backoff that
	// respects retry-after headers. nil means unset and defaults to 2 (TS
	// default); 0 disables retries; negative values are rejected. This
	// mirrors the *int convention used by GenerateTextOptions.MaxRetries.
	MaxRetries *int

	// RuntimeContext is user-defined context passed to the start/end callbacks
	// unchanged and, filtered by Telemetry.IncludeRuntimeContext, to telemetry.
	// Treat it as immutable.
	RuntimeContext interface{}

	// Headers are additional HTTP headers forwarded to the model on each request.
	Headers map[string]string

	// ProviderOptions holds provider-specific options forwarded to the model.
	// Keyed by provider name, e.g. map[string]interface{}{"openai": map[string]interface{}{"dimensions": 256}}.
	ProviderOptions map[string]interface{}

	// Dimensions is the requested number of output dimensions for the
	// embeddings. Must be a positive integer when set. Support and allowed
	// values depend on the model and provider. nil leaves it unspecified.
	Dimensions *int

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// Telemetry configuration for observability.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings

	// OnStart is called before the embedding model is invoked.
	OnStart func(event EmbedOnStartEvent)

	// ExperimentalOnStart is a deprecated alias for OnStart.
	//
	// Deprecated: use OnStart.
	ExperimentalOnStart func(event EmbedOnStartEvent)

	// OnEnd is called after the embedding model returns.
	OnEnd func(event EmbedOnFinishEvent)

	// ExperimentalOnEnd is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	ExperimentalOnEnd func(event EmbedOnFinishEvent)

	// ExperimentalOnFinish is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	ExperimentalOnFinish func(event EmbedOnFinishEvent)
}

// EmbedResult contains the result of an embedding operation
type EmbedResult struct {
	// Value is the text that was embedded (TS EmbedResult.value).
	Value string

	// Embedding vector
	Embedding []float64

	// Usage information
	Usage types.EmbeddingUsage

	// Warnings are any non-fatal warnings emitted by the provider.
	Warnings []types.Warning

	// ProviderMetadata holds provider-specific metadata returned by the model.
	ProviderMetadata map[string]interface{}

	// Response holds the HTTP response metadata (headers, body) of the model call.
	Response types.EmbeddingResponse
}

// Embed generates an embedding for a single text input
func Embed(ctx context.Context, opts EmbedOptions) (*EmbedResult, error) {
	// Validate options
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	// TS embed() does not reject an empty value; it reaches the provider.
	if err := validateEmbeddingDimensions(opts.Dimensions); err != nil {
		return nil, err
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}
	resolvedMaxRetries := preparedMaxRetries(opts.MaxRetries)
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	// TS embed(): headersWithUserAgent = withUserAgentSuffix(headers ?? {}, `ai/${VERSION}`).
	opts.Headers = version.WithUserAgentSuffix(opts.Headers, version.UserAgent())

	// Generate a unique call ID for correlating start/finish events.
	callID := newCallID()

	// Extract telemetry fields for callback population.
	telEnabled := opts.ExperimentalTelemetry != nil && telemetry.Enabled(opts.ExperimentalTelemetry)
	var telFuncID string
	var telRecordInputs, telRecordOutputs bool
	if opts.ExperimentalTelemetry != nil {
		telFuncID = opts.ExperimentalTelemetry.FunctionID
		// The event carries TS telemetry?.recordInputs: unset reads as false.
		telRecordInputs = opts.ExperimentalTelemetry.RecordInputs != nil && *opts.ExperimentalTelemetry.RecordInputs
		telRecordOutputs = opts.ExperimentalTelemetry.RecordOutputs != nil && *opts.ExperimentalTelemetry.RecordOutputs
	}

	// Fire ExperimentalOnStart callback
	startEvent := EmbedOnStartEvent{
		CallID:           callID,
		OperationID:      "ai.embed",
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		RuntimeContext:   opts.RuntimeContext,
		Values:           []string{opts.Input},
		Dimensions:       opts.Dimensions,
		MaxRetries:       resolvedMaxRetries,
		Ctx:              ctx,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		TelemetryEnabled: telEnabled,
		IsEnabled:        telEnabled,
		RecordInputs:     telRecordInputs,
		RecordOutputs:    telRecordOutputs,
		FunctionID:       telFuncID,
	}
	if telemetry.Enabled(opts.ExperimentalTelemetry) {
		telemetry.PublishDiagnostic(ctx, telemetry.DiagnosticEventOnEmbedStart, telemetry.FilterEvent(startEvent, opts.ExperimentalTelemetry))
	}
	if opts.OnStart != nil {
		_ = guard.Call("callback", func() { opts.OnStart(startEvent) })
	} else if opts.ExperimentalOnStart != nil {
		_ = guard.Call("callback", func() { opts.ExperimentalOnStart(startEvent) })
	}
	ctx = telemetry.FireOnStart(ctx, telemetry.TelemetryStartEvent{
		CallID:         callID,
		OperationType:  "ai.embed",
		ModelProvider:  opts.Model.Provider(),
		ModelID:        opts.Model.ModelID(),
		Settings:       opts.ExperimentalTelemetry,
		Prompt:         telemetryInputValue(opts.ExperimentalTelemetry, opts.Input),
		Dimensions:     opts.Dimensions,
		Headers:        opts.Headers,
		MaxRetries:     &resolvedMaxRetries,
		RuntimeContext: telemetryRuntimeContext(opts.ExperimentalTelemetry, opts.RuntimeContext),
		ToolsContext:   map[string]interface{}{},
	})

	// Build provider-level options.
	embedModelOpts := &provider.EmbedModelOptions{
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
		Dimensions:      opts.Dimensions,
	}

	// Call the model (with retries). Mirrors TS embed(): the embed-call
	// telemetry events and the empty-embedding check run inside the retry.
	var result *types.EmbeddingResult
	err := withEmbedRetry(ctx, resolvedMaxRetries, func(callCtx context.Context) error {
		embedCallID := newCallID()
		telemetry.FireOnEmbedStart(callCtx, telemetry.EmbeddingModelCallStartEvent{
			Settings:      opts.ExperimentalTelemetry,
			CallID:        callID,
			EmbedCallID:   embedCallID,
			OperationID:   "ai.embed.doEmbed",
			ModelProvider: opts.Model.Provider(),
			ModelID:       opts.Model.ModelID(),
			Values:        []string{opts.Input},
			Dimensions:    opts.Dimensions,
		})
		res, callErr := opts.Model.DoEmbed(callCtx, opts.Input, embedModelOpts)
		if callErr != nil {
			// TS embed()'s try/catch rethrows the doEmbed error unmodified
			// (`catch (error) { ...; throw error; }`) — no "embedding
			// failed: " message wrapping. Once retries are exhausted, the
			// caller sees exactly the RetryError the retry utility builds
			// around this raw error.
			//
			// Close THIS attempt's span immediately, with error status, so a
			// later retry attempt's success doesn't leave it open forever
			// (OnEnd never sweeps leftover per-attempt spans — see the doc
			// comment on EmbeddingModelCallEndEvent).
			telemetry.FireOnEmbedEnd(callCtx, telemetry.EmbeddingModelCallEndEvent{
				Settings:      opts.ExperimentalTelemetry,
				CallID:        callID,
				EmbedCallID:   embedCallID,
				OperationID:   "ai.embed.doEmbed",
				ModelProvider: opts.Model.Provider(),
				ModelID:       opts.Model.ModelID(),
				Values:        []string{opts.Input},
				Error:         callErr,
			})
			return callErr
		}
		// TS `modelResponse.embeddings[0] == null`: only a missing embedding
		// is rejected; an empty vector is returned as is.
		embeddings := [][]float64{}
		var usage types.EmbeddingUsage
		if res != nil {
			usage = res.Usage
			if res.Embedding != nil {
				embeddings = [][]float64{res.Embedding}
			}
		}
		telemetry.FireOnEmbedEnd(callCtx, telemetry.EmbeddingModelCallEndEvent{
			Settings:      opts.ExperimentalTelemetry,
			CallID:        callID,
			EmbedCallID:   embedCallID,
			OperationID:   "ai.embed.doEmbed",
			ModelProvider: opts.Model.Provider(),
			ModelID:       opts.Model.ModelID(),
			Values:        []string{opts.Input},
			Embeddings:    embeddings,
			Usage:         usage,
		})
		if res == nil || res.Embedding == nil {
			// TS 27f6d7a: reject embedding responses with no embeddings.
			return providererrors.NewInvalidResponseDataError(embeddings, "No embedding generated.")
		}
		result = res
		return nil
	})
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		return nil, err
	}

	embedResult := &EmbedResult{
		Value:            opts.Input,
		Embedding:        result.Embedding,
		Usage:            result.Usage,
		Warnings:         warningsOrEmpty(result.Warnings),
		ProviderMetadata: result.ProviderMetadata,
		Response:         result.Response,
	}

	logModelWarnings(embedResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	// Fire ExperimentalOnFinish callback
	finishEvent := EmbedOnFinishEvent{
		CallID:           callID,
		OperationID:      "ai.embed",
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		RuntimeContext:   opts.RuntimeContext,
		Value:            []string{opts.Input},
		Embeddings:       [][]float64{embedResult.Embedding},
		Usage:            embedResult.Usage,
		Warnings:         embedResult.Warnings,
		ProviderMetadata: providerMetadataRaw(result.ProviderMetadata),
		Responses:        []types.EmbeddingResponse{result.Response},
		IsEnabled:        telEnabled,
		RecordInputs:     telRecordInputs,
		RecordOutputs:    telRecordOutputs,
		FunctionID:       telFuncID,
	}
	if telemetry.Enabled(opts.ExperimentalTelemetry) {
		telemetry.PublishDiagnostic(ctx, telemetry.DiagnosticEventOnEmbedEnd, telemetry.FilterEvent(finishEvent, opts.ExperimentalTelemetry))
	}
	if opts.OnEnd != nil {
		_ = guard.Call("callback", func() { opts.OnEnd(finishEvent) })
	} else {
		if opts.ExperimentalOnEnd != nil {
			_ = guard.Call("callback", func() { opts.ExperimentalOnEnd(finishEvent) })
		}
		if opts.ExperimentalOnFinish != nil {
			_ = guard.Call("callback", func() { opts.ExperimentalOnFinish(finishEvent) })
		}
	}
	telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
		CallID:        callID,
		OperationType: "ai.embed",
		Settings:      opts.ExperimentalTelemetry,
		FinishReason:  string(types.FinishReasonStop),
		ModelProvider: opts.Model.Provider(),
		ModelID:       opts.Model.ModelID(),
		Text:          "",
		Usage:         telemetryUsageFromEmbeddingUsage(embedResult.Usage, embeddingUsageAbsent(result.Usage)),
		Embedding:     embedResult.Embedding,
	})

	return embedResult, nil
}

// EmbedManyOptions contains options for batch embedding generation
type EmbedManyOptions struct {
	// Model to use for embedding
	Model provider.EmbeddingModel

	// Input texts to embed
	Inputs []string

	// MaxParallelCalls is the maximum number of concurrent model calls when the
	// request is split into several calls (because of MaxEmbeddingsPerCall or
	// the model's MaxInputBytesPerCall budget) and the model supports parallel
	// calls. 0 means unlimited (TS default Infinity); negative values are rejected.
	MaxParallelCalls int

	// MaxRetries is the number of times to retry a model call on a retryable
	// provider failure (HTTP 408/409/429/5xx), with exponential backoff that
	// respects retry-after headers. nil means unset and defaults to 2 (TS
	// default); 0 disables retries; negative values are rejected. This
	// mirrors the *int convention used by GenerateTextOptions.MaxRetries.
	MaxRetries *int

	// RuntimeContext is user-defined context passed to the start/end callbacks
	// unchanged and, filtered by Telemetry.IncludeRuntimeContext, to telemetry.
	// Treat it as immutable.
	RuntimeContext interface{}

	// Headers are additional HTTP headers forwarded to the model on each request.
	Headers map[string]string

	// ProviderOptions holds provider-specific options forwarded to the model.
	// Keyed by provider name, e.g. map[string]interface{}{"openai": map[string]interface{}{"dimensions": 256}}.
	ProviderOptions map[string]interface{}

	// Dimensions is the requested number of output dimensions for the
	// embeddings. Must be a positive integer when set. Support and allowed
	// values depend on the model and provider. nil leaves it unspecified.
	Dimensions *int

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// Telemetry configuration for observability.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings

	// OnStart is called before the embedding model is invoked.
	OnStart func(event EmbedOnStartEvent)

	// ExperimentalOnStart is a deprecated alias for OnStart.
	//
	// Deprecated: use OnStart.
	ExperimentalOnStart func(event EmbedOnStartEvent)

	// OnEnd is called after the embedding model returns.
	OnEnd func(event EmbedOnFinishEvent)

	// ExperimentalOnEnd is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	ExperimentalOnEnd func(event EmbedOnFinishEvent)

	// ExperimentalOnFinish is a deprecated alias for OnEnd.
	//
	// Deprecated: use OnEnd.
	ExperimentalOnFinish func(event EmbedOnFinishEvent)
}

// EmbedManyResult contains the result of a batch embedding operation
type EmbedManyResult struct {
	// Values are the texts that were embedded, in input order (TS
	// EmbedManyResult.values).
	Values []string

	// Embeddings for each input
	Embeddings [][]float64

	// Usage information (summed across all model calls).
	Usage types.EmbeddingUsage

	// Warnings are any non-fatal warnings emitted by the provider
	// (aggregated across all model calls).
	Warnings []types.Warning

	// ProviderMetadata holds provider-specific metadata returned by the model,
	// shallow-merged per provider key across all model calls.
	ProviderMetadata map[string]interface{}

	// Responses holds the HTTP response metadata, one entry per model call.
	Responses []types.EmbeddingResponse
}

// EmbedMany generates embeddings for multiple text inputs.
//
// Mirrors TS embedMany: when the model has a limit on the number of
// embeddings per call (MaxEmbeddingsPerCall > 0) or exposes a UTF-8 input
// byte budget (provider.EmbeddingModelMaxInputBytesPerCall), the inputs are
// split into several model calls. When the model supports parallel calls the
// batches run concurrently, bounded by MaxParallelCalls. Each call is retried
// independently (MaxRetries), and each response must contain exactly one
// embedding per value of its batch.
func EmbedMany(ctx context.Context, opts EmbedManyOptions) (*EmbedManyResult, error) {
	// Validate options
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	// TS embedMany does not special-case an empty values array: it falls
	// through to model.doEmbed({values: []}) (or an empty batch split) and
	// returns an empty result. Match that instead of erroring.
	if err := validateEmbeddingDimensions(opts.Dimensions); err != nil {
		return nil, err
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}
	resolvedMaxRetries := preparedMaxRetries(opts.MaxRetries)
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	// TS embedMany(): headersWithUserAgent = withUserAgentSuffix(headers ?? {}, `ai/${VERSION}`).
	opts.Headers = version.WithUserAgentSuffix(opts.Headers, version.UserAgent())

	// Generate a unique call ID for correlating start/finish events.
	callID := newCallID()

	// Extract telemetry fields for callback population.
	telEnabled := opts.ExperimentalTelemetry != nil && telemetry.Enabled(opts.ExperimentalTelemetry)
	var telFuncID string
	var telRecordInputs, telRecordOutputs bool
	if opts.ExperimentalTelemetry != nil {
		telFuncID = opts.ExperimentalTelemetry.FunctionID
		// The event carries TS telemetry?.recordInputs: unset reads as false.
		telRecordInputs = opts.ExperimentalTelemetry.RecordInputs != nil && *opts.ExperimentalTelemetry.RecordInputs
		telRecordOutputs = opts.ExperimentalTelemetry.RecordOutputs != nil && *opts.ExperimentalTelemetry.RecordOutputs
	}

	// Fire ExperimentalOnStart callback
	startEvent := EmbedOnStartEvent{
		CallID:           callID,
		OperationID:      "ai.embedMany",
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		RuntimeContext:   opts.RuntimeContext,
		Values:           opts.Inputs,
		Dimensions:       opts.Dimensions,
		MaxRetries:       resolvedMaxRetries,
		Ctx:              ctx,
		Headers:          opts.Headers,
		ProviderOptions:  opts.ProviderOptions,
		TelemetryEnabled: telEnabled,
		IsEnabled:        telEnabled,
		RecordInputs:     telRecordInputs,
		RecordOutputs:    telRecordOutputs,
		FunctionID:       telFuncID,
	}
	if telemetry.Enabled(opts.ExperimentalTelemetry) {
		telemetry.PublishDiagnostic(ctx, telemetry.DiagnosticEventOnEmbedStart, telemetry.FilterEvent(startEvent, opts.ExperimentalTelemetry))
	}
	if opts.OnStart != nil {
		_ = guard.Call("callback", func() { opts.OnStart(startEvent) })
	} else if opts.ExperimentalOnStart != nil {
		_ = guard.Call("callback", func() { opts.ExperimentalOnStart(startEvent) })
	}
	ctx = telemetry.FireOnStart(ctx, telemetry.TelemetryStartEvent{
		CallID:         callID,
		OperationType:  "ai.embedMany",
		ModelProvider:  opts.Model.Provider(),
		ModelID:        opts.Model.ModelID(),
		Settings:       opts.ExperimentalTelemetry,
		Prompt:         telemetryInputValue(opts.ExperimentalTelemetry, opts.Inputs),
		ValueCount:     len(opts.Inputs),
		Dimensions:     opts.Dimensions,
		Values:         opts.Inputs,
		Headers:        opts.Headers,
		MaxRetries:     &resolvedMaxRetries,
		RuntimeContext: telemetryRuntimeContext(opts.ExperimentalTelemetry, opts.RuntimeContext),
		ToolsContext:   map[string]interface{}{},
	})

	embedResult, usageMissing, err := embedManyCalls(ctx, opts, callID, resolvedMaxRetries)
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		return nil, err
	}

	embedResult.Values = opts.Inputs

	logModelWarnings(embedResult.Warnings, opts.Model.Provider(), opts.Model.ModelID())

	// Fire ExperimentalOnFinish callback
	finishEvent := EmbedOnFinishEvent{
		CallID:           callID,
		OperationID:      "ai.embedMany",
		Provider:         opts.Model.Provider(),
		ModelID:          opts.Model.ModelID(),
		RuntimeContext:   opts.RuntimeContext,
		Value:            opts.Inputs,
		Embeddings:       embedResult.Embeddings,
		Usage:            embedResult.Usage,
		Warnings:         embedResult.Warnings,
		ProviderMetadata: providerMetadataRaw(embedResult.ProviderMetadata),
		Responses:        embedResult.Responses,
		IsEnabled:        telEnabled,
		RecordInputs:     telRecordInputs,
		RecordOutputs:    telRecordOutputs,
		FunctionID:       telFuncID,
	}
	if telemetry.Enabled(opts.ExperimentalTelemetry) {
		telemetry.PublishDiagnostic(ctx, telemetry.DiagnosticEventOnEmbedEnd, telemetry.FilterEvent(finishEvent, opts.ExperimentalTelemetry))
	}
	if opts.OnEnd != nil {
		_ = guard.Call("callback", func() { opts.OnEnd(finishEvent) })
	} else {
		if opts.ExperimentalOnEnd != nil {
			_ = guard.Call("callback", func() { opts.ExperimentalOnEnd(finishEvent) })
		}
		if opts.ExperimentalOnFinish != nil {
			_ = guard.Call("callback", func() { opts.ExperimentalOnFinish(finishEvent) })
		}
	}
	telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
		CallID:        callID,
		OperationType: "ai.embedMany",
		Settings:      opts.ExperimentalTelemetry,
		FinishReason:  string(types.FinishReasonStop),
		ModelProvider: opts.Model.Provider(),
		ModelID:       opts.Model.ModelID(),
		Text:          "",
		Usage:         telemetryUsageFromEmbeddingUsage(embedResult.Usage, usageMissing),
		Embedding:     embedResult.Embeddings,
	})

	return embedResult, nil
}

// telemetryUsageFromEmbeddingUsage carries the embedding token count the legacy
// root span records as ai.usage.tokens (TS usage.tokens). A provider that
// reports no usage (TS NaN, Go zero) leaves it unset, like TS dropping the NaN
// attribute; a 0 the provider marked Reported (TS `usage: { tokens: 0 }`) is
// recorded. It reads the same counters, in the same order, as the nested
// doEmbed span (telemetry embeddingUsageTokens: Tokens, then InputTokens, then
// TotalTokens), so the root and the provider-call span record the same count
// as in TS, where both are usage.tokens.
//
// usageMissing marks a call where TS's usage.tokens is NaN (the single call,
// or any EmbedMany batch, sent no usage): the attribute is dropped whatever
// the result's v0.5.2 sum holds (coordinator ruling, round 87e).
func telemetryUsageFromEmbeddingUsage(usage types.EmbeddingUsage, usageMissing bool) telemetry.TelemetryUsage {
	// A NaN usage.tokens (TS sanitizeAttributeValue drops it) is left out,
	// whatever the Go-only counters hold.
	if usageMissing || math.IsNaN(usage.Tokens) {
		return telemetry.TelemetryUsage{}
	}
	tokens := usage.Tokens
	if math.IsNaN(tokens) || math.IsInf(tokens, 0) || tokens <= 0 {
		tokens = float64(usage.InputTokens)
		if tokens <= 0 {
			tokens = float64(usage.TotalTokens)
		}
	}
	if tokens <= 0 {
		if usage.Reported && !math.IsNaN(usage.Tokens) && !math.IsInf(usage.Tokens, 0) {
			zero := int64(0)
			return telemetry.TelemetryUsage{TotalTokens: &zero}
		}
		return telemetry.TelemetryUsage{}
	}
	total := int64(tokens)
	return telemetry.TelemetryUsage{TotalTokens: &total}
}

func telemetryInputValue(settings *TelemetrySettings, value interface{}) string {
	if !settings.ShouldRecordInputs() {
		return ""
	}
	if str, ok := value.(string); ok {
		return str
	}
	b, err := jsonstr.Marshal(value)
	if err != nil {
		return ""
	}
	return string(b)
}

// CosineSimilarity calculates the cosine similarity between two embeddings.
// Returns a value between -1 (opposite) and 1 (identical), or 0 if either
// vector is the zero vector (or both vectors are empty). Matches TS
// cosineSimilarity: only a length mismatch is an error.
func CosineSimilarity(a, b []float64) (float64, error) {
	if len(a) != len(b) {
		return 0, &providererrors.InvalidArgumentError{
			Field: "vector1,vector2",
			// TS cosineSimilarity: the lengths are the error's value, not
			// part of its message.
			Message: "Vectors must have the same length",
			Value:   map[string]interface{}{"vector1Length": len(a), "vector2Length": len(b)},
		}
	}

	if len(a) == 0 {
		return 0, nil
	}

	var dotProduct, normA, normB float64
	for i := range a {
		dotProduct += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}

	// Zero vector on either side yields similarity 0, not an error.
	if normA == 0 || normB == 0 {
		return 0, nil
	}

	return dotProduct / (math.Sqrt(normA) * math.Sqrt(normB)), nil
}

// EuclideanDistance calculates the Euclidean distance between two embeddings
// Returns a non-negative value where 0 means identical
func EuclideanDistance(a, b []float64) (float64, error) {
	if len(a) != len(b) {
		return 0, fmt.Errorf("embedding dimensions must match: %d != %d", len(a), len(b))
	}

	var sum float64
	for i := range a {
		diff := a[i] - b[i]
		sum += diff * diff
	}

	return math.Sqrt(sum), nil
}

// DotProduct calculates the dot product of two embeddings
func DotProduct(a, b []float64) (float64, error) {
	if len(a) != len(b) {
		return 0, fmt.Errorf("embedding dimensions must match: %d != %d", len(a), len(b))
	}

	var product float64
	for i := range a {
		product += a[i] * b[i]
	}

	return product, nil
}

// Normalize normalizes an embedding to unit length
func Normalize(embedding []float64) []float64 {
	var norm float64
	for _, v := range embedding {
		norm += v * v
	}
	norm = math.Sqrt(norm)

	if norm == 0 {
		return embedding
	}

	normalized := make([]float64, len(embedding))
	for i, v := range embedding {
		normalized[i] = v / norm
	}

	return normalized
}

// FindMostSimilar finds the most similar embedding to a query from a list
// Returns the index and similarity score
func FindMostSimilar(query []float64, candidates [][]float64) (index int, similarity float64, err error) {
	if len(candidates) == 0 {
		return -1, 0, fmt.Errorf("candidates list is empty")
	}

	maxSimilarity := -2.0 // Below minimum possible similarity
	maxIndex := -1

	for i, candidate := range candidates {
		sim, err := CosineSimilarity(query, candidate)
		if err != nil {
			return -1, 0, err
		}

		if sim > maxSimilarity {
			maxSimilarity = sim
			maxIndex = i
		}
	}

	return maxIndex, maxSimilarity, nil
}

// RankBySimilarity ranks embeddings by their similarity to a query
// Returns indices sorted by similarity (most similar first)
func RankBySimilarity(query []float64, candidates [][]float64) ([]int, []float64, error) {
	if len(candidates) == 0 {
		return []int{}, []float64{}, nil
	}

	// Calculate similarities
	type result struct {
		index      int
		similarity float64
	}

	results := make([]result, len(candidates))
	for i, candidate := range candidates {
		sim, err := CosineSimilarity(query, candidate)
		if err != nil {
			return nil, nil, err
		}
		results[i] = result{index: i, similarity: sim}
	}

	// Sort by similarity (descending); ties keep input order.
	sort.SliceStable(results, func(i, j int) bool { return results[i].similarity > results[j].similarity })

	// Extract indices and similarities
	indices := make([]int, len(results))
	similarities := make([]float64, len(results))
	for i, r := range results {
		indices[i] = r.index
		similarities[i] = r.similarity
	}

	return indices, similarities, nil
}

// validateEmbeddingDimensions rejects a non-positive dimensions value (TS
// validateEmbeddingDimensions). nil means unspecified.
func validateEmbeddingDimensions(dimensions *int) error {
	if dimensions != nil && *dimensions <= 0 {
		return &providererrors.InvalidArgumentError{
			Field:   "dimensions",
			Value:   *dimensions,
			Message: "dimensions must be a positive integer",
		}
	}
	return nil
}
