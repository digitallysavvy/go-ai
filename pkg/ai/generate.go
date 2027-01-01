package ai

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/override"
	"strings"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	retryutil "github.com/digitallysavvy/go-ai/pkg/internal/retry"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	toolutil "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// abortReason resolves the reason an aborted call should report:
// context.Cause(ctx) when the context carries a specific cancellation cause,
// else fallback (typically the error that surfaced the abort). Mirrors TS
// generate-text.ts/stream-text.ts's onAbort reason resolution (audit row
// a8e8ad0 / WG5).
func abortReason(ctx context.Context, fallback error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return fallback
}

func gatewayMaxRetries(model provider.LanguageModel, maxRetries *int) int {
	if model == nil {
		return 0
	}
	if maxRetries == nil {
		return 2
	}
	return *maxRetries
}

// GatewayMaxRetries is the exported form of gatewayMaxRetries: the retry
// limit for a model call, maxRetries (default 2 when nil, as TS), or 0 for a
// nil model. The name is historical; it applies to every provider. Exported so other packages (e.g. pkg/agent) can share this logic
// instead of maintaining their own copy.
func GatewayMaxRetries(model provider.LanguageModel, maxRetries *int) int {
	return gatewayMaxRetries(model, maxRetries)
}

func validateMaxRetries(maxRetries *int) error {
	if maxRetries != nil && *maxRetries < 0 {
		return &providererrors.InvalidArgumentError{
			Field:   "maxRetries",
			Message: "maxRetries must be >= 0",
			Value:   *maxRetries,
		}
	}
	return nil
}

// validateMaxOutputTokens mirrors TS prepareLanguageModelCallOptions: a
// maxOutputTokens below 1 is an InvalidArgumentError (nil leaves it unset).
func validateMaxOutputTokens(maxOutputTokens *int) error {
	if maxOutputTokens != nil && *maxOutputTokens < 1 {
		return &providererrors.InvalidArgumentError{
			Field:   "maxOutputTokens",
			Message: "maxOutputTokens must be >= 1",
			Value:   *maxOutputTokens,
		}
	}
	return nil
}

func preparedMaxRetries(maxRetries *int) int {
	if maxRetries == nil {
		return 2
	}
	return *maxRetries
}

// validateStreamRetries mirrors TS's prepareRetries({parameter:
// 'streamRetries'}) validation for StreamTextOptions.StreamRetries: a
// negative value is rejected synchronously (stream-text.test.ts "should
// reject invalid streamRetries values").
func validateStreamRetries(streamRetries *int) error {
	if streamRetries != nil && *streamRetries < 0 {
		return &providererrors.InvalidArgumentError{
			Field:   "streamRetries",
			Message: "streamRetries must be >= 0",
			Value:   *streamRetries,
		}
	}
	return nil
}

func isGatewayCallRetryable(err error) bool {
	if err == nil || IsCausedByAbort(err) {
		return false
	}
	var gatewayErr gatewayerrors.GatewayError
	if errwalk.AsTarget(err, &gatewayErr) {
		return gatewayErr.IsRetryable()
	}
	var providerErr *providererrors.ProviderError
	if errwalk.AsTarget(err, &providerErr) {
		// An explicit override wins (TS APICallError.isRetryable): e.g.
		// Bedrock's modelStreamErrorException is retryable at status 424,
		// and an overloaded stream error is retryable by type.
		if providerErr.Retryable != nil {
			return *providerErr.Retryable
		}
		status := providerErr.StatusCode
		if status == 0 && providerErr.Cause != nil {
			// A provider wrapped a cause that classifies itself (e.g. a
			// failure to connect to the API).
			var retryable interface{ IsRetryable() bool }
			if errwalk.AsTarget(providerErr.Cause, &retryable) {
				return retryable.IsRetryable()
			}
		}
		return status == 408 || status == 409 || status == 429 || status >= 500
	}
	// Errors that classify themselves (e.g. a failure to connect to the API,
	// which TS treats as a retryable APICallError).
	var retryable interface{ IsRetryable() bool }
	if errwalk.AsTarget(err, &retryable) {
		return retryable.IsRetryable()
	}
	// A provider error that carries its HTTP response (e.g. KlingAI and
	// ByteDance API errors) follows the TS APICallError rule: only 408, 409,
	// 429 and 5xx are retryable.
	var httpErr providererrors.HTTPStatusDetails
	if errwalk.AsTarget(err, &httpErr) {
		if code, _, _ := httpErr.HTTPStatusDetails(); code != 0 {
			return code == 408 || code == 409 || code == 429 || code >= 500
		}
	}
	return false
}

// IsGatewayCallRetryable is the exported form of isGatewayCallRetryable.
// Exported so other packages (e.g. pkg/agent) can share this logic instead
// of maintaining their own copy.
func IsGatewayCallRetryable(err error) bool {
	return isGatewayCallRetryable(err)
}

func doGenerateWithGatewayRetry(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int) (*types.GenerateResult, error) {
	return doGenerateWithGatewayRetryVia(ctx, model, opts, maxRetries, nil)
}

// doGenerateWithGatewayRetryVia is doGenerateWithGatewayRetry with every
// attempt made through call (nil: model.DoGenerate). TS runs each attempt of
// retry(...) inside executeLanguageModelCallInTelemetryContext.
func doGenerateWithGatewayRetryVia(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int, call modelGenerateCall) (*types.GenerateResult, error) {
	result, err := doGenerateWithGatewayRetryRaw(ctx, model, opts, maxRetries, call)
	if err == nil && result == nil {
		// TS reads the model response right after doGenerate, so a model
		// that resolves without a result fails the call instead of crashing
		// it.
		return nil, fmt.Errorf("language model %s/%s returned no result", model.Provider(), model.ModelID())
	}
	normalizeGenerateResultText(result)
	if result != nil {
		result.Usage = completeUsageTotal(result.Usage)
	}
	return result, err
}

func doGenerateWithGatewayRetryRaw(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int, call modelGenerateCall) (*types.GenerateResult, error) {
	if call == nil {
		call = model.DoGenerate
	}
	retries := gatewayMaxRetries(model, maxRetries)
	if retries <= 0 {
		return call(ctx, opts)
	}

	var result *types.GenerateResult
	err := retryutil.Do(ctx, retryutil.Config{
		MaxRetries:   retries,
		InitialDelay: 2 * time.Second,
		Multiplier:   2,
		Jitter:       false,
		ShouldRetry:  isGatewayCallRetryable,
	}, func(retryCtx context.Context) error {
		var err error
		result, err = call(retryCtx, opts)
		return err
	})
	return result, err
}

// DoGenerateWithGatewayRetry is the exported form of
// doGenerateWithGatewayRetry: it calls model.DoGenerate, retrying with the
// AI Gateway's retry policy when model is a Gateway model. Used by pkg/agent's
// step loop (which calls DoGenerate directly) so both share one retry policy.
func DoGenerateWithGatewayRetry(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int) (*types.GenerateResult, error) {
	return doGenerateWithGatewayRetry(ctx, model, opts, maxRetries)
}

// DoGenerateWithGatewayRetryInTelemetry is DoGenerateWithGatewayRetry with
// every attempt run inside the telemetry integrations that implement
// telemetry.LanguageModelCallExecutor (TS executeLanguageModelCall), e being
// the call's model-call start event. Used by pkg/agent's step loop.
func DoGenerateWithGatewayRetryInTelemetry(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int, e telemetry.LanguageModelCallStartEvent) (*types.GenerateResult, error) {
	return doGenerateWithGatewayRetryVia(ctx, model, opts, maxRetries, generateInTelemetry(model, e))
}

// doStreamWithGatewayRetryEach calls model.DoStream with the call's retry
// policy (maxRetries, default 2), running a hook before every attempt after
// the first. TS streamText retries
// streamLanguageModelCall as a whole (`retry(async () =>
// streamLanguageModelCall(...))`), so each retried open is a new model call
// with its own onLanguageModelCallStart (callback and telemetry) and call
// start time. beforeRetry fires those and returns the ctx the attempt's
// DoStream runs in (the new model-call span's ctx); nil keeps ctx.
//
// Every attempt is made through call (nil: model.DoStream), as TS runs the
// doStream of each attempt inside executeLanguageModelCallInTelemetryContext.
func doStreamWithGatewayRetryEach(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int, beforeRetry func() context.Context, call modelStreamCall) (provider.TextStream, error) {
	stream, err := doStreamWithGatewayRetryEachRaw(ctx, model, opts, maxRetries, beforeRetry, call)
	if err == nil && stream == nil {
		// TS reads the stream right after doStream, so a model that resolves
		// without one fails the call instead of crashing it.
		return nil, fmt.Errorf("language model %s/%s returned no stream", model.Provider(), model.ModelID())
	}
	return stream, err
}

func doStreamWithGatewayRetryEachRaw(ctx context.Context, model provider.LanguageModel, opts *provider.GenerateOptions, maxRetries *int, beforeRetry func() context.Context, call modelStreamCall) (provider.TextStream, error) {
	if call == nil {
		call = model.DoStream
	}
	retries := gatewayMaxRetries(model, maxRetries)
	if retries <= 0 {
		return call(ctx, opts)
	}
	if ctx.Err() != nil {
		// TS retryWithExponentialBackoff always makes the first attempt, also
		// with an aborted signal (a provider fetch then rejects at once; a
		// model that returns a stream is read, and streamText ends with
		// onAbort, not onError). retry.Do checks the context first, so the
		// first attempt is made here: a stream, an abort error or a
		// non-retryable error is returned as is (TS rethrows the first error
		// unwrapped); a retryable one would wait in TS delay(), which rejects
		// with the context's own abort error.
		stream, err := call(ctx, opts)
		if err == nil || isAbortErr(ctx, err) || !isGatewayCallRetryable(err) {
			return stream, err
		}
		return nil, ctx.Err()
	}

	var stream provider.TextStream
	attempt := 0
	err := retryutil.Do(ctx, retryutil.Config{
		MaxRetries:   retries,
		InitialDelay: 2 * time.Second,
		Multiplier:   2,
		Jitter:       false,
		ShouldRetry:  isGatewayCallRetryable,
	}, func(retryCtx context.Context) error {
		attemptCtx := retryCtx
		if attempt > 0 && beforeRetry != nil {
			if c := beforeRetry(); c != nil {
				attemptCtx = c
			}
		}
		attempt++
		var err error
		stream, err = call(attemptCtx, opts)
		return err
	})
	return stream, err
}

// GenerateTextOptions contains options for text generation
// Updated in v6.0 with Output system and Context flow
type GenerateTextOptions struct {
	// Model to use for generation
	Model provider.LanguageModel

	// Prompt can be a simple string or a list of messages
	Prompt   string
	Messages []types.Message
	System   string
	// Instructions is a TypeScript-compatible alias for System.
	// When set, Instructions takes precedence over System.
	Instructions *string

	// InstructionMessages supplies the instructions as system messages (TS
	// instructions: SystemModelMessage | SystemModelMessage[]), preserving
	// per-message ProviderOptions. When non-empty it takes precedence over
	// Instructions and System. Every message must have the system role.
	InstructionMessages []types.Message

	// AllowSystemMessages permits system-role messages in Messages.
	// Defaults to false; use System for system instructions unless you are
	// intentionally passing provider-native system messages.
	AllowSystemMessages bool

	// AllowSystemInMessages is a TypeScript-compatible alias for
	// AllowSystemMessages. Either field enables system-role messages.
	AllowSystemInMessages bool

	// Generation parameters
	Temperature      *float64
	MaxTokens        *int
	TopP             *float64
	TopK             *int
	FrequencyPenalty *float64
	PresencePenalty  *float64
	StopSequences    []string
	Seed             *int
	Headers          map[string]string

	// Tools available for the model to call
	Tools      []types.Tool
	ToolChoice types.ToolChoice

	// ToolOrder controls the order tools are sent to providers. Listed tools are
	// sent first in listed order; unlisted tools follow alphabetically.
	ToolOrder []string

	// ActiveTools restricts the tools available for this generation.
	ActiveTools []string

	// ExperimentalToolCallers configures which tools may call which other
	// tools (programmatic tool calling / code mode), and which tools stay
	// hidden from the model until discovered via ai.ToolSearch. Mirrors the
	// TypeScript SDK's experimental_toolCallers.
	ExperimentalToolCallers ExperimentalToolCallers

	// ToolApproval configures approval handling for tool execution.
	ToolApproval types.ToolApprovalConfig

	// ExperimentalToolApprovalSecret signs server-issued approval requests so
	// resumed approval responses can be verified before execution. Approval
	// requests of automatically denied tool calls are not signed.
	ExperimentalToolApprovalSecret []byte

	// MaxSteps is a convenience shorthand for StopWhen{StepCountIs(N)}.
	// Deprecated: use StopWhen with StepCountIs instead.
	// If StopWhen is set, MaxSteps is ignored.
	MaxSteps *int

	// ToolCallConcurrency is the maximum number of tool calls that may execute
	// concurrently within a step. Set to 1 to execute tool calls sequentially
	// in the order they were generated. Must be >= 1 when set. When unset, all
	// tool calls of a step execute concurrently (results stay in call order).
	// Mirrors TS toolCallConcurrency.
	ToolCallConcurrency *int

	// StopWhen defines conditions that terminate the tool-calling loop.
	// Conditions are evaluated OR -- first non-empty string stops the loop.
	// Evaluated after each step that produces tool results.
	StopWhen []StopCondition

	// ========================================================================
	// Timeout Configuration (v6.0.41 - NEW)
	// ========================================================================

	// Timeout provides granular timeout controls
	// Supports total timeout, per-step timeout, and per-chunk timeout (for streaming)
	Timeout *TimeoutConfig

	// ========================================================================
	// Output Specification (v6.0 - NEW)
	// ========================================================================

	// Output specifies how to handle and parse model output
	// Use TextOutput(), ObjectOutput(), ArrayOutput(), ChoiceOutput(), or JSONOutput()
	// If nil, defaults to text output
	Output interface{} // Output[any, any]

	// ResponseFormat (for structured output) - DEPRECATED: Use Output instead
	// Kept for backward compatibility
	ResponseFormat *provider.ResponseFormat

	// ========================================================================
	// Context Flow (v6.0 - NEW)
	// ========================================================================

	// RuntimeContext is user-defined context that flows through the conversation.
	// This context is passed to tool execution functions, callbacks, and approval hooks.
	RuntimeContext interface{}

	// SensitiveRuntimeContext omits runtime context from telemetry payloads.
	SensitiveRuntimeContext bool

	// ToolsContext is the per-tool context map passed to approval and execution hooks.
	ToolsContext map[string]interface{}

	// ExperimentalContext is a deprecated alias for RuntimeContext.
	ExperimentalContext interface{}

	// ========================================================================
	// Retention Settings (v6.0.60 - NEW)
	// ========================================================================

	// ExperimentalRetention controls what data is retained from LLM requests/responses.
	// Useful for reducing memory consumption with images or large contexts.
	// Default (nil) retains everything for backwards compatibility.
	//
	// Example:
	//   retention := &types.RetentionSettings{
	//       RequestBody:  types.BoolPtr(false),  // Don't retain request
	//       ResponseBody: types.BoolPtr(false),  // Don't retain response
	//   }
	//
	// This can reduce memory consumption by 50-80% for image-heavy workloads.
	ExperimentalRetention *types.RetentionSettings

	// Include controls which large request/response details are retained in
	// step results. Defaults match the TypeScript SDK: request/response bodies
	// and request messages are excluded unless explicitly enabled.
	Include *IncludeOptions

	// ExperimentalInclude is a deprecated alias for Include.
	ExperimentalInclude *IncludeOptions

	// ========================================================================
	// Reasoning (v6.1)
	// ========================================================================

	// Reasoning controls how much thinking effort the model applies.
	// nil means unset (use provider default). Set to types.ReasoningDefault to
	// explicitly omit from the API request. Providers map this to their native
	// reasoning APIs (Anthropic: thinking.budget_tokens, OpenAI: reasoning_effort,
	// Google: thinkingConfig.thinkingBudget, Bedrock: reasoningConfig).
	Reasoning *types.ReasoningLevel

	// SendReasoning controls whether reasoning/thinking stream boundary chunks
	// are exposed to callbacks. nil (the default) keeps them, as TS does; an
	// explicit false suppresses reasoning-start/end.
	SendReasoning *bool

	// ========================================================================
	// Provider Options (v6.0.61 - NEW)
	// ========================================================================

	// ProviderOptions allows passing provider-specific options
	// Example:
	//   ProviderOptions: map[string]interface{}{
	//       "openai": map[string]interface{}{
	//           "promptCacheRetention": "24h",
	//       },
	//   }
	ProviderOptions map[string]interface{}

	// MaxRetries controls transient provider call retries (HTTP 408, 409, 429
	// and 5xx, or errors a provider marks retryable). nil uses the TypeScript
	// SDK default of 2 retries with exponential backoff starting at 2s; set to
	// 0 to disable.
	MaxRetries *int

	// ExperimentalSandbox is passed through to tool execution. PrepareStep can
	// override it for an individual step.
	ExperimentalSandbox interface{}

	// RepairToolCall attempts to repair tool calls that fail to parse because
	// the tool does not exist or its input is invalid. When it returns a call,
	// the repaired call is parsed again; (nil, nil) keeps the call invalid.
	RepairToolCall ToolCallRepairFunction

	// ExperimentalRepairToolCall is a deprecated alias for RepairToolCall.
	//
	// Deprecated: use RepairToolCall.
	ExperimentalRepairToolCall ToolCallRepairFunction

	// OnLanguageModelCallStart is called immediately before each provider
	// model call begins.
	OnLanguageModelCallStart OnLanguageModelCallStartCallback

	// ExperimentalOnLanguageModelCallStart is a deprecated alias for
	// OnLanguageModelCallStart.
	//
	// Deprecated: use OnLanguageModelCallStart.
	ExperimentalOnLanguageModelCallStart OnLanguageModelCallStartCallback

	// OnLanguageModelCallEnd is called after each provider model response is
	// normalized and parsed, before client-side tool execution.
	OnLanguageModelCallEnd OnLanguageModelCallEndCallback

	// ExperimentalOnLanguageModelCallEnd is a deprecated alias for
	// OnLanguageModelCallEnd.
	//
	// Deprecated: use OnLanguageModelCallEnd.
	ExperimentalOnLanguageModelCallEnd OnLanguageModelCallEndCallback

	// ExperimentalRefineToolInput refines parsed tool inputs by tool name before
	// approval, callbacks, telemetry, execution, and response messages.
	ExperimentalRefineToolInput map[string]ToolInputRefiner

	// ExperimentalDownload downloads URLs in the prompt and the generated
	// file URLs the model returns. By default (DefaultDownload, validated and
	// DNS-pinned), prompt files are downloaded when the model does not
	// support the URL for the media type. Generated file URLs are always
	// downloaded (IsURLSupportedByModel false); a nil result for one is a
	// DownloadError.
	ExperimentalDownload DownloadFunction

	// ========================================================================
	// Telemetry (v6.0 - Observability)
	// ========================================================================

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// ExperimentalTelemetry enables OpenTelemetry tracing for this operation
	//
	// Deprecated: use Telemetry.
	// When set, automatically records spans with prompts, responses, token usage, and latencies
	//
	// Example:
	//   import "github.com/digitallysavvy/go-ai/pkg/telemetry"
	//
	//   result, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
	//       Model: model,
	//       Prompt: "Hello",
	//       ExperimentalTelemetry: &telemetry.Options{
	//           IsEnabled:     telemetry.Bool(true),
	//           RecordInputs:  telemetry.Bool(false), // unset (nil) records
	//           RecordOutputs: telemetry.Bool(false),
	//       },
	//   })
	//
	// For MLflow integration, see pkg/observability/mlflow
	ExperimentalTelemetry *TelemetrySettings

	// Internal contains test-only ID generators matching the TypeScript
	// _internal option.
	Internal *InternalOptions

	// ========================================================================
	// Callbacks (Updated signatures in v6.0)
	// ========================================================================

	// PrepareStep is called before each generation step
	// Allows modification of options before the next step
	// Receives the user context if ExperimentalContext is set
	PrepareStep func(ctx context.Context, step PrepareStepOptions) PrepareStepOptions

	// OnStepEnd is called after each generation step completes.
	OnStepEnd func(ctx context.Context, step types.StepResult, userContext interface{})

	// OnStepFinish is called after each generation step completes.
	//
	// Deprecated: use OnStepEnd.
	OnStepFinish func(ctx context.Context, step types.StepResult, userContext interface{})

	// OnEnd is called when generation completes.
	// Receives the user context if RuntimeContext/ExperimentalContext is set.
	OnEnd func(ctx context.Context, result *GenerateTextResult, userContext interface{})

	// OnFinish is called when generation completes.
	// Receives the user context if RuntimeContext/ExperimentalContext is set.
	//
	// Deprecated: use OnEnd.
	OnFinish func(ctx context.Context, result *GenerateTextResult, userContext interface{})

	// ========================================================================
	// Structured Event Callbacks (v6.1)
	// These callbacks receive typed event structs and are panic-safe.
	// They fire in addition to (not instead of) the legacy callbacks above.
	// ========================================================================

	// OnStart is called once, before the first LLM step begins.
	OnStart func(ctx context.Context, e OnStartEvent)

	// OnStepStart is called at the beginning of each LLM step.
	OnStepStart func(ctx context.Context, e OnStepStartEvent)

	// ExperimentalSteering adds user messages to the generation at the next
	// step boundary. Create it with NewSteering before the call; it can be
	// used for one generation only. A message waiting when the model finishes
	// its answer keeps the loop going for another step unless a stop condition
	// is met; so does a message added with Steering.Queue, unless the answer
	// was cut off (TS cf2796985a). Experimental (TS experimental_steering,
	// #23813).
	ExperimentalSteering *Steering

	// OnWarning receives the warnings of the call, for example unsupported
	// settings or deprecated prompt parts, instead of the global warning
	// logger (TS onWarning, d834c5bb35). A panic in it does not break the
	// call.
	OnWarning LogWarningsFunction

	// OnStepError is called when a step that started fails before it produces
	// a step result: the provider call fails or an error occurs while the step
	// runs. OnStepEnd is not called for such a step. In GenerateText an abort
	// or timeout also ends the step here (the event's Error is the abort or
	// timeout error). The call then returns the error. Additive (TS #23758).
	OnStepError func(ctx context.Context, e OnStepErrorEvent)

	// OnToolExecutionStart is called just before each tool's Execute function runs.
	OnToolExecutionStart func(ctx context.Context, e OnToolCallStartEvent)

	// OnToolExecutionEnd is called after each tool's Execute function returns
	// (whether the execution succeeded or failed).
	OnToolExecutionEnd func(ctx context.Context, e OnToolCallFinishEvent)

	// Deprecated: use OnToolExecutionStart.
	OnToolCallStart func(ctx context.Context, e OnToolCallStartEvent)

	// Deprecated: use OnToolExecutionEnd.
	OnToolCallFinish func(ctx context.Context, e OnToolCallFinishEvent)

	// OnStepEndEvent is called at the end of each LLM step with a typed event.
	OnStepEndEvent func(ctx context.Context, e OnStepFinishEvent)

	// OnStepFinishEvent is called at the end of each LLM step with a typed
	// event.
	//
	// Deprecated: use OnStepEndEvent.
	OnStepFinishEvent func(ctx context.Context, e OnStepFinishEvent)

	// OnEndEvent is called once when the entire generation completes with a
	// typed event.
	OnEndEvent func(ctx context.Context, e OnFinishEvent)

	// OnFinishEvent is called once when the entire generation completes with a
	// typed OnFinishEvent. Use OnEndEvent for new code.
	//
	// Deprecated: use OnEndEvent.
	OnFinishEvent func(ctx context.Context, e OnFinishEvent)

	// OnAbort is called when generation is aborted by context cancellation or
	// deadline before normal completion.
	//
	// Deprecated: use OnAbortEvent, which also carries the call ID and abort
	// reason.
	OnAbort func(ctx context.Context, steps []types.StepResult)

	// OnAbortEvent is called when generation is aborted by context
	// cancellation or deadline before normal completion, with a
	// GenerateTextAbortEvent carrying the call ID, completed steps, and
	// abort reason. Takes precedence over the deprecated OnAbort.
	OnAbortEvent OnAbortCallback
}

// TelemetrySettings configures OpenTelemetry tracing for AI operations
// This is re-exported from pkg/telemetry for convenience. Aliased to
// telemetry.Options (not the deprecated telemetry.Settings, which is itself
// just `= Options`) so this package doesn't reference a deprecated symbol;
// ai.TelemetrySettings itself is unaffected and remains valid to use.
type TelemetrySettings = telemetry.Options

// TelemetryOptions is the stable telemetry option type.
type TelemetryOptions = telemetry.Options

func effectiveTelemetrySettings(stable, experimental *TelemetrySettings) *TelemetrySettings {
	if stable != nil {
		return stable
	}
	return experimental
}

func allowSystemMessages(allowSystemMessages, allowSystemInMessages bool) bool {
	return allowSystemMessages || allowSystemInMessages
}

func effectiveSystem(system string, instructions *string) string {
	if instructions != nil {
		return *instructions
	}
	return system
}

// PrepareStepOptions contains options that can be modified before each step
type PrepareStepOptions struct {
	// Model for the next step.
	Model provider.LanguageModel

	// System is the effective instructions/system prompt for the next step.
	System string

	// Instructions is a TypeScript-compatible alias for System.
	Instructions *string

	// InitialInstructions are the instructions provided to GenerateText.
	InitialInstructions *string

	// InstructionMessages are the step instructions as system messages. Set
	// it in the returned options to override the step instructions with
	// system messages; it takes precedence over Instructions and System.
	InstructionMessages []types.Message

	// InitialInstructionMessages are the system-message instructions provided
	// to the call, if any.
	InitialInstructionMessages []types.Message

	// Messages for the next step
	Messages []types.Message

	// InitialMessages are the standardized messages initially provided.
	InitialMessages []types.Message

	// ResponseMessages are accumulated assistant/tool messages from previous steps.
	ResponseMessages []types.Message

	// User context (from ExperimentalContext)
	UserContext interface{}

	RuntimeContext interface{}
	ToolsContext   map[string]interface{}

	// Current step number
	StepNumber int

	// ExperimentalSteeringMessages are the steering user messages added to
	// Messages for this step; nil when the step received none. Messages
	// already contains them. A PrepareStep that rebuilds Messages from other
	// fields must add them back, together with the steering messages of
	// earlier steps (Steps[i].ExperimentalSteeringMessages), or they are
	// reported as not delivered (SteeringRemovedByPrepareStep).
	ExperimentalSteeringMessages []types.Message

	// Steps contains completed step results before this step.
	Steps []types.StepResult

	// Tools and tool choice for this step.
	Tools       []types.Tool
	ToolChoice  types.ToolChoice
	ActiveTools []string
	ToolOrder   []string

	// ProviderOptions are provider-specific options for this step. Options
	// returned from PrepareStep are deep-merged onto the call's
	// ProviderOptions (nested maps merge; other values replace), as in TS.
	ProviderOptions map[string]interface{}

	// ExperimentalSandbox overrides the sandbox for this step only.
	ExperimentalSandbox interface{}

	// Accumulated usage so far
	AccumulatedUsage types.Usage

	// Per-step model call setting overrides (TS prepare-step-call-settings.ts,
	// audit row 60f97f6 / WG-STEP). Set any of these in the PrepareStep
	// callback's returned PrepareStepOptions to override that setting for
	// this step only; the override does not carry forward to later steps
	// (each step starts from the outer call's settings again). A nil field
	// falls back to the outer call's value; an explicit zero value (e.g.
	// Temperature pointing at 0.0, or an empty non-nil StopSequences slice)
	// is preserved, not treated as "unset".
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	Reasoning        *types.ReasoningLevel
}

// GenerateTextResult contains the result of text generation.
type GenerateTextResult struct {
	// Content contains all generated content parts from all steps in order.
	Content []types.ContentPart `json:"content"`

	// Generated text content
	Text string `json:"text"`

	// Reasoning holds the reasoning/thinking content from the final step.
	//
	// Deprecated: use FinalStep.Reasoning instead.
	Reasoning []types.ReasoningContent `json:"reasoning"`

	// ReasoningText is the concatenated reasoning text from the final step.
	//
	// Deprecated: use FinalStep.ReasoningText instead.
	ReasoningText string `json:"reasoningText,omitempty"`

	// Output contains the parsed output of the final step. Type-assert to the
	// concrete type, e.g.: recipe := result.Output.(Recipe). With no Output
	// option it is the final step's text (a string), as TS `output ?? text()`.
	// It is parsed only for a stop finish, or a finish other than tool-calls
	// that produced text, and is nil otherwise (TS throws
	// NoOutputGeneratedError on access).
	Output any `json:"output,omitempty"`

	// StoppedBy says why the tool loop stopped: the model, a stop condition,
	// a tool without an Execute function, or a tool approval. Unlike
	// FinishReason, which describes the last model call, it tells what ended
	// the loop (TS stoppedBy). GenerateText always sets it.
	StoppedBy StoppedBy `json:"stoppedBy,omitempty"`

	// Tool calls made across all steps.
	ToolCalls []types.ToolCall `json:"toolCalls"`

	// StaticToolCalls are tool calls from non-dynamic (typed) tools across all steps.
	StaticToolCalls []types.ToolCall `json:"staticToolCalls"`

	// DynamicToolCalls are tool calls from dynamically registered tools across all steps.
	DynamicToolCalls []types.ToolCall `json:"dynamicToolCalls"`

	// Tool results from all steps: the results of successful calls only. A
	// failed call (execution error, invalid call, provider error result) is a
	// types.ToolErrorContent part in Content, as TS toolResults holds only
	// tool-result parts.
	ToolResults []types.ToolResult `json:"toolResults"`

	// StaticToolResults are results from non-dynamic (typed) tools across all steps.
	StaticToolResults []types.ToolResult `json:"staticToolResults"`

	// DynamicToolResults are results from dynamically registered tools across all steps.
	DynamicToolResults []types.ToolResult `json:"dynamicToolResults"`

	// Steps taken during generation (for multi-step tool calling)
	Steps []types.StepResult `json:"steps"`

	// FinalStep is the last step. It is a shortcut for Steps[len(Steps)-1].
	FinalStep types.StepResult `json:"finalStep"`

	// Reason why generation finished
	FinishReason types.FinishReason `json:"finishReason"`

	// RawFinishReason is the raw finish reason string from the provider.
	RawFinishReason string `json:"rawFinishReason,omitempty"`

	// StopReason is the reason string from the StopCondition that stopped the loop.
	// Empty if the loop ended naturally (model stopped calling tools).
	StopReason string `json:"stopReason,omitempty"`

	// Usage is the total token usage of all steps (the sum of the step
	// usages), as TS result.usage. FinalStep.Usage is the last step's.
	Usage types.Usage `json:"usage"`

	// Context management information (Anthropic-specific)
	ContextManagement interface{} `json:"contextManagement,omitempty"`

	// Warnings from all provider calls.
	Warnings []types.Warning `json:"warnings,omitempty"`

	// ProviderMetadata holds provider-specific metadata from the last generation step.
	//
	// Deprecated: use FinalStep.ProviderMetadata instead.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// Sources contains citation or grounding references from all steps.
	Sources []types.SourceContent `json:"sources,omitempty"`

	// Files contains model-generated output files (e.g. images, audio) from all steps.
	Files []types.GeneratedFileContent `json:"files,omitempty"`

	// TotalUsage is the sum of token usage across all steps.
	// For single-step generation, TotalUsage == Usage.
	//
	// Deprecated: use Usage instead (Usage is already the total across all
	// steps; TS keeps totalUsage only as an alias of usage).
	TotalUsage types.Usage `json:"totalUsage"`

	// ResponseMessages contains response messages generated across all steps.
	ResponseMessages []types.Message `json:"responseMessages"`

	// Request contains metadata about the last request sent to the provider.
	//
	// Deprecated: use FinalStep.Request instead.
	Request types.StepRequest `json:"request"`

	// Response contains metadata about the last response from the provider.
	//
	// Deprecated: use FinalStep.Response instead.
	Response types.StepResponse `json:"response"`

	// Raw request/response (for debugging). Deprecated: use Request.Body and Response.Body.
	RawRequest  interface{} `json:"rawRequest,omitempty"`
	RawResponse interface{} `json:"rawResponse,omitempty"`

	// ResponseHeaders are the raw HTTP response headers from the provider.
	// Deprecated: use Response.Headers instead.
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
}

// GenerateText performs non-streaming text generation with optional tool calling
func GenerateText(ctx context.Context, opts GenerateTextOptions) (result *GenerateTextResult, err error) {
	// every ctx the call derives its tools' ctx from, the caller's first: an
	// approval function that waited on one of them is checked against all of
	// them (resolveToolApproval)
	ctxChain := []context.Context{ctx}
	// stepErrWrapped is the wrapped error onStepError received, which is the
	// one thrown.
	var stepErrWrapped error
	// TS generateText rethrows every failure through wrapGatewayError.
	defer func() {
		if err != nil {
			if stepErrWrapped != nil {
				err = stepErrWrapped
			} else {
				err = wrapGatewayError(err)
			}
		}
	}()
	// TS generateText starts the steering run before anything else, so a
	// steering object that was already used is the first error, and a call
	// that fails before its loop starts (e.g. an invalid prompt) still ends
	// the run, resolving waiting steering messages as not delivered.
	steeringRun, steeringErr := startSteeringRun(opts.ExperimentalSteering)
	if steeringErr != nil {
		return nil, steeringErr
	}
	defer func() {
		if r := recover(); r != nil {
			// A panic (a callback the caller recovers further up) ends the
			// run too: waiting steering messages must not wait for it.
			steeringRun.end(SteeringError)
			panic(r)
		}
		if err != nil {
			steeringRun.end(steeringEndReasonFor(ctx, err))
		}
	}()
	// Validate options
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	if err := checkToolApprovalSecretConfig(opts.ExperimentalToolApprovalSecret); err != nil {
		return nil, err
	}
	// TS generateTextInternal validates in this order: toolCallConcurrency,
	// the tool callers, the tool search state, then maxRetries.
	toolCallConcurrency, err := prepareToolCallConcurrency(opts.ToolCallConcurrency)
	if err != nil {
		return nil, err
	}
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, err
	}
	resolvedToolCallers, err := ResolveToolCallerConfiguration(opts.Tools, opts.ExperimentalToolCallers)
	if err != nil {
		return nil, err
	}
	toolSearchState, err := NewToolSearchState(opts.Tools, resolvedToolCallers)
	if err != nil {
		return nil, err
	}
	logCallWarnings := createLogWarnings(opts.OnWarning)
	// TS logs these after the tool search state, before prepareRetries.
	// Warn (once, up front) when a streaming-only timeout setting is passed
	// to the non-streaming GenerateText (TS 349afe7 / generate-text.ts
	// getFirstChunkTimeoutMs/getChunkTimeoutMs unsupportedTimeoutWarnings).
	// TimeoutConfig.FirstChunk corresponds to TS firstChunkMs, PerChunk to
	// TS chunkMs (audit row 106ea59 / WG-TIMEOUT); both only apply to
	// streaming.
	if opts.Timeout != nil {
		var unsupportedTimeoutWarnings []types.Warning
		if opts.Timeout.FirstChunk != nil {
			unsupportedTimeoutWarnings = append(unsupportedTimeoutWarnings, types.Warning{
				Type:    "unsupported",
				Feature: "timeout.firstChunkMs",
				Details: "The firstChunkMs timeout is only supported by streaming functions.",
			})
		}
		if opts.Timeout.PerChunk != nil {
			unsupportedTimeoutWarnings = append(unsupportedTimeoutWarnings, types.Warning{
				Type:    "unsupported",
				Feature: "timeout.chunkMs",
				Details: "The chunkMs timeout is only supported by streaming functions.",
			})
		}
		if len(unsupportedTimeoutWarnings) > 0 {
			logCallWarnings(LogWarningsOptions{Warnings: unsupportedTimeoutWarnings, Provider: opts.Model.Provider(), Model: opts.Model.ModelID()})
		}
	}

	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}
	// TS prepareLanguageModelCallOptions(settings) follows prepareRetries.
	if err := validateMaxOutputTokens(opts.MaxTokens); err != nil {
		return nil, err
	}
	// TS generate-text.ts tags every call's headers with `ai/${VERSION}`
	// (`headersWithUserAgent = withUserAgentSuffix(headers ?? {}, ai/${VERSION})`)
	// right after validating retries, before the prompt is standardized.
	opts.Headers = version.WithUserAgentSuffix(opts.Headers, version.UserAgent())
	telemetrySettings := effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	runtimeContext := effectiveRuntimeContext(opts.RuntimeContext, opts.ExperimentalContext)
	system := effectiveSystem(opts.System, opts.Instructions)
	instructionMessages := cloneInstructionMessages(opts.InstructionMessages)
	if len(instructionMessages) > 0 {
		// System-message instructions take precedence over text instructions.
		system = ""
	}
	repairToolCall := effectiveRepairToolCall(opts.RepairToolCall, opts.ExperimentalRepairToolCall)
	onLanguageModelCallStart := firstLMCallStart(opts.OnLanguageModelCallStart, opts.ExperimentalOnLanguageModelCallStart)
	onLanguageModelCallEnd := firstLMCallEnd(opts.OnLanguageModelCallEnd, opts.ExperimentalOnLanguageModelCallEnd)
	include := effectiveInclude(opts.Include, opts.ExperimentalInclude, false)
	if opts.Include == nil && opts.ExperimentalInclude == nil && opts.ExperimentalRetention != nil {
		include.RequestBody = opts.ExperimentalRetention.ShouldRetainRequestBody()
		include.ResponseBody = opts.ExperimentalRetention.ShouldRetainResponseBody()
	}
	toolsContext := opts.ToolsContext
	if toolsContext == nil {
		toolsContext = map[string]interface{}{}
	}

	// Standardize the prompt first: TS standardizePrompt throws before any
	// start event or telemetry is emitted.
	// Build prompt
	if err := validateStandardizedPromptInput(opts.Prompt, opts.Messages, instructionMessages); err != nil {
		return nil, err
	}
	prompt := buildPrompt(opts.Prompt, opts.Messages, system)
	allowSystem := allowSystemMessages(opts.AllowSystemMessages, opts.AllowSystemInMessages)
	// The prompt's deprecated parts, logged on every step's prompt
	// conversion as TS convertToLanguageModelPrompt does (NormalizePrompt
	// rewrites them, so they are collected first).
	rawPromptMessages := prompt.Messages
	prompt, err = promptutils.NormalizePrompt(prompt, allowSystem)
	if err != nil {
		return nil, err
	}
	promptDeprecations := newStepPromptDeprecations(rawPromptMessages, prompt.Messages)

	// Fire OnStart — registered integrations start their root spans here and
	// embed them in the returned context.  When no integration is registered
	// the fire function is a no-op.
	telSystem := ""
	var telMessages, telInstructionMessages []types.Message
	// telPromptString is the caller's string prompt: TS standardizePrompt
	// keeps it as the user message content, which the legacy root ai.prompt
	// records as is ({"role":"user","content":"hi"}).
	var telPromptString *string
	// A nil *Options records inputs (integrations treat it the same way).
	if telemetrySettings.ShouldRecordInputs() {
		telSystem = system
		if len(instructionMessages) > 0 {
			telSystem = instructionMessagesText(instructionMessages)
			telInstructionMessages = instructionMessages
		}
		// TS's GenerateTextStartEvent.messages is always the *normalized*
		// message list (initialPrompt.messages from standardizePrompt),
		// even when the caller used the `prompt` string convenience rather
		// than `messages` — so ai.prompt's JSON `{system, messages}` shape
		// (legacy-open-telemetry.ts onGenerateStart) always has a messages
		// array. buildPrompt performs the same prompt-string-to-message
		// normalization Go already does for the actual provider call.
		telMessages = buildPrompt(opts.Prompt, opts.Messages, "").Messages
		if len(opts.Messages) == 0 && opts.Prompt != "" {
			promptString := opts.Prompt
			telPromptString = &promptString
		}
	}
	generateTextMaxRetries := preparedMaxRetries(opts.MaxRetries)
	// H5: compute callID before FireOnStart (previously computed further down,
	// after OnStart had already fired) so TelemetryStartEvent.CallID is
	// populated — every telemetry integration needs it from the very first
	// event to track its own root span by CallID.
	callID := internalGenerateCallID(opts.Internal)()
	// The root telemetry start is sent right after the user OnStart below
	// (TS notify([onStart, telemetry.onStart]) starts the callback first).
	telemetryStart := telemetry.TelemetryStartEvent{
		CallID:              callID,
		OperationType:       "ai.generateText",
		ModelProvider:       opts.Model.Provider(),
		ModelID:             opts.Model.ModelID(),
		Settings:            telemetrySettings,
		System:              telSystem,
		Messages:            telMessages,
		PromptString:        telPromptString,
		InstructionMessages: telInstructionMessages,
		Headers:             opts.Headers,
		MaxOutputTokens:     opts.MaxTokens,
		Temperature:         opts.Temperature,
		TopP:                opts.TopP,
		TopK:                opts.TopK,
		PresencePenalty:     opts.PresencePenalty,
		FrequencyPenalty:    opts.FrequencyPenalty,
		StopSequences:       opts.StopSequences,
		Seed:                opts.Seed,
		MaxRetries:          &generateTextMaxRetries,
		RuntimeContext:      telemetryRuntimeContextWithSensitivity(telemetrySettings, runtimeContext, opts.SensitiveRuntimeContext),
		ToolsContext:        telemetryToolsContext(telemetrySettings, toolsContext),
	}

	// liveResult is the result under construction. The deferred abort handler
	// reads the steps completed so far from it: a failing step returns a nil
	// named result, which would otherwise hide them.
	var liveResult *GenerateTextResult

	// steeringEndReason says why waiting steering messages are not delivered
	// when the loop ends.
	steeringEndReason := SteeringFinished
	// stoppedBy says why the tool loop ended (TS stoppedBy, 7760e33531).
	stoppedBy := StoppedByModel

	// openStep is the step that has started but not ended; it is reported to
	// OnStepError when the call fails before the step produces a result.
	var openStep *OnStepStartEvent
	// openStepTelemetryCtx is the open step's telemetry context (the step
	// span, plus the model-call span while the model call runs); nil once
	// telemetry onStepError has closed the step.
	var openStepTelemetryCtx context.Context

	// Ensure telemetry is always closed — OnError ends the span on failure,
	// OnFinish ends it on success.
	defer func() {
		if err != nil {
			// A call that fails ends the steering run (a no-op after the loop).
			steeringRun.end(steeringEndReasonFor(ctx, err))
		}
		if err != nil {
			// GenerateText has no OnAbort for a failing step, so aborts and
			// timeouts also end the open step here.
			if openStep != nil {
				step := *openStep
				openStep = nil
				// TS notifies onStepError with wrapGatewayError(error), the
				// very error generateText then throws: the thrown
				// error reuses it.
				stepErrWrapped = wrapGatewayError(err)
				Notify(ctx, OnStepErrorEvent{OnStepStartEvent: step, Error: stepErrWrapped}, opts.OnStepError)
				// TS notifies telemetry onStepError with it too, for every
				// failure of a started step, before telemetry onError.
				if openStepTelemetryCtx != nil {
					telemetry.FireOnStepError(openStepTelemetryCtx, stepErrorTelemetryEvent(telemetrySettings, callID, &step, opts.SensitiveRuntimeContext, wrapGatewayError(err)))
					openStepTelemetryCtx = nil
				}
			}
			if isAbortErr(ctx, err) {
				var abortSteps []types.StepResult
				if liveResult != nil {
					abortSteps = append([]types.StepResult(nil), liveResult.Steps...)
				}
				reason := abortReason(ctx, err)
				if onAbort := firstOnAbort(opts.OnAbortEvent, opts.OnAbort); onAbort != nil {
					_ = guard.Call("callback", func() { onAbort(ctx, GenerateTextAbortEvent{CallID: callID, Steps: abortSteps, Reason: reason}) })
				}
			}
			// TS generateText has no abort telemetry: an abort or timeout is
			// reported through telemetry onError like any other failure, so
			// the spans record it as an error.
			telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, CallID: callID, Error: err})
		}
	}()

	// Apply total timeout if configured. totalParent tells the total
	// deadline apart from the caller's own cancellation or deadline.
	totalParent := ctx
	var cancel context.CancelFunc
	if opts.Timeout != nil && opts.Timeout.HasTotal() {
		// The deadline's cause is the total TimeoutError (CreateTimeoutContext),
		// so the abort reason the model call and tools see (context.Cause) is
		// TS's AbortSignal.timeout reason, as in StreamText.
		ctx, cancel = opts.Timeout.CreateTimeoutContext(ctx, "total")
		defer cancel()
		ctxChain = append(ctxChain, ctx)
	}

	// Extract telemetry info once for all callback events
	cbFuncID, cbMeta := telemetryCallbackInfo(telemetrySettings)
	generateID := internalGenerateID(opts.Internal)
	// genNow is the clock of step, model-call and tool timings:
	// InternalOptions.now (TS _internal.now), else time.Now.
	genNow, genToolNow := time.Now, time.Now
	if opts.Internal != nil && opts.Internal.now != nil {
		genNow = opts.Internal.now
	}
	if opts.Internal != nil && opts.Internal.toolNow != nil {
		genToolNow = opts.Internal.toolNow
	}
	// callID was already computed above (H5: before FireOnStart) — reused
	// here rather than generating a second, different id.

	// Emit OnStartEvent.
	onStepEnd := opts.OnStepEnd
	if onStepEnd == nil {
		onStepEnd = opts.OnStepFinish
	}
	onStepEndEvent := opts.OnStepEndEvent
	if onStepEndEvent == nil {
		onStepEndEvent = opts.OnStepFinishEvent
	}
	onEnd := opts.OnEnd
	if onEnd == nil {
		onEnd = opts.OnFinish
	}
	onEndEvent := opts.OnEndEvent
	if onEndEvent == nil {
		onEndEvent = opts.OnFinishEvent
	}
	Notify(ctx, OnStartEvent{
		CallID:              callID,
		OperationID:         "ai.generateText",
		Provider:            opts.Model.Provider(),
		ModelProvider:       opts.Model.Provider(),
		ModelID:             opts.Model.ModelID(),
		Instructions:        system,
		InstructionMessages: instructionMessages,
		System:              system,
		Prompt:              opts.Prompt,
		// TS start event messages: the standardized prompt's messages (a
		// prompt string becomes one user message).
		Messages:            buildPrompt(opts.Prompt, opts.Messages, "").Messages,
		Tools:               opts.Tools,
		ActiveTools:         opts.ActiveTools,
		ToolOrder:           opts.ToolOrder,
		ToolChoice:          opts.ToolChoice,
		Timeout:             opts.Timeout,
		Reasoning:           opts.Reasoning,
		Output:              opts.Output,
		ProviderOptions:     opts.ProviderOptions,
		Headers:             opts.Headers,
		Temperature:         opts.Temperature,
		MaxTokens:           opts.MaxTokens,
		TopP:                opts.TopP,
		TopK:                opts.TopK,
		FrequencyPenalty:    opts.FrequencyPenalty,
		PresencePenalty:     opts.PresencePenalty,
		StopSequences:       opts.StopSequences,
		Seed:                opts.Seed,
		MaxRetries:          preparedMaxRetries(opts.MaxRetries),
		ExperimentalContext: runtimeContext,
		RuntimeContext:      runtimeContext,
		ToolsContext:        toolsContext,
	}, opts.OnStart)
	// The callback ran outside the root span, as in TS; everything after it
	// runs inside it.
	ctx = telemetry.FireOnStart(ctx, telemetryStart)
	ctxChain = append(ctxChain, ctx)

	// Initialize result (named return — assign, not declare)
	result = &GenerateTextResult{
		Steps: []types.StepResult{},
	}
	liveResult = result

	stopConditions := resolveStopConditions(opts.StopWhen, opts.MaxSteps)

	// Current messages for conversation history. Every step gets a messages
	// slice of its own (TS 0b8cbfadb8), also the first one, so approval
	// functions can tell the tool calls of one response from those of another
	// by the slice they receive.
	currentMessages := append([]types.Message(nil), prompt.Messages...)
	initialMessages := append([]types.Message(nil), prompt.Messages...)

	// Resume tool approvals from the input messages (TS collectToolApprovals
	// + validateApprovedToolApprovals): execute re-validated approved tools,
	// report invalid inputs and denials to the model before the first step.
	resumed, err := resumeToolApprovals(ctx, toolApprovalResumeOptions{
		messages:            initialMessages,
		tools:               opts.Tools,
		toolApproval:        opts.ToolApproval,
		toolsContext:        toolsContext,
		runtimeContext:      runtimeContext,
		secret:              opts.ExperimentalToolApprovalSecret,
		refine:              opts.ExperimentalRefineToolInput,
		usage:               &result.Usage,
		toolCallConcurrency: toolCallConcurrency,
		callbacks: toolCallEventCallbacks{
			ctxParents:          ctxChain,
			callID:              callID,
			onStart:             opts.OnToolExecutionStart,
			onFinish:            opts.OnToolExecutionEnd,
			fallbackStart:       opts.OnToolCallStart,
			fallbackFinish:      opts.OnToolCallFinish,
			modelProvider:       opts.Model.Provider(),
			modelID:             opts.Model.ModelID(),
			messages:            initialMessages,
			experimentalContext: runtimeContext,
			runtimeContext:      runtimeContext,
			toolsContext:        toolsContext,
			functionID:          cbFuncID,
			metadata:            cbMeta,
			timeout:             opts.Timeout,
			telemetrySettings:   telemetrySettings,
			experimentalSandbox: opts.ExperimentalSandbox,
		},
	})
	if err != nil {
		return nil, err
	}
	initialResponseMessages := resumed.responseMessages
	if len(initialResponseMessages) > 0 {
		currentMessages = append(append([]types.Message(nil), currentMessages...), initialResponseMessages...)
		result.ResponseMessages = responseMessagesWithInitial(initialResponseMessages, nil)
	}
	initialInstructions := system
	instructionsForNextStep := system
	instructionMessagesForNextStep := instructionMessages

	// pendingDeferredToolCalls tracks provider tools whose results will arrive in
	// a subsequent response (SupportsDeferredResults=true). Key = toolCallID, value = toolName.
	pendingDeferredToolCalls := make(map[string]string)

	// lastStructuredOutputText is the last model response's StructuredOutputText
	// (TS currentModelResponse.structuredOutputText).
	var lastStructuredOutputText *string

	// lastResponseHeaders are the last model response's HTTP headers (the
	// final step's, for the end event and ResponseHeaders).
	var lastResponseHeaders map[string]string

	// Execute generation loop (for tool calling)
	// No step ceiling: TS loops while shouldStartNextStep() (the stop
	// conditions and the natural end of the run decide).
	for stepNum := 1; ; stepNum++ {
		// TS `if (steps.length > 0) mergedAbortSignal?.throwIfAborted()`: a
		// call aborted after a step ended (e.g. while a tool that ignores
		// ctx ran) fails before the next step starts, so PrepareStep and the
		// step callbacks are not called for it.
		if stepNum > 1 && ctx.Err() != nil {
			abortErr := context.Cause(ctx)
			if opts.Timeout.HasTotal() && deadlineFired(ctx, totalParent) && !hasTimeoutError(abortErr) {
				abortErr = opts.Timeout.timeoutError(TimeoutReasonTotal, abortErr)
			}
			return nil, abortErr
		}
		stepIndex := stepNum - 1
		// The per-step timeout starts with the step, before PrepareStep, as
		// TS arms its step timer at the top of the step loop.
		stepCtx := ctx
		var stepCancel context.CancelFunc
		if opts.Timeout != nil && opts.Timeout.HasPerStep() {
			// TS setAbortTimeout aborts the step with a TimeoutError
			// DOMException ("Step timeout of <ms>ms exceeded"): that is the
			// cause the model call and tools see (CreateTimeoutContext).
			stepCtx, stepCancel = opts.Timeout.CreateTimeoutContext(ctx, "step")
			defer stepCancel()
		}
		steeringMessages := steeringRun.takeMessages()
		if len(steeringMessages) > 0 {
			currentMessages = append(append([]types.Message(nil), currentMessages...), steeringMessages...)
		}
		// A step that a steering interrupt cancelled is made again as the same
		// step (TS e4039889ba): it keeps the steering messages it already
		// delivered, calls OnStepStart once, and starts every attempt with
		// the contexts the step started with.
		var stepDeliveredSteering []types.Message
		stepStartNotified := false
		stepStartRuntimeContext, stepStartToolsContext := runtimeContext, toolsContext
		// The instructions the step started with (TS commits instructionsForNextStep
		// only after the step ended, so a redo never sees a cancelled attempt's).
		stepStartSystem, stepStartInstructionMessages := instructionsForNextStep, instructionMessagesForNextStep
	stepAttempt:
		stepModel := opts.Model
		stepSystem := instructionsForNextStep
		stepInstructionMessages := instructionMessagesForNextStep
		stepMessages := currentMessages
		// TS checks system-role messages only in the call's prompt /
		// messages (standardizePrompt); the messages a PrepareStep returns go
		// straight to convertToLanguageModelPrompt. PrepareStep is caller
		// code and steering messages are user-role only, so allowing them
		// for that step does not admit untrusted system messages.
		// The call's own prompt and messages were checked by NormalizePrompt at
		// the start; a system message that an earlier PrepareStep returned stays
		// in the later steps' messages (TS stepMessagesForNextStep).
		stepAllowSystem := true
		stepSandbox := opts.ExperimentalSandbox
		stepTools := FilterActiveTools(opts.Tools, opts.ActiveTools)
		stepActiveTools := opts.ActiveTools
		stepToolChoice := opts.ToolChoice
		stepToolOrder := opts.ToolOrder
		stepProviderOptions := opts.ProviderOptions
		// Per-step call-setting overrides (audit row 60f97f6 / WG-STEP):
		// each starts from the outer call's value and is reset to it again
		// at the top of every step iteration, so an override from
		// PrepareStep never carries forward to a later step.
		stepMaxTokens := opts.MaxTokens
		stepTemperature := opts.Temperature
		stepTopP := opts.TopP
		stepTopK := opts.TopK
		stepPresencePenalty := opts.PresencePenalty
		stepFrequencyPenalty := opts.FrequencyPenalty
		stepStopSequences := opts.StopSequences
		stepSeed := opts.Seed
		stepReasoningLevel := opts.Reasoning

		accumulatedResponseMessages := responseMessagesWithInitial(initialResponseMessages, result.Steps)
		if opts.PrepareStep != nil {
			givenInstructions := stepSystem
			prepareMessages := CloneModelMessages(stepMessages)
			promptDeprecations.adopt(stepMessages, prepareMessages)
			prepared := opts.PrepareStep(ctx, PrepareStepOptions{
				Model:                        stepModel,
				System:                       stepSystem,
				Instructions:                 &givenInstructions,
				InitialInstructions:          &initialInstructions,
				InstructionMessages:          cloneInstructionMessages(stepInstructionMessages),
				InitialInstructionMessages:   cloneInstructionMessages(instructionMessages),
				Messages:                     prepareMessages,
				InitialMessages:              CloneModelMessages(initialMessages),
				ResponseMessages:             CloneModelMessages(accumulatedResponseMessages),
				UserContext:                  runtimeContext,
				RuntimeContext:               runtimeContext,
				ToolsContext:                 toolsContext,
				StepNumber:                   stepIndex,
				Steps:                        append([]types.StepResult(nil), result.Steps...),
				ExperimentalSteeringMessages: append([]types.Message(nil), steeringMessages...),
				Tools:                        stepTools,
				ToolChoice:                   stepToolChoice,
				ActiveTools:                  opts.ActiveTools,
				ToolOrder:                    stepToolOrder,
				ProviderOptions:              stepProviderOptions,
				ExperimentalSandbox:          stepSandbox,
				AccumulatedUsage:             result.Usage,
				MaxOutputTokens:              stepMaxTokens,
				Temperature:                  stepTemperature,
				TopP:                         stepTopP,
				TopK:                         stepTopK,
				PresencePenalty:              stepPresencePenalty,
				FrequencyPenalty:             stepFrequencyPenalty,
				StopSequences:                stepStopSequences,
				Seed:                         stepSeed,
				Reasoning:                    stepReasoningLevel,
			})
			if !override.Unset(prepared.Model) {
				stepModel = prepared.Model
			}
			if err := checkPreparedTools(prepared, opts.Tools, resolvedToolCallers); err != nil {
				return nil, err
			}
			if len(prepared.InstructionMessages) > 0 {
				if err := validateInstructionMessages(prepared.InstructionMessages); err != nil {
					return nil, err
				}
				stepInstructionMessages = cloneInstructionMessages(prepared.InstructionMessages)
				stepSystem = ""
			} else if preparedInstructionsSet(prepared.Instructions, &givenInstructions, stepSystem) {
				stepSystem = *prepared.Instructions
				stepInstructionMessages = nil
			} else if prepared.System != "" {
				stepSystem = prepared.System
				stepInstructionMessages = nil
			} else if prepared.InstructionMessages != nil {
				stepInstructionMessages = nil
			}
			if prepared.Messages != nil {
				// PrepareStep can return the same slice for several steps
				// or calls, so its messages are copied (TS 0b8cbfadb8): a
				// step's tools and approval functions all get this step's
				// slice, and no other step's.
				stepMessages = make([]types.Message, len(prepared.Messages))
				copy(stepMessages, prepared.Messages)
			}
			stepTools, stepActiveTools = applyPreparedTools(opts.Tools, stepTools, stepActiveTools, prepared)
			if prepared.ToolChoice.Type != "" {
				stepToolChoice = prepared.ToolChoice
			}
			if prepared.ToolOrder != nil {
				stepToolOrder = prepared.ToolOrder
			}
			if prepared.ProviderOptions != nil {
				// TS mergeObjects(providerOptions, prepareStepResult.providerOptions):
				// the returned options deep-merge onto the call's options.
				stepProviderOptions = promptutils.MergeProviderOptions(opts.ProviderOptions, prepared.ProviderOptions)
			}
			if !override.Unset(prepared.RuntimeContext) {
				runtimeContext = prepared.RuntimeContext
			}
			if prepared.ToolsContext != nil {
				toolsContext = prepared.ToolsContext
			}
			if !override.Unset(prepared.ExperimentalSandbox) {
				stepSandbox = prepared.ExperimentalSandbox
			}
			if prepared.MaxOutputTokens != nil {
				stepMaxTokens = prepared.MaxOutputTokens
			}
			if prepared.Temperature != nil {
				stepTemperature = prepared.Temperature
			}
			if prepared.TopP != nil {
				stepTopP = prepared.TopP
			}
			if prepared.TopK != nil {
				stepTopK = prepared.TopK
			}
			if prepared.PresencePenalty != nil {
				stepPresencePenalty = prepared.PresencePenalty
			}
			if prepared.FrequencyPenalty != nil {
				stepFrequencyPenalty = prepared.FrequencyPenalty
			}
			if prepared.StopSequences != nil {
				stepStopSequences = prepared.StopSequences
			}
			if prepared.Seed != nil {
				stepSeed = prepared.Seed
			}
			if prepared.Reasoning != nil {
				stepReasoningLevel = prepared.Reasoning
			}
		}

		// Apply deferred tool discovery (ai.ToolSearch) and tool-caller
		// routing (ExperimentalToolCallers) before resolving descriptions
		// and ordering. stepTools becomes the model-visible set;
		// stepExecutionTools is used to look up the tool actually invoked
		// (which may be a bound local caller with a stable model-visible
		// definition, per prepareToolsForToolCallers).
		stepTools = toolSearchState.Apply(stepTools, toolsContext, stepSandbox)
		stepExecutionTools, modelTools, toolCallerMessages := PrepareToolsForToolCallers(stepTools, resolvedToolCallers)
		stepTools = modelTools
		if len(toolCallerMessages) > 0 {
			stepMessages = AppendToolCallerMessages(stepMessages, toolCallerMessages)
		}

		// Steering messages are delivered when they are part of the messages
		// sent to the model after PrepareStep.
		stepDeliveredSteering = append(stepDeliveredSteering, steeringDeliveredMessages(steeringRun.resolveTakenMessages(stepIndex, stepMessages))...)
		deliveredSteeringMessages := stepDeliveredSteering
		if len(deliveredSteeringMessages) == 0 {
			deliveredSteeringMessages = nil
		}

		stepTools = resolveStepTools(ctx, stepTools, toolsContext, stepSandbox)
		stepTools = orderStepTools(stepTools, stepToolOrder)
		stepExecutionTools = resolveStepTools(ctx, stepExecutionTools, toolsContext, stepSandbox)
		instructionsForNextStep = stepSystem
		instructionMessagesForNextStep = stepInstructionMessages
		toolsByName := make(map[string]*types.Tool, len(stepExecutionTools))
		for i := range stepExecutionTools {
			toolsByName[stepExecutionTools[i].Name] = &stepExecutionTools[i]
		}

		// The prompt warnings of the step join its warnings and are logged as
		// one batch, without provider or model (TS promptWarnings).
		promptWarnings := flattenWarningBatches(promptDeprecations.forStep(stepMessages))
		stepPrompt, normErr := normalizeModelPrompt(stepCtx, types.Prompt{
			Messages: messagesForModel(stepMessages),
			// The sandbox description is not added to the prompt (TS:
			// "The experimental sandbox description is not added to the
			// model prompt automatically"; tool description functions and
			// PrepareStep read it).
			System: stepSystem,
		}, stepAllowSystem, effectiveDownload(opts.ExperimentalDownload), supportedURLChecker(stepModel))
		if normErr != nil {
			return nil, normErr
		}
		// TS logs them once the conversion succeeded (CR r100 stream2): a
		// failing conversion logs nothing.
		if len(promptWarnings) > 0 {
			logCallWarnings(LogWarningsOptions{Warnings: promptWarnings})
		}
		if err := validateStepToolResults(stepPrompt.Messages, opts.Tools); err != nil {
			return nil, err
		}
		stepPrompt = prependInstructionMessages(stepPrompt, stepInstructionMessages)
		// TS generateText runs prepareStepCallSettings (which validates the
		// step's settings) after convertToLanguageModelPrompt and before the
		// step start event.
		if err := validateMaxOutputTokens(stepMaxTokens); err != nil {
			return nil, err
		}

		// Emit OnStepStartEvent.
		stepStartEvent := OnStepStartEvent{
			CallID:              callID,
			StepNumber:          stepIndex,
			Provider:            stepModel.Provider(),
			ModelProvider:       stepModel.Provider(),
			ModelID:             stepModel.ModelID(),
			Instructions:        stepSystem,
			InstructionMessages: stepInstructionMessages,
			System:              stepSystem,
			Messages:            CloneModelMessages(stepMessages),
			// TS stepStartEvent.tools: the call's tools ("the tools available
			// for this generation"); ActiveTools narrows them for the step.
			Tools:               opts.Tools,
			ToolChoice:          stepToolChoice,
			ActiveTools:         stepActiveTools,
			ToolOrder:           stepToolOrder,
			ProviderOptions:     stepProviderOptions,
			Output:              opts.Output,
			Steps:               result.Steps,
			PreviousSteps:       result.Steps, // deprecated alias
			ExperimentalContext: runtimeContext,
			RuntimeContext:      runtimeContext,
			ToolsContext:        toolsContext,
		}
		if !stepStartNotified {
			Notify(ctx, stepStartEvent, opts.OnStepStart)
		}
		openStep = &stepStartEvent

		// Resolve ResponseFormat: prefer explicit opts.ResponseFormat; fall back
		// to Output's format. TS awaits output.responseFormat inside doGenerate,
		// so a failure fails the model call itself, after the step start and
		// the language model call start; the rejection propagates as is.
		responseFormat := opts.ResponseFormat
		var responseFormatErr error
		if responseFormat == nil {
			if op, ok := opts.Output.(outputProcessor); ok {
				responseFormat, responseFormatErr = op.ResponseFormat(stepCtx)
			}
		}

		// Build generate options
		genOpts := &provider.GenerateOptions{
			Prompt:                stepPrompt,
			AllowSystemMessages:   stepAllowSystem,
			AllowSystemInMessages: stepAllowSystem,
			Temperature:           stepTemperature,
			MaxTokens:             stepMaxTokens,
			TopP:                  stepTopP,
			TopK:                  stepTopK,
			FrequencyPenalty:      stepFrequencyPenalty,
			PresencePenalty:       stepPresencePenalty,
			StopSequences:         stepStopSequences,
			Seed:                  stepSeed,
			Headers:               opts.Headers,
			Tools:                 toolutil.ResolveToolSchemas(stepTools),
			ToolChoice:            preparedToolChoice(stepToolChoice),
			RuntimeContext:        runtimeContext,
			ToolsContext:          toolsContext,
			ResponseFormat:        responseFormat,
			Reasoning:             stepReasoningLevel,
			SendReasoning:         opts.SendReasoning,
			ProviderOptions:       stepProviderOptions,
			Telemetry:             telemetrySettings,
		}

		// Fire step-start telemetry. OTel implementations create a child step span
		// and embed it in the returned context so OnStepFinish can end it. The
		// tool choice is TS stepToolChoice (prepareToolChoice: unset is auto).
		// System is the step's instructions text, which TS folds into
		// promptMessages as the leading system message
		// (convertToLanguageModelPrompt). Instructions given as system
		// messages are already the leading messages of PromptMessages
		// (prependInstructionMessages), so InstructionMessages stays empty
		// and the serializer does not write them twice.
		stepTelSystem := ""
		if telemetrySettings.ShouldRecordInputs() {
			stepTelSystem = stepSystem
		}
		if !stepStartNotified {
			stepCtx = telemetry.FireOnStepStart(stepCtx, telemetry.TelemetryStepStartEvent{
				CallID:         callID,
				OperationType:  "ai.generateText",
				Settings:       telemetrySettings,
				StepNumber:     stepIndex,
				ModelProvider:  stepModel.Provider(),
				ModelID:        stepModel.ModelID(),
				ToolChoice:     preparedToolChoice(stepToolChoice),
				PromptMessages: genOpts.Prompt.Messages,
				System:         stepTelSystem,
				StepTools:      stepTools,
				RuntimeContext: telemetryRuntimeContextWithSensitivity(telemetrySettings, runtimeContext, opts.SensitiveRuntimeContext),
				ToolsContext:   telemetryToolsContext(telemetrySettings, toolsContext),
				Steps:          telemetry.RestrictStepContexts(result.Steps, telemetrySettings, opts.SensitiveRuntimeContext),
			})
		}
		stepStartNotified = true
		openStepTelemetryCtx = stepCtx

		// TS generateText takes one stepStartTimestampMs after onStepStart,
		// just before onLanguageModelCallStart, and measures both the step
		// time and the model call's response time from it (retries
		// included).
		stepStart := genNow()
		Notify(stepCtx, LanguageModelCallStartEvent{
			CallID:              callID,
			Provider:            stepModel.Provider(),
			ModelID:             stepModel.ModelID(),
			Instructions:        stepSystem,
			InstructionMessages: stepInstructionMessages,
			Messages:            stepMessages,
			Tools:               genOpts.Tools,
			MaxOutputTokens:     genOpts.MaxTokens,
			Temperature:         genOpts.Temperature,
			TopP:                genOpts.TopP,
			TopK:                genOpts.TopK,
			PresencePenalty:     genOpts.PresencePenalty,
			FrequencyPenalty:    genOpts.FrequencyPenalty,
			StopSequences:       genOpts.StopSequences,
			Seed:                genOpts.Seed,
			Reasoning:           genOpts.Reasoning,
		}, onLanguageModelCallStart)
		// The model call runs inside the returned ctx, which embeds the
		// telemetry integration's inference ("chat") span when one is
		// registered, so the provider's own HTTP-call spans become its
		// children (594029e) instead of siblings of nothing. Scoped to just
		// this call — stepCtx itself is unchanged for tool execution, which
		// should be parented under the step span, not the (by-then-ended)
		// model-call span.
		languageModelCallStart := telemetry.LanguageModelCallStartEvent{
			Settings:            telemetrySettings,
			CallID:              callID,
			ModelProvider:       stepModel.Provider(),
			ModelID:             stepModel.ModelID(),
			Prompt:              genOpts.Prompt,
			Messages:            stepMessages,
			InstructionMessages: stepInstructionMessages,
			Tools:               genOpts.Tools,
			System:              stepSystem,
			Temperature:         genOpts.Temperature,
			MaxOutputTokens:     genOpts.MaxTokens,
			TopP:                genOpts.TopP,
			TopK:                genOpts.TopK,
			PresencePenalty:     genOpts.PresencePenalty,
			FrequencyPenalty:    genOpts.FrequencyPenalty,
			StopSequences:       genOpts.StopSequences,
			Seed:                genOpts.Seed,
			Reasoning:           genOpts.Reasoning,
		}
		modelCallCtx := telemetry.FireOnLanguageModelCallStart(stepCtx, languageModelCallStart)

		openStepTelemetryCtx = modelCallCtx

		// Call the model with step context
		modelCallStart := stepStart
		var genResult *types.GenerateResult
		err := responseFormatErr
		// A steering interrupt cancels the model call while it has produced
		// no output (TS interruptController merged into the call's signal).
		interruptCtx, interruptCancel := context.WithCancel(modelCallCtx)
		var interrupted atomic.Bool
		stopWatchingInterrupt := steeringRun.watchInterrupt(func() {
			interrupted.Store(true)
			interruptCancel()
		})
		if err == nil {
			callRetries := opts.MaxRetries
			if interrupted.Load() {
				// An interrupt sent during PrepareStep cancels the call
				// before it starts. TS still calls doGenerate, with the
				// aborted signal, and the model's error ends the attempt;
				// the retry helper would refuse to start, so call once.
				zero := 0
				callRetries = &zero
			}
			genResult, err = doGenerateWithGatewayRetryVia(interruptCtx, stepModel, genOpts, callRetries, generateInTelemetry(stepModel, languageModelCallStart))
		}
		stopWatchingInterrupt()
		interruptCancel()
		if err != nil && interrupted.Load() && stepCtx.Err() == nil {
			// A caller abort or a timeout wins over an interrupt: the run
			// ends instead of making the model call again. Otherwise the
			// step is made again with the interrupting messages; the
			// cancelled call is not counted in the usage.
			runtimeContext, toolsContext = stepStartRuntimeContext, stepStartToolsContext
			instructionsForNextStep, instructionMessagesForNextStep = stepStartSystem, stepStartInstructionMessages
			if more := steeringRun.takeMessages(); len(more) > 0 {
				steeringMessages = append(steeringMessages, more...)
				currentMessages = append(append([]types.Message(nil), currentMessages...), more...)
			}
			goto stepAttempt
		}
		if err != nil && interrupted.Load() {
			// The caller's abort (or a timeout) won: report its reason, not
			// the interrupt's cancellation (TS throws mergedAbortSignal.reason).
			if cause := context.Cause(stepCtx); cause != nil {
				err = cause
			}
		}
		if err != nil {
			if opts.Timeout != nil {
				if opts.Timeout.HasPerStep() && deadlineFired(stepCtx, ctx) {
					err = opts.Timeout.timeoutError(TimeoutReasonStep, err)
				} else if opts.Timeout.HasTotal() && deadlineFired(ctx, totalParent) {
					err = opts.Timeout.timeoutError(TimeoutReasonTotal, err)
				}
			}
			// The deferred handler closes the step span (and, for the GenAI
			// integration, the nested "chat" span) through telemetry
			// onStepError with modelCallCtx (H4 item 2). TS generateText
			// reports an abort through onStepError too, so the spans record
			// it as an error.
			return nil, err
		}
		openStepTelemetryCtx = stepCtx
		lastStructuredOutputText = genResult.StructuredOutputText
		lastResponseHeaders = genResult.ResponseHeaders

		modelCallUsage := telemetryUsageFromUsage(genResult.Usage)
		performance := stepPerformanceFor(modelCallStart, genNow().Sub(modelCallStart).Milliseconds(), genResult.Usage, nil, nil)

		// Parse (validate / repair) the tool calls of this model call before
		// the language-model-call-end event (TS parseToolCall).
		// With tool choice none every tool call is rejected below, so user
		// repair/refine callbacks must not process them (TS #23843).
		parseRepair, parseRefine := repairToolCall, opts.ExperimentalRefineToolInput
		if stepToolChoice.Type == types.ToolChoiceNone {
			parseRepair, parseRefine = nil, nil
		}
		parsedToolCalls, preRefinementCalls, parseErr := parseToolCalls(stepCtx, genResult.ToolCalls, ParseToolCallOptions{
			Tools:               stepTools,
			RepairToolCall:      parseRepair,
			Instructions:        stepSystem,
			InstructionMessages: stepInstructionMessages,
			Messages:            stepMessages,
			RefineToolInput:     parseRefine,
			RuntimeContext:      runtimeContext,
			ToolsContext:        toolsContext,
		})
		if parseErr != nil {
			// Parsing fails only when the call is aborted (a repair is
			// abandoned): TS throwIfAborted() rethrows the abort reason, the
			// step or total TimeoutError when that deadline fired.
			if opts.Timeout.HasPerStep() && deadlineFired(stepCtx, ctx) {
				parseErr = opts.Timeout.timeoutError(TimeoutReasonStep, parseErr)
			} else if opts.Timeout.HasTotal() && deadlineFired(ctx, totalParent) {
				parseErr = opts.Timeout.timeoutError(TimeoutReasonTotal, parseErr)
			} else if cause := context.Cause(stepCtx); cause != nil && abortCauseIs(parseErr, context.Canceled) {
				parseErr = cause
			}
			return nil, parseErr
		}
		genResult.ToolCalls = parsedToolCalls

		// URL-backed generated files are downloaded once, before anything
		// observes the content (TS convertLanguageModelContent).
		if resolvedContent, resolveErr := resolveContentFilesWith(stepCtx, genResult.Content, opts.ExperimentalDownload); resolveErr != nil {
			return nil, resolveErr
		} else if len(resolvedContent) > 0 {
			resolvedResult := *genResult
			resolvedResult.Content = resolvedContent
			genResult = &resolvedResult
		}

		// A deferred provider result is checked against the call's tools, not
		// the step's active tools (TS convertLanguageModelContent gets `tools`).
		callToolsByName := toolsByNameOf(opts.Tools)
		if err := validateToolResultParts(genResult.Content, genResult.ToolCalls, callToolsByName); err != nil {
			return nil, err
		}
		if content, changed := withDeferredToolResultMetadata(genResult.Content, genResult.ToolCalls, callToolsByName); changed {
			withMetadata := *genResult
			withMetadata.Content = content
			genResult = &withMetadata
		}

		responseID := ""
		responseModelID := stepModel.ModelID()
		if meta := responseMetadataFromGenerateResultWithID(stepModel, genResult, generateID); meta != nil {
			responseID = meta.ID
			if meta.ModelID != "" {
				responseModelID = meta.ModelID
			}
		}
		Notify(stepCtx, LanguageModelCallEndEvent{
			CallID:           callID,
			Provider:         stepModel.Provider(),
			ModelID:          responseModelID,
			FinishReason:     genResult.FinishReason,
			Usage:            genResult.Usage,
			Content:          generateResultContentParts(genResult),
			ResponseID:       responseID,
			ProviderMetadata: genResult.ProviderMetadata,
			Request:          languageModelCallRequest(urlnorm.RequestOrigin(genResult.RequestURL)),
			Performance:      languageModelCallPerformance(performance),
		}, onLanguageModelCallEnd)
		telemetry.FireOnLanguageModelCallEnd(stepCtx, telemetry.LanguageModelCallEndEvent{
			Settings:         telemetrySettings,
			CallID:           callID,
			ModelProvider:    stepModel.Provider(),
			ModelID:          responseModelID, // the response model (TS event.modelId), not the request model
			FinishReason:     string(genResult.FinishReason),
			Usage:            modelCallUsage,
			Content:          generateResultContentParts(genResult),
			ResponseID:       responseID,
			ProviderMetadata: genResult.ProviderMetadata,
			Performance:      languageModelCallPerformance(performance),
			RequestURL:       urlnorm.RequestOrigin(genResult.RequestURL),
		})

		if violation := checkToolChoiceViolation(stepToolChoice, genResult.ToolCalls, genResult.FinishReason, stepModel.Provider(), stepModel.ModelID(), generateResultContentParts(genResult)); violation != nil {
			return nil, violation
		}

		// Extract sources, files, and reasoning from content parts
		var stepSources []types.SourceContent
		var stepFiles []types.GeneratedFileContent
		var stepReasoning []types.ReasoningContent
		for _, part := range genResult.Content {
			switch v := part.(type) {
			case types.SourceContent:
				stepSources = append(stepSources, v)
			case types.GeneratedFileContent:
				stepFiles = append(stepFiles, v)
			case types.ReasoningContent:
				stepReasoning = append(stepReasoning, v)
			}
		}
		stepReasoningText := buildReasoningText(stepReasoning)

		stepRawFinishReason := genResult.RawFinishReason

		// Build response metadata for this step.
		stepResp := generateStepResponseFromGenerateResultWithID(stepModel, genResult, generateID)
		requestBody := any(nil)
		responseBody := any(nil)
		if include.RequestBody {
			requestBody = genResult.RawRequest
		}
		if include.ResponseBody {
			responseBody = stepResp.Body
		}
		stepRequest := types.StepRequest{Body: requestBody, URL: urlnorm.RequestOrigin(genResult.RequestURL)}
		if include.RequestMessages {
			stepRequest.Messages = CloneModelMessages(stepMessages)
		}

		// Create step result
		stepResult := types.StepResult{
			CallID:                       callID,
			ExperimentalSteeringMessages: deliveredSteeringMessages,
			StepNumber:                   stepIndex,
			Model:                        types.StepModel{Provider: stepModel.Provider(), ModelID: stepModel.ModelID()},
			Content:                      genResult.Content,
			Text:                         genResult.Text,
			Reasoning:                    stepReasoning,
			ReasoningText:                stepReasoningText,
			Files:                        stepFiles,
			ToolCalls:                    genResult.ToolCalls,
			StaticToolCalls:              filterStaticToolCalls(genResult.ToolCalls),
			DynamicToolCalls:             filterDynamicToolCalls(genResult.ToolCalls),
			ToolResults:                  []types.ToolResult{},
			FinishReason:                 genResult.FinishReason,
			RawFinishReason:              stepRawFinishReason,
			Usage:                        genResult.Usage,
			Performance:                  performance,
			Warnings:                     stepWarningsWithPrompt(promptWarnings, genResult.Warnings),
			Sources:                      stepSources,
			Request:                      stepRequest,
			Response: types.StepResponse{
				ID:        stepResp.ID,
				Timestamp: stepResp.Timestamp,
				ModelID:   stepResp.ModelID,
				Headers:   stepResp.Headers,
				Body:      responseBody,
			},
			ProviderMetadata: genResult.ProviderMetadata,
			ToolsContext:     toolsContext,
			RuntimeContext:   runtimeContext,
		}

		// Update accumulated usage
		result.Usage = result.Usage.Add(genResult.Usage)

		hasUserApproval := false
		var rawStepToolResults []types.ToolResult
		toolResultsBefore := len(result.ToolResults)

		// Check if there are tool calls to execute
		genResult.ToolCalls = enrichToolCallMetadata(genResult.ToolCalls, stepTools)
		stepResult.ToolCalls = genResult.ToolCalls
		stepResult.StaticToolCalls = filterStaticToolCalls(genResult.ToolCalls)
		stepResult.DynamicToolCalls = filterDynamicToolCalls(genResult.ToolCalls)
		stepResult.Content = generateResultContentParts(genResult)
		result.ToolCalls = append(result.ToolCalls, genResult.ToolCalls...)
		result.StaticToolCalls = filterStaticToolCalls(result.ToolCalls)
		result.DynamicToolCalls = filterDynamicToolCalls(result.ToolCalls)

		workflowBlocked := workflowBlockedToolStep(opts.Internal, genResult.FinishReason, stepResult.Content)
		// With no tools at all the model's calls are all invalid (NoSuchTool)
		// or provider-executed dynamic calls; TS still answers every invalid
		// client call with a tool-error output.
		toolsToExecute := genResult.ToolCalls
		if len(stepTools) == 0 {
			toolsToExecute = invalidClientToolCalls(genResult.ToolCalls)
		}
		resolveApprovals := len(toolsToExecute) > 0 && !workflowBlocked && len(stepTools) > 0

		// Notify the tools that the tool calls are available and resolve each
		// call's approval in the same pass, before any tool runs (TS
		// generateText: per valid call with a known tool, OnInputStart, then
		// OnInputAvailable, then resolveToolApproval; an error fails the call).
		approvalIDs := toolCallEventCallbacks{generateID: generateID, approvalID: internalApprovalID(opts.Internal, generateID)}
		stepParents := append(ctxChain[:len(ctxChain):len(ctxChain)], stepCtx)
		preApprovals, err := notifyToolCallsAndResolveApprovals(stepCtx, genResult.ToolCalls, stepExecutionTools, stepMessages, runtimeContext, toolsContext, opts.ToolApproval, resolveApprovals, approvalIDs.newApprovalID, stepParents...)
		if err != nil {
			return nil, err
		}

		if len(toolsToExecute) > 0 && !workflowBlocked {
			// Execute tools with context flow (v6.0) and structured callbacks (v6.1)
			toolCallbacks := toolCallEventCallbacks{
				callID:              callID,
				onStart:             opts.OnToolExecutionStart,
				onFinish:            opts.OnToolExecutionEnd,
				fallbackStart:       opts.OnToolCallStart,
				fallbackFinish:      opts.OnToolCallFinish,
				stepNum:             stepIndex,
				modelProvider:       stepModel.Provider(),
				modelID:             stepModel.ModelID(),
				messages:            stepMessages,
				experimentalContext: runtimeContext,
				runtimeContext:      runtimeContext,
				toolsContext:        toolsContext,
				functionID:          cbFuncID,
				metadata:            cbMeta,
				timeout:             opts.Timeout,
				telemetrySettings:   telemetrySettings,
				experimentalSandbox: stepSandbox,
				toolExecutionMs:     map[string]int64{},
				now:                 genToolNow,
				generateID:          generateID,
				approvalID:          approvalIDs.approvalID,
				executionBlocked:    !isToolExecutionAllowedFinishReason(genResult.FinishReason),
				withoutCallMetadata: opts.Internal != nil && opts.Internal.ClientToolResultsWithoutCallMetadata,
				ctxParents:          stepParents,
			}
			toolCallbacks.preApprovals = preApprovals
			// Tools run inside the step context: the TS step timeout aborts the
			// whole step (mergedAbortSignal also feeds executeTools), and the
			// tool spans parent under the step span.
			toolResults, err := executeToolsConfigured(stepCtx, toolsToExecute, stepExecutionTools, runtimeContext, toolsContext, opts.ToolApproval, &result.Usage, toolCallbacks, toolCallConcurrency)
			if failure := unwrapToolCallFailure(err); failure != nil {
				return nil, failure
			}
			if err != nil {
				if opts.Timeout.HasPerStep() && deadlineFired(stepCtx, ctx) {
					err = opts.Timeout.timeoutError(TimeoutReasonStep, err)
				} else if opts.Timeout.HasTotal() && deadlineFired(ctx, totalParent) {
					err = opts.Timeout.timeoutError(TimeoutReasonTotal, err)
				}
				var conversionErr *toolResultModelOutputError
				if errwalk.AsTarget(err, &conversionErr) {
					return nil, conversionErr.Unwrap()
				}
				return nil, err
			}

			// TS generateText builds an invalid call's tool-error without the
			// call's toolMetadata and title ("insert error tool outputs for
			// invalid tool calls"; streamLanguageModelCall keeps both).
			withoutInvalidCallToolMetadata(toolResults, toolsToExecute)

			// Validate tool results (v6.0.57)
			// This ensures provider-executed tools have proper results
			if err := validateToolResults(toolResults); err != nil {
				return nil, err
			}

			// TS toolResults holds only tool-result content parts; approval
			// requests, auto-denied calls and pending provider-executed
			// markers stay out (the content parts carry them).
			rawStepToolResults = toolResults
			publicResults := types.ResultsForPublicView(toolResults)
			stepResult.ToolResults = publicResults
			stepResult.StaticToolResults = filterStaticToolResults(publicResults)
			stepResult.DynamicToolResults = filterDynamicToolResults(publicResults)
			// An approved local call that did not run (no Execute, or a finish
			// reason that blocks execution) still records its approval
			// request and response, as TS does.
			// attachToolApprovalSignatures leaves an automatic denial unsigned
			// (TS 63593a7f6a).
			attachToolApprovalSignatures(toolResults, opts.ExperimentalToolApprovalSecret)
			contentResults := invalidToolErrorsFirst(withApprovedUnexecutedCalls(toolResults, toolsToExecute, stepExecutionTools, preApprovals), toolsToExecute)
			stepResult.Content = append(stepResult.Content, attachInputSchemaInputs(toolResultsToContentParts(contentResults, opts.ExperimentalToolApprovalSecret), inputSchemaInputs(preRefinementCalls, genResult.ToolCalls))...)
			stepResult.Performance = finishStepPerformanceAt(stepResult.Performance, stepStart, genNow(), toolCallbacks.toolExecutionMs)
			result.ToolResults = append(result.ToolResults, publicResults...)
			result.StaticToolResults = filterStaticToolResults(result.ToolResults)
			result.DynamicToolResults = filterDynamicToolResults(result.ToolResults)
			for _, tr := range toolResults {
				if tr.ApprovalStatus == types.ToolApprovalStatusUserApproval {
					hasUserApproval = true
				}
			}

			// WorkflowAgent: answer provider-executed calls that got no result
			// with an empty text result (TS resolveProviderToolResult). The
			// loop still ends after a step without client tool calls (TS
			// modelCallIterator done rule).
			if opts.Internal != nil && opts.Internal.ContinueOnMissingProviderResult && providerResultFinishAllowed(genResult.FinishReason) {
				answered := func(id string) bool { return contentAnswersProviderCall(stepResult.Content, id) }
				for _, call := range missingProviderResultCalls(genResult.ToolCalls, toolsByName, answered) {
					synthetic := emptyProviderResult(call, stepModel.Provider(), stepModel.ModelID())
					stepResult.Content = append(stepResult.Content, toolResultContentFromToolResult(synthetic))
					stepResult.ToolResults = append(stepResult.ToolResults, synthetic)
					result.ToolResults = append(result.ToolResults, synthetic)
				}
				stepResult.StaticToolResults = filterStaticToolResults(stepResult.ToolResults)
				stepResult.DynamicToolResults = filterDynamicToolResults(stepResult.ToolResults)
				result.StaticToolResults = filterStaticToolResults(result.ToolResults)
				result.DynamicToolResults = filterDynamicToolResults(result.ToolResults)
			}

			// Build response messages: assistant + tool results.
			stepResponseMsgs := providerutils.ConvertToResponseMessages(
				genResult.ToolCalls,
				stepResult.Content,
				toolResults,
			)
			// TS generate-text.ts: `messagesForNextStep = [...stepMessages,
			// ...stepResponseMessages]` — stepMessages already carries this
			// step's AppendToolCallerMessages announcement (line 1115 above),
			// so that announcement persists into the next step's history.
			// Using currentMessages here (the pre-announcement value) instead
			// of stepMessages would drop it after one step.
			currentMessages = append(append([]types.Message(nil), stepMessages...), stepResponseMsgs...)
			stepResult.ResponseMessages = stepResponseMsgs
			stepResult.Response.Messages = CloneModelMessages(stepResponseMsgs)
		} else {
			stepResult.Performance = finishStepPerformanceAt(stepResult.Performance, stepStart, genNow(), nil)
			// No more tool calls, we're done
			result.Text = genResult.Text
			result.Reasoning = stepReasoning
			result.ReasoningText = stepReasoningText
			result.FinishReason = genResult.FinishReason
			result.RawFinishReason = stepRawFinishReason
			result.ContextManagement = genResult.ContextManagement
			result.RawRequest = requestBody
			result.RawResponse = responseBody
			result.ResponseHeaders = genResult.ResponseHeaders
			result.ProviderMetadata = genResult.ProviderMetadata
			result.Request = stepRequest
			result.Response = types.StepResponse{
				ID:        stepResp.ID,
				Timestamp: stepResp.Timestamp,
				ModelID:   stepResp.ModelID,
				Headers:   stepResp.Headers,
				Body:      responseBody,
			}

			// Build response messages for this (final) step.
			finalCalls, finalContent := genResult.ToolCalls, stepResult.Content
			if workflowBlocked {
				finalCalls, finalContent = workflowBlockedResponse(finalCalls, finalContent)
			}
			finalMsgs := providerutils.ConvertToResponseMessages(
				finalCalls,
				finalContent,
				nil,
			)
			// Same rationale as the tool-calls branch above: TS updates
			// messagesForNextStep unconditionally after every step, not only
			// when there were tool calls (relevant if the loop continues past
			// a tool-call-less step, e.g. a pending deferred provider tool).
			currentMessages = append(append([]types.Message(nil), stepMessages...), finalMsgs...)
			stepResult.ResponseMessages = finalMsgs
			stepResult.Response.Messages = CloneModelMessages(finalMsgs)
			result.Response.Messages = CloneModelMessages(finalMsgs)

		}

		// Provider-executed results the model returned in this response are
		// tool-result content parts, so TS toolResults has them (in content
		// order, before the locally executed results).
		if providerResults := providerToolResultsFromContent(generateResultContentParts(genResult), rawStepToolResults); len(providerResults) > 0 {
			stepResult.ToolResults = append(providerResults, stepResult.ToolResults...)
			stepResult.StaticToolResults = filterStaticToolResults(stepResult.ToolResults)
			stepResult.DynamicToolResults = filterDynamicToolResults(stepResult.ToolResults)
			result.ToolResults = append(result.ToolResults[:toolResultsBefore:toolResultsBefore], stepResult.ToolResults...)
			result.StaticToolResults = filterStaticToolResults(result.ToolResults)
			result.DynamicToolResults = filterDynamicToolResults(result.ToolResults)
		}

		// TS toolResults holds only tool-result content parts: a failed call
		// (an execution error, an invalid call, a provider isError result) is
		// a tool-error content part only (owner ruling r71). The telemetry
		// step end keeps the failures: TelemetryStepEndEvent has no content,
		// so its ToolResults carry them.
		stepTelemetryToolResults := stepResult.ToolResults
		if successful := successfulToolResults(stepResult.ToolResults); len(successful) != len(stepResult.ToolResults) {
			stepResult.ToolResults = successful
			stepResult.StaticToolResults = filterStaticToolResults(successful)
			stepResult.DynamicToolResults = filterDynamicToolResults(successful)
			result.ToolResults = append(result.ToolResults[:toolResultsBefore:toolResultsBefore], successful...)
			result.StaticToolResults = filterStaticToolResults(result.ToolResults)
			result.DynamicToolResults = filterDynamicToolResults(result.ToolResults)
		}

		// Deferred provider tool tracking (mirrors TS SDK pendingDeferredToolCalls).
		// Scan the current step's tool calls: if a provider tool with SupportsDeferredResults
		// did not return its result inline in this response, register it as pending so the
		// step loop continues even when FinishReason is not ToolCalls.
		// Some providers omit the execution flag on deferred calls. Dispatch
		// classification handles that fallback.
		// Every tool-result or tool-error part the model returns is a
		// provider result (TS convertLanguageModelContent), so each one, by
		// value or pointer, answers its call, as in the legacy loop.
		resultIDs := modelToolResultIDs(genResult.Content)
		for _, call := range genResult.ToolCalls {
			tool := toolsByName[call.ToolName]
			if tool == nil || !tool.ProviderExecuted || !tool.SupportsDeferredResults || aibridge.IsClientToolCall(call, tool) {
				continue
			}
			if !resultIDs[call.ID] {
				pendingDeferredToolCalls[call.ID] = call.ToolName
			}
		}
		// Remove entries resolved by tool-result parts in the current response.
		for id := range resultIDs {
			delete(pendingDeferredToolCalls, id)
		}

		// Log this step's model warnings once per model call (TS
		// generate-text.ts logWarnings, called per step just before the step
		// is pushed onto steps).
		logCallWarnings(LogWarningsOptions{Warnings: genResult.Warnings, Provider: stepModel.Provider(), Model: stepModel.ModelID()})

		// Add step to results
		result.Steps = append(result.Steps, stepResult)
		result.Content = append(result.Content, stepResult.Content...)
		result.Sources = append(result.Sources, stepResult.Sources...)
		result.Files = append(result.Files, stepResult.Files...)
		result.Warnings = append(result.Warnings, stepResult.Warnings...)
		result.ResponseMessages = CloneModelMessages(responseMessagesWithInitial(initialResponseMessages, result.Steps))
		result.FinalStep = stepResult

		openStep = nil
		openStepTelemetryCtx = nil

		// Call step finish callback (v6.0: with user context)
		if onStepEnd != nil {
			_ = guard.Call("callback", func() { onStepEnd(ctx, stepResult, runtimeContext) })
		}

		// Emit structured OnStepFinishEvent.
		Notify(ctx, OnStepFinishEvent{
			CallID:             callID,
			StepNumber:         stepResult.StepNumber,
			Model:              stepResult.Model,
			ModelProvider:      stepResult.Model.Provider,
			ModelID:            stepResult.Model.ModelID,
			Text:               stepResult.Text,
			Content:            stepResult.Content,
			Reasoning:          stepResult.Reasoning,
			ReasoningText:      stepResult.ReasoningText,
			ToolCalls:          stepResult.ToolCalls,
			StaticToolCalls:    stepResult.StaticToolCalls,
			DynamicToolCalls:   stepResult.DynamicToolCalls,
			ToolResults:        stepResult.ToolResults,
			StaticToolResults:  stepResult.StaticToolResults,
			DynamicToolResults: stepResult.DynamicToolResults,
			FinishReason:       stepResult.FinishReason,
			RawFinishReason:    stepResult.RawFinishReason,
			Usage:              stepResult.Usage,
			Performance:        stepResult.Performance,
			Warnings:           stepResult.Warnings,
			Sources:            stepResult.Sources,
			Files:              stepResult.Files,
			ProviderMetadata:   stepResult.ProviderMetadata,
			ResponseHeaders:    genResult.ResponseHeaders,
			// TS GenerateTextStepEndEvent = StepResult, which carries
			// experimental_steeringMessages (step-result.ts).
			ExperimentalSteeringMessages: stepResult.ExperimentalSteeringMessages,
			// The step's request/response, so the bodies follow Include as
			// in TS (the step-end event is the StepResult).
			Request: generateStepRequestOf(stepResult.Request),
			Response: GenerateStepResponse{
				ID:        stepResult.Response.ID,
				Timestamp: stepResult.Response.Timestamp,
				ModelID:   stepResult.Response.ModelID,
				Headers:   stepResult.Response.Headers,
				Messages:  CloneModelMessages(stepResult.ResponseMessages),
				Body:      stepResult.Response.Body,
			},
			ExperimentalContext: runtimeContext,
			RuntimeContext:      runtimeContext,
			ToolsContext:        toolsContext,
		}, onStepEndEvent)

		// Fire step-finish telemetry — OTel implementation ends the child step span.
		{
			stepTelUsage := telemetry.TelemetryUsage{
				InputTokens:  genResult.Usage.InputTokens,
				OutputTokens: genResult.Usage.OutputTokens,
				TotalTokens:  genResult.Usage.TotalTokens,
			}
			if genResult.Usage.InputDetails != nil {
				stepTelUsage.NoCacheInputTokens = genResult.Usage.InputDetails.NoCacheTokens
				stepTelUsage.CacheReadInputTokens = genResult.Usage.InputDetails.CacheReadTokens
				stepTelUsage.CacheCreationInputTokens = genResult.Usage.InputDetails.CacheWriteTokens
			}
			if genResult.Usage.OutputDetails != nil {
				stepTelUsage.OutputTextTokens = genResult.Usage.OutputDetails.TextTokens
				stepTelUsage.ReasoningTokens = genResult.Usage.OutputDetails.ReasoningTokens
			}
			var stepTelFiles []types.GeneratedFileContent
			var stepTelReasoning []types.ReasoningContent
			for _, part := range genResult.Content {
				switch v := part.(type) {
				case types.GeneratedFileContent:
					stepTelFiles = append(stepTelFiles, v)
				case types.ReasoningContent:
					stepTelReasoning = append(stepTelReasoning, v)
				}
			}
			stepEndEvent := telemetry.TelemetryStepEndEvent{
				CallID:           callID,
				OperationType:    "ai.generateText",
				StepNumber:       stepIndex,
				FinishReason:     string(genResult.FinishReason),
				Usage:            stepTelUsage,
				Text:             genResult.Text,
				Reasoning:        telemetry.JoinReasoning(stepTelReasoning),
				ReasoningParts:   stepTelReasoning,
				ReasoningFiles:   reasoningFilesOf(genResult.Content),
				ToolCalls:        genResult.ToolCalls,
				ToolResults:      stepTelemetryToolResults,
				Files:            stepTelFiles,
				ProviderMetadata: genResult.ProviderMetadata,
				// TS onStepEnd records event.response.id/modelId/timestamp.
				ResponseID:        stepResult.Response.ID,
				ResponseModelID:   stepResult.Response.ModelID,
				ResponseTimestamp: stepResult.Response.Timestamp,
				Performance:       languageModelCallPerformance(performance),
				Settings:          telemetrySettings,
				RuntimeContext:    telemetryRuntimeContextWithSensitivity(telemetrySettings, runtimeContext, opts.SensitiveRuntimeContext),
				ToolsContext:      telemetryToolsContext(telemetrySettings, toolsContext),
			}
			// TS: the step-end event is the StepResult.
			stepEndEvent.SetStepResult(stepResult)
			telemetry.FireOnStepEnd(stepCtx, stepEndEvent)
		}

		// An interrupted step (provider stream ended without a completion
		// signal) never continues the loop (TS #23778). TS checks it first in
		// shouldStartNextStep, so an interrupted step that requested an
		// approval leaves the steering reason at "finished".
		if genResult.FinishReason == types.FinishReasonInterrupted {
			break
		}

		if hasUserApproval {
			// The step keeps the model's own finish reason (normally
			// "tool-calls"), as in TS; pending approvals are reported as
			// tool-approval-request content, not as a finish reason.
			result.Text = stepResult.Text
			result.FinishReason = stepResult.FinishReason
			steeringEndReason = SteeringWaitingForToolResults
			stoppedBy = pendingToolCallStoppedBy(result.Steps[len(result.Steps)-1])
			break
		}

		// Check if we should continue.
		// Continue when there are local tool calls in the turn OR when a provider
		// tool with SupportsDeferredResults has not yet delivered its result.
		hasLocalToolCalls := false
		for _, call := range genResult.ToolCalls {
			if aibridge.IsClientToolCall(call, toolsByName[call.ToolName]) {
				hasLocalToolCalls = true
				break
			}
		}
		hasPendingDeferred := len(pendingDeferredToolCalls) > 0
		// Continue only after every local tool call has an output or was
		// denied (TS: clientToolOutputs + denied === clientToolCalls). Calls
		// left unexecuted because of an unsafe finish reason stop the loop.
		if hasUnresolvedLocalToolCalls(genResult.ToolCalls, toolsByName, rawStepToolResults) {
			steeringEndReason = SteeringWaitingForToolResults
			stoppedBy = pendingToolCallStoppedBy(result.Steps[len(result.Steps)-1])
			break
		}
		if !hasLocalToolCalls && !hasPendingDeferred {
			// A waiting steering message keeps the loop going for another
			// step, unless the step failed. A queued message waits for a
			// task that was not cut off (TS generate-text.ts 984-992).
			isTruncated := genResult.FinishReason == types.FinishReasonLength || genResult.FinishReason == types.FinishReasonContentFilter
			if !steeringRun.hasPendingMessages() && (isTruncated || !steeringRun.promoteQueuedMessage()) {
				stoppedBy = modelStoppedBy(result.Steps[len(result.Steps)-1])
				break
			}
			if genResult.FinishReason == types.FinishReasonError {
				steeringEndReason = SteeringError
				break
			}
		}

		// TS evaluates stop conditions only when the loop would otherwise
		// continue (client tool calls resolved, plus results or pending
		// deferred provider results); on natural ends they are not called.
		if len(stopConditions) > 0 {
			state := StopConditionState{
				Steps:    result.Steps,
				Messages: CloneModelMessages(currentMessages),
				Usage:    result.Usage,
			}
			if reason := EvaluateStopConditions(stopConditions, state); reason != "" {
				result.StopReason = reason
				lastStep := result.Steps[len(result.Steps)-1]
				result.Text = lastStep.Text
				result.FinishReason = lastStep.FinishReason
				steeringEndReason = SteeringStopCondition
				stoppedBy = StoppedByStopCondition
				break
			}
		}

		// TS generate-text.ts: the step timeout aborts the shared signal for
		// good, so the next iteration's throwIfAborted() rejects with the
		// step TimeoutError (a tool that swallowed the abort does not
		// prevent it).
		if opts.Timeout.HasPerStep() && deadlineFired(stepCtx, ctx) {
			return nil, opts.Timeout.timeoutError(TimeoutReasonStep, stepCtx.Err())
		}
	}

	steeringRun.end(steeringEndReason)
	result.StoppedBy = stoppedBy

	// Populate TotalUsage and final shortcuts before finish callbacks observe the result.
	result.TotalUsage = result.Usage
	if len(result.Steps) > 0 {
		result.FinalStep = cloneStepResultMessages(result.Steps[len(result.Steps)-1])
		// Final-step shortcuts always reflect the last step (TS
		// DefaultGenerateTextResult getters), also when the loop ended after a
		// step with tool calls.
		result.Text = result.FinalStep.Text
		result.Reasoning = result.FinalStep.Reasoning
		result.ReasoningText = result.FinalStep.ReasoningText
		result.FinishReason = result.FinalStep.FinishReason
		result.RawFinishReason = result.FinalStep.RawFinishReason
		result.ProviderMetadata = result.FinalStep.ProviderMetadata
		result.Request = result.FinalStep.Request
		result.Response = result.FinalStep.Response
		result.Response.Messages = CloneModelMessages(result.Response.Messages)
		result.ResponseHeaders = lastResponseHeaders
		result.ResponseMessages = CloneModelMessages(responseMessagesWithInitial(initialResponseMessages, result.Steps))
		result.RawRequest = result.Request.Body
		result.RawResponse = result.Response.Body
	}

	// Fire OnFinish — integrations record output attributes and end their spans.
	telUsage := telemetry.TelemetryUsage{
		InputTokens:  result.Usage.InputTokens,
		OutputTokens: result.Usage.OutputTokens,
		TotalTokens:  result.Usage.TotalTokens,
	}
	if result.Usage.InputDetails != nil {
		telUsage.NoCacheInputTokens = result.Usage.InputDetails.NoCacheTokens
		telUsage.CacheReadInputTokens = result.Usage.InputDetails.CacheReadTokens
		telUsage.CacheCreationInputTokens = result.Usage.InputDetails.CacheWriteTokens
	}
	if result.Usage.OutputDetails != nil {
		telUsage.OutputTextTokens = result.Usage.OutputDetails.TextTokens
		telUsage.ReasoningTokens = result.Usage.OutputDetails.ReasoningTokens
	}
	// TS onEndEvent.model is the final step's model (a PrepareStep model
	// override included).
	endProvider, endModelID := finalStepModel(result.Steps, opts.Model.Provider(), opts.Model.ModelID())
	// The telemetry onEnd runs after the end callbacks: TS notify([onEnd,
	// telemetry.onEnd]) starts the callback first.
	endTelemetry := telemetry.TelemetryFinishEvent{
		CallID:           callID,
		OperationType:    "ai.generateText",
		FinishReason:     string(result.FinishReason),
		Usage:            telUsage,
		Content:          allStepsContent(result.Steps),
		ModelProvider:    endProvider,
		ModelID:          endModelID,
		Text:             result.Text,
		Reasoning:        telemetry.JoinReasoning(result.Reasoning),
		ToolCalls:        result.ToolCalls,
		ToolResults:      result.ToolResults,
		ReasoningParts:   result.Reasoning,
		ReasoningFiles:   reasoningFilesOf(result.FinalStep.Content),
		Files:            result.Files,
		Sources:          allStepsSources(result.Steps),
		Warnings:         allStepsWarnings(result.Steps),
		ProviderMetadata: result.ProviderMetadata,
		Settings:         telemetrySettings,
		RuntimeContext:   telemetryRuntimeContextWithSensitivity(telemetrySettings, runtimeContext, opts.SensitiveRuntimeContext),
		ToolsContext:     telemetryToolsContext(telemetrySettings, toolsContext),
	}

	// Call end callback (v6.0: with user context)
	if onEnd != nil {
		_ = guard.Call("callback", func() { onEnd(ctx, result, runtimeContext) })
	}

	// Emit structured OnFinishEvent.
	// Usage = last step's usage; TotalUsage = sum across all steps.
	var finishUsage types.Usage
	var finishRawReason string
	var lastModel types.StepModel
	var lastStepNum int
	var lastReasoning []types.ReasoningContent
	var lastReasoningText string
	var lastToolCalls []types.ToolCall
	var lastToolResults []types.ToolResult
	var lastStaticCalls, lastDynamicCalls []types.ToolCall
	var lastStaticResults, lastDynamicResults []types.ToolResult
	var lastSources []types.SourceContent
	if len(result.Steps) > 0 {
		last := result.Steps[len(result.Steps)-1]
		finishUsage = last.Usage
		finishRawReason = last.RawFinishReason
		lastModel = last.Model
		lastStepNum = last.StepNumber
		lastReasoning = last.Reasoning
		lastReasoningText = last.ReasoningText
		lastToolCalls = last.ToolCalls
		lastToolResults = last.ToolResults
		lastStaticCalls = last.StaticToolCalls
		lastDynamicCalls = last.DynamicToolCalls
		lastStaticResults = last.StaticToolResults
		lastDynamicResults = last.DynamicToolResults
		lastSources = last.Sources
	}
	var finalRequestMessages []types.Message
	if len(result.Steps) > 0 {
		finalRequestMessages = result.Steps[len(result.Steps)-1].Request.Messages
	}
	finishEvent := OnFinishEvent{
		CallID:             callID,
		StepNumber:         lastStepNum,
		Model:              lastModel,
		ModelProvider:      lastModel.Provider,
		ModelID:            lastModel.ModelID,
		Text:               result.Text,
		Reasoning:          lastReasoning,
		ReasoningText:      lastReasoningText,
		ToolCalls:          lastToolCalls,
		StaticToolCalls:    lastStaticCalls,
		DynamicToolCalls:   lastDynamicCalls,
		ToolResults:        lastToolResults,
		StaticToolResults:  lastStaticResults,
		DynamicToolResults: lastDynamicResults,
		FinishReason:       result.FinishReason,
		RawFinishReason:    finishRawReason,
		Usage:              finishUsage,
		Steps:              result.Steps,
		TotalUsage:         result.Usage,
		Warnings:           result.Warnings,
		StoppedBy:          result.StoppedBy,
		Sources:            lastSources,
		Files:              result.Files,
		ProviderMetadata:   result.ProviderMetadata,
		ResponseHeaders:    result.ResponseHeaders,
		// TS onEndEvent.request is the final step's request.
		Request: generateStepRequestOf(types.StepRequest{Body: result.RawRequest, Messages: finalRequestMessages, URL: result.Request.URL}),
		// TS onEndEvent.response is the final step's response, as the step-end
		// event of that step reports it.
		Response: GenerateStepResponse{
			ID:        result.Response.ID,
			Timestamp: result.Response.Timestamp,
			ModelID:   result.Response.ModelID,
			Headers:   result.Response.Headers,
			Messages:  result.Response.Messages,
			Body:      result.RawResponse,
		},
		ExperimentalContext: runtimeContext,
		RuntimeContext:      runtimeContext,
		ToolsContext:        toolsContext,
	}
	// TS generateText's onEnd event has no output: the output is parsed
	// after the end callbacks (below), unlike streamText's.
	finishEvent.SetAggregatesFromSteps(result.Steps, result.ResponseMessages)
	Notify(ctx, finishEvent, onEndEvent)
	endTelemetry.SetEndFromSteps(result.Steps, result.ResponseMessages, string(result.StoppedBy))
	if opts.SensitiveRuntimeContext {
		endTelemetry.HideStepRuntimeContext()
	}
	telemetry.FireOnEnd(ctx, endTelemetry)

	// Parse the typed output of the last step (TS generate-text.ts: after
	// notify([onEnd, telemetry.onEnd]), from lastStep.text/finishReason). The
	// end callbacks therefore see no parsed output, and a parse error reaches
	// telemetry onError (the deferred handler) after the end events, as TS
	// rethrows it from its catch block.
	var outputParseErr error
	op, ok := opts.Output.(outputProcessor)
	if opts.Output == nil {
		// TS `output ?? text()`: without an Output option the output is the
		// final step's text.
		op, ok = &textOutput{}, true
	}
	if ok && len(result.Steps) > 0 && shouldParseFinalOutput(result.FinalStep.FinishReason, result.FinalStep.Text) {
		lastUsage := result.FinalStep.Usage
		// Select the structured output without changing the complete response
		// content, text or messages exposed to callers (TS textForOutput).
		textForOutput := result.FinalStep.Text
		if lastStructuredOutputText != nil {
			if rf, rfErr := op.ResponseFormat(ctx); rfErr == nil && rf != nil && rf.Type == "json" {
				textForOutput = *lastStructuredOutputText
			}
		}
		parsed, parseErr := op.parseCompleteOutput(ctx, ParseCompleteOutputOptions{
			Text:         textForOutput,
			Response:     outputParseResponse(result.FinalStep.Response),
			FinishReason: result.FinalStep.FinishReason,
			Usage:        &lastUsage,
		})
		if parseErr != nil {
			// TS parseCompleteOutput rejects with its own error (e.g.
			// NoObjectGeneratedError), which generateText rethrows unchanged.
			outputParseErr = parseErr
		} else {
			result.Output = parsed
		}
	}

	if outputParseErr != nil {
		return nil, outputParseErr
	}

	// Apply retention settings (v6.0.60)
	// Exclude request/response bodies based on retention settings
	if opts.Include == nil && opts.ExperimentalInclude == nil && opts.ExperimentalRetention != nil {
		if !opts.ExperimentalRetention.ShouldRetainRequestBody() {
			result.RawRequest = nil
		}
		if !opts.ExperimentalRetention.ShouldRetainResponseBody() {
			result.RawResponse = nil
		}
	}

	return result, nil
}

// preparedInstructionsSet reports whether a PrepareStep result sets
// Instructions (TS prepareStepResult.instructions): it holds a pointer other
// than the given one, or the callback wrote through the given one. The given
// pointer passed back unchanged leaves System to decide (TS
// `instructions ?? system`), so a callback that only sets System overrides
// the step instructions.
func preparedInstructionsSet(prepared, given *string, current string) bool {
	return prepared != nil && (prepared != given || *given != current)
}

// preparedToolChoice is TS prepareToolChoice: the model call gets an unset
// tool choice as auto (the events keep the choice as given).
func preparedToolChoice(choice types.ToolChoice) types.ToolChoice {
	if choice.Type == "" {
		return types.AutoToolChoice()
	}
	return choice
}

// finalStepModel is the provider and model id of the last step (TS
// onEndEvent.model: lastStep.model), or the fallback when there is none.
func finalStepModel(steps []types.StepResult, provider, modelID string) (string, string) {
	if n := len(steps); n > 0 && (steps[n-1].Model.Provider != "" || steps[n-1].Model.ModelID != "") {
		return steps[n-1].Model.Provider, steps[n-1].Model.ModelID
	}
	return provider, modelID
}

// toolCallEventCallbacks groups the per-tool-call structured event callbacks
// and their associated metadata. All fields are optional (nil-safe).
// fallbackStart/fallbackFinish are the deprecated OnToolCallStart/
// OnToolCallFinish; each runs only when onStart/onFinish is nil.
func (c toolCallEventCallbacks) nowOrDefault() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

type toolCallEventCallbacks struct {
	callID string
	// ctxParents are the contexts the call's ctx was derived from, the
	// caller's first (see resolveToolApproval).
	ctxParents          []context.Context
	onStart             func(ctx context.Context, e OnToolCallStartEvent)
	onFinish            func(ctx context.Context, e OnToolCallFinishEvent)
	fallbackStart       func(ctx context.Context, e OnToolCallStartEvent)
	fallbackFinish      func(ctx context.Context, e OnToolCallFinishEvent)
	stepNum             int
	modelProvider       string
	modelID             string
	messages            []types.Message
	experimentalContext interface{}
	runtimeContext      interface{}
	toolsContext        map[string]interface{}
	functionID          string
	metadata            map[string]any
	timeout             *TimeoutConfig
	telemetrySettings   *TelemetrySettings
	experimentalSandbox interface{}
	toolExecutionMs     map[string]int64
	// now is the clock of tool execution times (InternalOptions.toolNow); nil
	// uses time.Now.
	now func() time.Time
	// generateID creates approval IDs (TS generateId, InternalOptions.GenerateID
	// here); nil uses a random ID.
	generateID IDGenerator
	// approvalID, when set, names each approval (InternalOptions.ApprovalID).
	approvalID func(toolCallID string) string
	// executionBlocked resolves approvals but skips local tool execution.
	// Set when the step finished with a finish reason that does not allow
	// automatic tool execution (TS isToolExecutionAllowedFinishReason).
	executionBlocked bool
	// onPreliminary receives the intermediate outputs of streaming
	// (generator-style) tools as preliminary tool results. Nil when the caller
	// does not stream (TS generateText ignores preliminary results).
	onPreliminary func(result types.ToolResult)
	// afterEnd runs after the user and telemetry tool-end notifications of a
	// locally executed call; StreamText streams the live result here (TS
	// execute-tools-from-stream.ts awaits executeToolCall, whose notify
	// covers [onToolExecutionEnd, telemetry.onToolExecutionEnd], before it
	// enqueues the output).
	afterEnd func(ctx context.Context, e OnToolCallFinishEvent)
	// preApprovals holds approval decisions already made while the step's
	// stream was running (StreamText); executeTools reuses them instead of
	// resolving the approval a second time.
	preApprovals map[string]preResolvedApproval
	// startGate, when set, is waited on before the call's start callbacks
	// fire, and startDone is called once they have fired (user start
	// callback, then telemetry tool start). executeToolsLimited chains them
	// so parallel calls fire their start callbacks in call order, as TS
	// executeTools does (each executeToolCall reaches notify after the same
	// number of awaits), while the executions still overlap.
	startGate <-chan struct{}
	startDone func()
	// withoutCallMetadata leaves the call's provider metadata off the
	// results of executed client calls, succeeded or failed (approval
	// placeholders keep it; invalid calls never carry it). WorkflowAgent
	// sets it: TS WorkflowAgent's executeTool builds tool results without
	// providerOptions, while TS core copies toolCall.providerMetadata.
	withoutCallMetadata bool
	// executeMessages, when non-nil, are the messages the tool's Execute
	// and its approval function get, while the start/end events keep
	// messages. WorkflowAgent sets it: TS passes the full iteration messages
	// (prompt plus the step's assistant message) to needsApproval and
	// execute, and getToolCallbackMessages(iterMessages) to the events.
	executeMessages []types.Message
}

// withoutInvalidCallToolMetadata clears the tool metadata of the tool errors
// synthesized for invalid client calls, and their InvalidToolCall marker so
// the tool-error content part gets no title (TS generateText).
func withoutInvalidCallToolMetadata(results []types.ToolResult, calls []types.ToolCall) {
	invalid := map[string]bool{}
	for _, call := range calls {
		if call.Invalid && !call.ProviderExecuted {
			invalid[call.ID] = true
		}
	}
	if len(invalid) == 0 {
		return
	}
	for i := range results {
		if invalid[results[i].ToolCallID] && results[i].Error != nil {
			results[i].ToolMetadata = nil
			results[i].InvalidToolCall = false
		}
	}
}

// toolMessages are the messages a tool's Execute and approval function get.
func (c toolCallEventCallbacks) toolMessages() []types.Message {
	if c.executeMessages != nil {
		return c.executeMessages
	}
	return c.messages
}

// newApprovalID returns an approval ID from the call's ID generator (TS
// generateId()).
func (c toolCallEventCallbacks) newApprovalID(toolCallID string) string {
	if c.approvalID != nil {
		return c.approvalID(toolCallID)
	}
	if c.generateID != nil {
		return c.generateID()
	}
	return newTextID()
}

// isToolExecutionAllowedFinishReason reports whether client tools may be
// executed automatically after a step with this finish reason. Tool calls
// from truncated, filtered, errored or otherwise unexpected responses are
// never executed. Mirrors TS isToolExecutionAllowedFinishReason.
func isToolExecutionAllowedFinishReason(reason types.FinishReason) bool {
	return reason == types.FinishReasonStop || reason == types.FinishReasonToolCalls
}

type toolResultModelOutputError struct {
	err error
}

// toolCallFailureError is an error TS throws out of the tool-call handling,
// failing the whole call instead of becoming a tool-error result: a tool
// approval that cannot be resolved (for example an approval function whose
// tool context fails its schema) or a tool context that fails its schema
// before execution (TS resolveToolApproval and validateToolContext run
// outside executeToolCall's try). Ordinary tool execution errors still
// become tool errors.
type toolCallFailureError struct {
	err error
	// toolContext marks a tool context that failed its schema. In StreamText
	// TS's executeToolsFromStream catches that throw and enqueues an `error`
	// part, so onError sees it (an approval failure stays a thrown error).
	toolContext bool
}

func (e *toolCallFailureError) Error() string { return e.err.Error() }
func (e *toolCallFailureError) Unwrap() error { return e.err }

// unwrapToolCallFailure returns the error a toolCallFailureError carries, or
// nil when err is not one.
func unwrapToolCallFailure(err error) error {
	var failure *toolCallFailureError
	if errwalk.AsTarget(err, &failure) {
		return failure.err
	}
	return nil
}

// notifyToolCallsAndResolveApprovals runs, for every valid call with a known
// tool and in call order, the tool's OnInputStart and OnInputAvailable and
// then (when resolveApprovals is set) the call's approval, as TS
// generateText does in its tool-call notification loop: an error in either
// fails the call before any tool executes. Approval ids are generated in call
// order, only for calls whose approval applies.
func notifyToolCallsAndResolveApprovals(ctx context.Context, calls []types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}, toolApproval interface{}, resolveApprovals bool, newID func(toolCallID string) string, parents ...context.Context) (map[string]preResolvedApproval, error) {
	if toolsCtx == nil {
		toolsCtx = map[string]interface{}{}
	}
	out := map[string]preResolvedApproval{}
	for _, call := range calls {
		if call.Invalid {
			continue
		}
		tool := findToolForCall(call, tools)
		if tool == nil {
			continue
		}
		if err := invokeToolInputCallbacksFor(ctx, call, tool, messages, toolsCtx); err != nil {
			return nil, err
		}
		if !resolveApprovals {
			continue
		}
		approval, err := resolveToolApproval(ctx, call, tools, messages, runtimeCtx, toolsCtx, toolApproval, parents...)
		if err != nil {
			return nil, err
		}
		pre := preResolvedApproval{approval: approval}
		switch approval.Status {
		case types.ToolApprovalStatusUserApproval, types.ToolApprovalStatusApproved, types.ToolApprovalStatusDenied:
			pre.id = newID(call.ID)
		}
		out[call.ID] = pre
	}
	return out, nil
}

func (e *toolResultModelOutputError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *toolResultModelOutputError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// invalidClientToolCalls returns the invalid, locally handled calls of a step:
// the calls TS answers with a tool-error output even when no tools exist.
func invalidClientToolCalls(calls []types.ToolCall) []types.ToolCall {
	var out []types.ToolCall
	for _, call := range calls {
		if call.Invalid && !call.ProviderExecuted {
			out = append(out, call)
		}
	}
	return out
}

// invalidToolErrorsFirst moves the tool errors of invalid client calls ahead
// of the other results, each group keeping call order: TS generateText puts
// them into clientToolOutputs before it executes the valid calls ("insert
// error tool outputs for invalid tool calls", generate-text.ts 1486-1528),
// so a step's content lists them first.
func invalidToolErrorsFirst(results []types.ToolResult, calls []types.ToolCall) []types.ToolResult {
	invalidCalls := map[string]bool{}
	for _, call := range calls {
		if call.Invalid && !call.ProviderExecuted {
			invalidCalls[call.ID] = true
		}
	}
	if len(invalidCalls) == 0 {
		return results
	}
	var invalid, rest []types.ToolResult
	for _, r := range results {
		if invalidCalls[r.ToolCallID] && r.Error != nil {
			invalid = append(invalid, r)
		} else {
			rest = append(rest, r)
		}
	}
	if len(invalid) == 0 || len(rest) == 0 {
		return results
	}
	return append(invalid, rest...)
}

// hasUnresolvedLocalToolCalls reports whether a locally executed tool call
// of the step has neither a result nor an approval outcome.
func hasUnresolvedLocalToolCalls(calls []types.ToolCall, toolsByName map[string]*types.Tool, results []types.ToolResult) bool {
	resolved := make(map[string]bool, len(results))
	for _, result := range results {
		resolved[result.ToolCallID] = true
	}
	for _, call := range calls {
		if !aibridge.IsClientToolCall(call, toolsByName[call.ToolName]) {
			continue
		}
		if !resolved[call.ID] {
			return true
		}
	}
	return false
}

// responseMessagesWithInitial returns the initial response messages (tool
// results from resumed approvals) followed by the step response messages.
func responseMessagesWithInitial(initial []types.Message, steps []types.StepResult) []types.Message {
	messages := append([]types.Message(nil), initial...)
	return append(messages, responseMessagesFromSteps(steps)...)
}

func responseMessagesFromSteps(steps []types.StepResult) []types.Message {
	var messages []types.Message
	for _, step := range steps {
		messages = append(messages, step.Response.Messages...)
	}
	return messages
}

// applyPreparedTools applies the tool-related overrides a PrepareStep callback
// returned. TS PrepareStepResult.activeTools restricts the step to those
// tools (filterActiveTools on the full tool set); Go's additional Tools
// override, when set, replaces the base the filter runs on.
func applyPreparedTools(callTools, current []types.Tool, currentActive []string, prepared PrepareStepOptions) ([]types.Tool, []string) {
	tools := current
	if prepared.Tools != nil {
		tools = prepared.Tools
	}
	if prepared.ActiveTools == nil {
		return tools, currentActive
	}
	base := callTools
	if prepared.Tools != nil {
		base = prepared.Tools
	}
	return FilterActiveTools(base, prepared.ActiveTools), prepared.ActiveTools
}

// RefineToolCalls applies the per-tool input refiners to the valid calls.
// Mirroring TS parseToolCall, where the refiner runs inside the parse try
// block, a refiner that fails does not abort the generation: the call becomes
// an invalid dynamic call carrying the error (which is then reported back to
// the model like any other invalid tool call). Only a cancelled ctx is
// returned as an error.
func RefineToolCalls(ctx context.Context, calls []types.ToolCall, tools []types.Tool, refiners map[string]ToolInputRefiner, runtimeContext interface{}, toolsContext map[string]interface{}) ([]types.ToolCall, error) {
	if len(calls) == 0 || len(refiners) == 0 {
		return calls, nil
	}
	toolsByName := make(map[string]*types.Tool, len(tools))
	for i := range tools {
		toolsByName[tools[i].Name] = &tools[i]
	}
	refined := append([]types.ToolCall(nil), calls...)
	for i := range refined {
		if refined[i].Invalid {
			continue
		}
		refiner := refiners[refined[i].ToolName]
		if refiner == nil {
			continue
		}
		input, err := refiner(ctx, ToolInputRefinementOptions{
			ToolCall:       refined[i],
			Tool:           toolsByName[refined[i].ToolName],
			RuntimeContext: runtimeContext,
			ToolsContext:   toolsContext,
		})
		if err != nil {
			// TS parse-tool-call catch: abortSignal?.throwIfAborted() throws
			// signal.reason (context.Cause).
			if ctxErr := context.Cause(ctx); ctxErr != nil {
				return nil, ctxErr
			}
			refined[i].Dynamic = true
			refined[i].Invalid = true
			refined[i].Error = err
			continue
		}
		if input != nil {
			refined[i].Arguments = input
		}
	}
	return refined, nil
}

// executeTools executes a list of tool calls
// Updated in v6.0 to pass ToolExecutionOptions with ToolCallID and UserContext
// Updated in v6.0.57 to handle provider-executed (deferrable) tools
// Updated in v6.1 to fire structured OnToolCallStart/Finish events.
func executeTools(ctx context.Context, toolCalls []types.ToolCall, availableTools []types.Tool, runtimeContext interface{}, toolsContext map[string]interface{}, toolApproval interface{}, usage *types.Usage, callbacks toolCallEventCallbacks) ([]types.ToolResult, error) {
	results := make([]types.ToolResult, len(toolCalls))
	if toolsContext == nil {
		toolsContext = map[string]interface{}{}
	}

	for i, call := range toolCalls {
		// Invalid tool calls are never executed. Client calls get a
		// synthesized tool error; invalid provider-executed calls do not
		// (TS 7bd6bdd).
		if call.Invalid {
			if !call.ProviderExecuted {
				results[i] = invalidToolCallResult(call)
			}
			continue
		}

		// Find the tool
		var tool *types.Tool
		for j := range availableTools {
			if availableTools[j].Name == call.ToolName {
				tool = &availableTools[j]
				break
			}
		}

		if tool == nil && call.ProviderExecuted {
			// A provider-executed (dynamic) call of a tool not in the set,
			// e.g. an OpenAI mcp.* or Anthropic MCP connector call, is the
			// provider's: TS runs only the client calls (generate-text.ts
			// clientToolCalls = !providerExecuted) and a non-executable call
			// has no output (execute-tool-call.ts), so it gets no "tool not
			// found" error and no role:tool message.
			continue
		}

		if tool == nil {
			toolErr := fmt.Errorf("tool not found: %s", call.ToolName)
			// No Title: TS builds a client tool's tool-result and tool-error without it.
			results[i] = types.ToolResult{
				ToolCallID:       call.ID,
				ToolName:         call.ToolName,
				Input:            call.Arguments,
				Error:            toolErr,
				ProviderExecuted: false,
				ToolMetadata:     call.ToolMetadata,
			}
			continue
		}

		// Check if this is a provider-executed tool.
		// ProviderExecuted is set to true on types.Tool by each provider tool constructor
		// (e.g., web_search_20260209, web_fetch_20260209, code_execution, tool_search_bm25).
		// A call the provider marks as executed is never run locally, even
		// when a local tool has its name (TS: client tool calls are the calls
		// without providerExecuted).
		providerExecuted := !aibridge.IsClientToolCall(call, tool)

		providerMetadata := mergeProviderMetadataMaps(call.ProviderMetadata, tool.ProviderMetadata)
		var approval types.ToolApprovalResult
		var approvalErr error
		approvalID := ""
		if pre, ok := callbacks.preApprovals[call.ID]; ok {
			approval, approvalErr, approvalID = pre.approval, pre.err, pre.id
		} else {
			approval, approvalErr = resolveToolApproval(ctx, call, availableTools, callbacks.toolMessages(), runtimeContext, toolsContext, toolApproval, callbacks.ctxParents...)
			if approval.Status == types.ToolApprovalStatusUserApproval ||
				approval.Status == types.ToolApprovalStatusApproved ||
				approval.Status == types.ToolApprovalStatusDenied {
				approvalID = callbacks.newApprovalID(call.ID)
			}
		}
		if approvalErr != nil {
			// TS resolveToolApproval throws: the call fails, no tool-error
			// result is sent to the model.
			return nil, &toolCallFailureError{err: approvalErr}
		}
		switch approval.Status {
		case types.ToolApprovalStatusDenied:
			// Leave the reason unset (rather than synthesizing a default
			// here) so each provider converter applies its own default
			// denial text (TS leaves `reason` undefined; see audit row
			// 58a2ad7 / G6).
			reason := approval.Reason
			reasonText := ""
			if reason != nil {
				reasonText = *reason
			}
			results[i] = types.ToolResult{
				ToolCallID:       call.ID,
				ToolName:         call.ToolName,
				Title:            call.Title,
				Input:            call.Arguments,
				Result:           types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: reasonText, ReasonSet: reason != nil && reasonText == ""},
				ApprovalStatus:   types.ToolApprovalStatusDenied,
				ApprovalID:       approvalID,
				ApprovalReason:   reason,
				ProviderExecuted: providerExecuted,
				// TS approval parts carry toolCall.providerExecuted.
				ProviderExecutedSet: call.ProviderExecutedSet,
				ProviderMetadata:    providerMetadata,
				ToolMetadata:        call.ToolMetadata,
			}
			continue
		case types.ToolApprovalStatusUserApproval:
			results[i] = types.ToolResult{
				ToolCallID:          call.ID,
				ToolName:            call.ToolName,
				Title:               call.Title,
				Input:               call.Arguments,
				Result:              map[string]interface{}{"type": "tool-approval-request", "approvalId": approvalID, "toolCall": call},
				ApprovalStatus:      types.ToolApprovalStatusUserApproval,
				ApprovalReason:      approval.Reason,
				ApprovalID:          approvalID,
				ProviderExecuted:    providerExecuted,
				ProviderExecutedSet: call.ProviderExecutedSet,
				ProviderMetadata:    providerMetadata,
				ToolMetadata:        call.ToolMetadata,
			}
			continue
		}
		if providerExecuted {
			// Provider-executed tool: result will come from provider in next response
			// We don't execute locally, just mark as pending
			results[i] = types.ToolResult{
				ToolCallID:          call.ID,
				ToolName:            call.ToolName,
				Title:               call.Title,
				Input:               call.Arguments,
				Result:              nil,
				Error:               nil,
				ApprovalStatus:      approval.Status,
				ApprovalID:          approvalID,
				ApprovalReason:      approval.Reason,
				ProviderExecuted:    true,
				ProviderExecutedSet: true,
				ProviderMetadata:    providerMetadata,
				ToolMetadata:        call.ToolMetadata,
			}
		} else {
			if callbacks.executionBlocked || tool.Execute == nil {
				// Leave the slot empty; it is removed before returning.
				// Tools without Execute are client-side tools that are
				// never executed automatically.
				continue
			}
			approvalStatus := approval.Status
			approvalReason := approval.Reason
			resultMetadata := providerMetadata
			if callbacks.withoutCallMetadata {
				resultMetadata = nil
			}

			toolContext, err := validateToolContextFor(tool, call.ToolName, toolsContext[call.ToolName])
			if err != nil {
				// TS executeToolCall validates the tool context outside its
				// try: a failure fails the call instead of becoming a tool
				// error.
				return nil, &toolCallFailureError{err: err, toolContext: true}
			}

			// Emit OnToolCallStartEvent before execution.
			startEvent := OnToolCallStartEvent{
				CallID:              callbacks.callID,
				ToolCallID:          call.ID,
				ToolName:            call.ToolName,
				ToolCall:            call,
				ToolContext:         toolContext,
				Args:                call.Arguments,
				StepNumber:          callbacks.stepNum,
				ModelProvider:       callbacks.modelProvider,
				ModelID:             callbacks.modelID,
				Messages:            callbacks.messages,
				ExperimentalContext: callbacks.experimentalContext,
				RuntimeContext:      callbacks.runtimeContext,
				ToolsContext:        callbacks.toolsContext,
			}
			// TS `onToolExecutionStart ?? experimental_onToolCallStart`: the
			// deprecated callback runs only when the new one is unset.
			onToolStart := callbacks.onStart
			if onToolStart == nil {
				onToolStart = callbacks.fallbackStart
			}
			waitToolStartGate(ctx, callbacks.startGate)
			Notify(ctx, startEvent, onToolStart)

			// Fire telemetry OnToolCallStart — integrations may inject a child span.
			toolCtx := telemetry.FireOnToolCallStart(ctx, telemetry.TelemetryToolCallStartEvent{
				Settings:    callbacks.telemetrySettings,
				CallID:      callbacks.callID,
				ToolCallID:  call.ID,
				ToolName:    call.ToolName,
				Args:        call.Arguments,
				ArgsText:    call.RawArguments,
				ToolContext: telemetryToolContext(callbacks.telemetrySettings, call.ToolName, toolContext),
			})
			if callbacks.startDone != nil {
				callbacks.startDone()
			}

			// Locally-executed tool: execute now, wrapped by telemetry integrations
			// so they can create nested spans.
			execOptions := types.ToolExecutionOptions{
				ToolCallID:          call.ID,
				UserContext:         runtimeContext,
				RuntimeContext:      runtimeContext,
				ToolContext:         toolContext,
				Usage:               usage,
				Metadata:            make(map[string]interface{}),
				ToolMetadata:        call.ToolMetadata,
				Messages:            callbacks.toolMessages(),
				ExperimentalSandbox: callbacks.experimentalSandbox,
			}
			if callbacks.onPreliminary != nil {
				execOptions.OnPreliminaryResult = func(output interface{}) {
					callbacks.onPreliminary(types.ToolResult{
						ToolCallID:       call.ID,
						ToolName:         call.ToolName,
						Title:            call.Title,
						Input:            call.Arguments,
						Result:           output,
						Preliminary:      true,
						ProviderMetadata: resultMetadata,
						ToolMetadata:     call.ToolMetadata,
						Dynamic:          call.Dynamic,
					})
				}
			}

			// Apply per-tool timeout if configured.
			execCtx := toolCtx
			execCancel := func() {}
			if toolTimeout := callbacks.timeout.GetToolTimeout(call.ToolName); toolTimeout != nil {
				// TS mergeAbortSignals(abortSignal, toolMs): the tool's
				// signal aborts with AbortSignal.timeout's TimeoutError.
				execCtx, execCancel = context.WithTimeoutCause(toolCtx, *toolTimeout, NewToolTimeoutError(*toolTimeout, context.DeadlineExceeded))
			}

			// TS executeToolCall takes the start and end times inside the
			// execute closure it hands to executeToolInTelemetryContext, so
			// the duration is the tool's own and leaves out the wrappers'
			// overhead before and after it.
			var toolStarted, toolEnded time.Time
			toolResult, toolErr := telemetry.FireExecuteToolWithSettings(
				telemetry.ContextWithToolCall(execCtx, telemetry.ToolCall{CallID: callbacks.callID, ToolCallID: call.ID}),
				callbacks.telemetrySettings,
				call.ToolName,
				call.Arguments,
				func(execCtx context.Context, args map[string]interface{}) (interface{}, error) {
					toolStarted = callbacks.nowOrDefault()
					defer func() { toolEnded = callbacks.nowOrDefault() }()
					return tool.Execute(execCtx, args, execOptions)
				},
			)
			var durationMs int64
			if !toolStarted.IsZero() {
				durationMs = toolEnded.Sub(toolStarted).Milliseconds()
			}
			if callbacks.toolExecutionMs != nil {
				callbacks.toolExecutionMs[call.ID] = durationMs
			}
			// Only the per-tool timeout's own deadline elapsing counts as a
			// tool timeout. execCtx is a child of toolCtx/ctx: if the outer
			// context is independently cancelled while the tool is still
			// running, execCtx.Err() becomes context.Canceled (inherited
			// from the parent), not context.DeadlineExceeded -- checking
			// execCtx.Err() != nil would wrongly relabel that upstream
			// cancellation as TimeoutReasonTool instead of surfacing the
			// tool's actual error/cancellation.
			timedOut := errors.Is(execCtx.Err(), context.DeadlineExceeded)
			execCancel() // release timeout resources immediately after execution
			// TS execute-tool-call.ts only aborts the tool's signal at its
			// deadline: a tool that still returns a result has that result,
			// and only a failing tool's error is reported as the timeout.
			// With its duration the error reads as TS's abort reason ("The
			// operation was aborted due to timeout").
			if callbacks.timeout != nil && timedOut && toolErr != nil {
				if toolTimeout := callbacks.timeout.GetToolTimeout(call.ToolName); toolTimeout != nil {
					toolErr = NewToolTimeoutError(*toolTimeout, toolErr)
				}
			}
			// No Title: TS builds a client tool's tool-result and tool-error without it.
			results[i] = types.ToolResult{
				ToolCallID:       call.ID,
				ToolName:         call.ToolName,
				Input:            call.Arguments,
				Result:           toolResult,
				Error:            toolErr,
				ApprovalStatus:   approvalStatus,
				ApprovalID:       approvalID,
				ApprovalReason:   approvalReason,
				ProviderExecuted: false,
				// Only the automatic approval response reads the call's
				// explicit false; the local output has no providerExecuted.
				ProviderExecutedSet: call.ProviderExecutedSet && approvalStatus == types.ToolApprovalStatusApproved,
				ProviderMetadata:    resultMetadata,
				ToolMetadata:        call.ToolMetadata,
			}
			// notifyToolEnd emits OnToolCallFinishEvent (whether the execution
			// succeeded or failed) and then the telemetry OnToolExecutionEnd:
			// TS notify([onToolExecutionEnd, telemetry.onToolExecutionEnd])
			// starts the user callback first.
			notifyToolEnd := func(output types.ToolResult) {
				finishEvent := OnToolCallFinishEvent{
					CallID:              callbacks.callID,
					ToolCallID:          call.ID,
					ToolName:            call.ToolName,
					ToolCall:            call,
					ToolContext:         toolContext,
					ToolOutput:          output,
					ToolExecutionMs:     durationMs,
					Args:                call.Arguments,
					Result:              toolResult,
					Error:               toolErr,
					DurationMs:          durationMs,
					StepNumber:          callbacks.stepNum,
					ModelProvider:       callbacks.modelProvider,
					ModelID:             callbacks.modelID,
					Messages:            callbacks.messages,
					ExperimentalContext: callbacks.experimentalContext,
					RuntimeContext:      callbacks.runtimeContext,
					ToolsContext:        callbacks.toolsContext,
				}
				// TS `onToolExecutionEnd ?? experimental_onToolCallFinish`.
				onToolEnd := callbacks.onFinish
				if onToolEnd == nil {
					onToolEnd = callbacks.fallbackFinish
				}
				Notify(ctx, finishEvent, onToolEnd)
				telemetry.FireOnToolCallFinish(toolCtx, telemetry.TelemetryToolCallFinishEvent{
					Settings:    callbacks.telemetrySettings,
					CallID:      callbacks.callID,
					ToolCallID:  call.ID,
					ToolName:    call.ToolName,
					Args:        call.Arguments,
					Result:      toolResult,
					Error:       toolErr,
					DurationMs:  durationMs,
					ToolContext: telemetryToolContext(callbacks.telemetrySettings, call.ToolName, toolContext),
				})
				if callbacks.afterEnd != nil {
					callbacks.afterEnd(ctx, finishEvent)
				}
			}
			if toolErr == nil && tool.ToModelOutput != nil {
				converted, convertErr := tool.ToModelOutput(ctx, types.ToModelOutputOptions{
					ToolCallID: call.ID,
					Input:      call.Arguments,
					Output:     toolResult,
					// Result is a deprecated alias of Output, kept for
					// ToModelOutput implementations still reading it.
					Result: toolResult, //nolint:staticcheck
					ToolCall: &types.ToolCall{
						ID:                  call.ID,
						ToolName:            call.ToolName,
						Title:               call.Title,
						Arguments:           call.Arguments,
						ProviderExecuted:    call.ProviderExecuted,
						ProviderExecutedSet: call.ProviderExecutedSet,
						ProviderMetadata:    call.ProviderMetadata,
						ToolMetadata:        call.ToolMetadata,
						Dynamic:             call.Dynamic,
					},
					Usage: usage,
				})
				if convertErr != nil {
					// TS converts the output (createToolModelOutput) only after
					// executeToolCall has notified onToolExecutionEnd, so the
					// execution's end events still fire before the call fails.
					notifyToolEnd(results[i])
					return results, &toolResultModelOutputError{err: convertErr}
				}
				results[i].ModelOutput = converted
			}
			notifyToolEnd(results[i])
		}
	}

	executed := results[:0]
	for _, result := range results {
		if result.ToolCallID == "" && result.ToolName == "" {
			continue
		}
		executed = append(executed, result)
	}
	return executed, nil
}

// outputParseResponse is the final step's response metadata handed to
// parseCompleteOutput (TS generate-text.ts passes response: step.response),
// so a NoObjectGeneratedError carries the response id, timestamp, model id,
// headers and body.
func outputParseResponse(r types.StepResponse) *types.ResponseMetadata {
	return &types.ResponseMetadata{ID: r.ID, Timestamp: r.Timestamp, ModelID: r.ModelID, Headers: r.Headers, Body: r.Body}
}

// validateToolResults validates tool results, especially for provider-executed tools
// Returns error if validation fails
// Note: This validation is primarily for debugging purposes. Provider-executed tools
// that are pending (Result=nil, Error=nil) are allowed - they will be resolved in
// subsequent provider responses.
func validateToolResults(results []types.ToolResult) error {
	// For now, we don't fail on missing provider-executed tool results
	// because they may be resolved in subsequent calls.
	// This validation could be enhanced to track pending tools across multiple steps.

	// We could validate that local tools always have a result or error,
	// but that's already enforced by the executeTools function.

	return nil
}

// wrapToolExecutionError wraps a tool execution error with additional context
func wrapToolExecutionError(toolCallID, toolName string, err error, providerExecuted bool) error {
	if err == nil {
		return nil
	}

	return &types.ToolExecutionError{
		ToolCallID:       toolCallID,
		ToolName:         toolName,
		Err:              err,
		ProviderExecuted: providerExecuted,
	}
}

// telemetryCallbackInfo extracts the function ID and metadata from telemetry
// settings for use in structured callback events. Returns empty values when
// telemetry is nil.
func telemetryCallbackInfo(t *TelemetrySettings) (functionID string, metadata map[string]any) {
	if t == nil {
		return "", nil
	}
	functionID = t.FunctionID
	return functionID, metadata
}

// telemetryToolResultsOf returns the tool results of every step (TS
// onEndEvent.toolResults).
func telemetryToolResultsOf(steps []types.StepResult) []types.ToolResult {
	var out []types.ToolResult
	for _, step := range steps {
		out = append(out, step.ToolResults...)
	}
	return out
}

// telemetryFinalReasoningOf returns the reasoning parts of the final step (TS
// finalStep.reasoning).
func telemetryFinalReasoningOf(steps []types.StepResult) []types.ReasoningContent {
	if len(steps) == 0 {
		return nil
	}
	return steps[len(steps)-1].Reasoning
}

// telemetryFinalReasoningFilesOf returns the reasoning file parts of the
// final step.
func telemetryFinalReasoningFilesOf(steps []types.StepResult) []types.ReasoningFileContent {
	if len(steps) == 0 {
		return nil
	}
	return reasoningFilesOf(steps[len(steps)-1].Content)
}

func telemetryUsageFromUsage(usage types.Usage) telemetry.TelemetryUsage {
	out := telemetry.TelemetryUsage{
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		TotalTokens:  usage.TotalTokens,
	}
	if usage.InputDetails != nil {
		out.NoCacheInputTokens = usage.InputDetails.NoCacheTokens
		out.CacheReadInputTokens = usage.InputDetails.CacheReadTokens
		out.CacheCreationInputTokens = usage.InputDetails.CacheWriteTokens
	}
	if usage.OutputDetails != nil {
		out.OutputTextTokens = usage.OutputDetails.TextTokens
		out.ReasoningTokens = usage.OutputDetails.ReasoningTokens
	}
	return out
}

// buildPrompt builds a unified Prompt from various input formats
func buildPrompt(promptText string, messages []types.Message, system string) types.Prompt {
	if len(messages) > 0 {
		return types.Prompt{
			Messages: messages,
			System:   system,
		}
	}

	if promptText != "" {
		return types.Prompt{
			Messages: []types.Message{
				{
					Role: types.RoleUser,
					Content: []types.ContentPart{
						types.TextContent{Text: promptText},
					},
				},
			},
			System: system,
		}
	}

	return types.Prompt{}
}

// buildReasoningText concatenates the text from reasoning content parts.
func buildReasoningText(parts []types.ReasoningContent) string {
	var sb strings.Builder
	for _, p := range parts {
		if p.Text != "" {
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

// filterStaticToolCalls returns tool calls where Dynamic is false.
func filterStaticToolCalls(calls []types.ToolCall) []types.ToolCall {
	var out []types.ToolCall
	for _, c := range calls {
		if !c.Dynamic {
			out = append(out, c)
		}
	}
	return out
}

// filterDynamicToolCalls returns tool calls where Dynamic is true.
func filterDynamicToolCalls(calls []types.ToolCall) []types.ToolCall {
	var out []types.ToolCall
	for _, c := range calls {
		if c.Dynamic {
			out = append(out, c)
		}
	}
	return out
}

// successfulToolResults returns the results that are TS tool-result parts:
// it drops failed calls (Error set, or a provider IsError result), which TS
// reports only as tool-error content. The input is returned as is when
// nothing fails.
func successfulToolResults(results []types.ToolResult) []types.ToolResult {
	failed := func(tr types.ToolResult) bool { return tr.Error != nil || isTrue(tr.IsError) }
	n := 0
	for _, tr := range results {
		if failed(tr) {
			n++
		}
	}
	if n == 0 {
		return results
	}
	out := make([]types.ToolResult, 0, len(results)-n)
	for _, tr := range results {
		if !failed(tr) {
			out = append(out, tr)
		}
	}
	return out
}

// filterStaticToolResults returns tool results where Dynamic is false.
func filterStaticToolResults(results []types.ToolResult) []types.ToolResult {
	var out []types.ToolResult
	for _, r := range results {
		if !r.Dynamic {
			out = append(out, r)
		}
	}
	return out
}

// filterDynamicToolResults returns tool results where Dynamic is true.
func filterDynamicToolResults(results []types.ToolResult) []types.ToolResult {
	var out []types.ToolResult
	for _, r := range results {
		if r.Dynamic {
			out = append(out, r)
		}
	}
	return out
}

// modelToolResultIDs returns the call IDs answered by the tool-result and
// tool-error parts (value or pointer) of a model response.
func modelToolResultIDs(content []types.ContentPart) map[string]bool {
	ids := map[string]bool{}
	for _, part := range content {
		switch p := part.(type) {
		case types.ToolResultContent:
			ids[p.ToolCallID] = true
		case *types.ToolResultContent:
			if p != nil {
				ids[p.ToolCallID] = true
			}
		case types.ToolErrorContent:
			ids[p.ToolCallID] = true
		case *types.ToolErrorContent:
			if p != nil {
				ids[p.ToolCallID] = true
			}
		}
	}
	return ids
}

// promptDeprecationWarnings returns the batches TS
// convertToLanguageModelPrompt passes to logWarnings for messages: one per
// message with deprecated parts (a user message's "image" parts, legacy
// tool-result content types; promptutils.DeprecatedContentWarnings).
func promptDeprecationWarnings(messages []types.Message) [][]types.Warning {
	var batches [][]types.Warning
	for _, message := range messages {
		if warnings := promptutils.DeprecatedContentWarnings(message); len(warnings) > 0 {
			batches = append(batches, warnings)
		}
	}
	return batches
}

// stepPromptDeprecations finds the deprecated parts of each step's messages
// (TS convertToLanguageModelPrompt runs on every step's messages). The initial
// prompt is normalized before the loop, which rewrites its deprecated parts,
// so their warnings are recorded by message (the normalized content's backing
// array, which the step messages share); messages added later (PrepareStep,
// steering) still hold their deprecated parts and are checked directly.
type stepPromptDeprecations struct {
	initial map[*types.ContentPart][]types.Warning
}

func newStepPromptDeprecations(raw, normalized []types.Message) stepPromptDeprecations {
	var d stepPromptDeprecations
	for i, message := range raw {
		if i >= len(normalized) || len(normalized[i].Content) == 0 {
			continue
		}
		if warnings := promptutils.DeprecatedContentWarnings(message); len(warnings) > 0 {
			if d.initial == nil {
				d.initial = map[*types.ContentPart][]types.Warning{}
			}
			d.initial[&normalized[i].Content[0]] = warnings
		}
	}
	return d
}

// adopt gives the messages cloned from stepMessages (the copy PrepareStep
// receives and may return) the warnings of the originals, which are found by the
// identity of the message's content array.
func (d stepPromptDeprecations) adopt(from, to []types.Message) {
	if d.initial == nil {
		return
	}
	for i := range from {
		if i >= len(to) || len(from[i].Content) == 0 || len(to[i].Content) == 0 {
			continue
		}
		if warnings, ok := d.initial[&from[i].Content[0]]; ok {
			d.initial[&to[i].Content[0]] = warnings
		}
	}
}

// forStep returns the warning batches of messages, one per message with
// deprecated parts, in message order.
func (d stepPromptDeprecations) forStep(messages []types.Message) [][]types.Warning {
	var batches [][]types.Warning
	for i := range messages {
		warnings := promptutils.DeprecatedContentWarnings(messages[i])
		if len(warnings) == 0 && d.initial != nil && len(messages[i].Content) > 0 {
			warnings = d.initial[&messages[i].Content[0]]
		}
		if len(warnings) > 0 {
			batches = append(batches, warnings)
		}
	}
	return batches
}

// logPromptDeprecations logs each batch like TS logWarnings({ warnings }):
// without provider or model, so the default logger writes each
// deprecation code once per process.
func logPromptDeprecations(batches [][]types.Warning) {
	for _, warnings := range batches {
		LogWarnings(LogWarningsOptions{Warnings: warnings})
	}
}

// streamRequestURL returns the request URL a provider stream reports through
// the optional RequestURL() capability (TS doStream() {request: {url}},
// 934100cad4), or "" when the stream does not report one. The method set is
// the one provider.StreamRequestURL declares.
func streamRequestURL(stream provider.TextStream) string {
	if s, ok := stream.(provider.StreamRequestURL); ok {
		return s.RequestURL()
	}
	return ""
}

// generateStepRequestOf converts a step's request metadata to the callback
// shape (the step-end and end events carry the step's request as in TS).
func generateStepRequestOf(r types.StepRequest) GenerateStepRequest {
	return GenerateStepRequest{Body: r.Body, Messages: r.Messages, URL: r.URL}
}

// stepWarningsWithPrompt is a step's warnings: the prompt conversion warnings
// followed by the model call's (TS `[...promptWarnings, ...warnings]`). It
// returns the model warnings as they are when the prompt has none.
func stepWarningsWithPrompt(prompt, model []types.Warning) []types.Warning {
	if len(prompt) == 0 {
		return model
	}
	out := make([]types.Warning, 0, len(prompt)+len(model))
	out = append(out, prompt...)
	return append(out, model...)
}

// cloneStepResultMessages returns step with its response messages copied
// (Response.Messages and the deprecated ResponseMessages), so two holders of the
// same step never share a message.
func cloneStepResultMessages(step types.StepResult) types.StepResult {
	step.ResponseMessages = CloneModelMessages(step.ResponseMessages)
	step.Response.Messages = CloneModelMessages(step.Response.Messages)
	return step
}
