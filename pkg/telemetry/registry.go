package telemetry

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ---------------------------------------------------------------------------
// Telemetry event types
// ---------------------------------------------------------------------------

// TelemetryStartEvent is passed to TelemetryIntegration.OnStart.
type TelemetryStartEvent struct {
	// CallID identifies the logical call this root span belongs to. Every
	// telemetry event for the same generateText/streamText/generateObject/
	// streamObject/embed/embedMany/rerank invocation shares this value, so
	// each integration can track its own root/step/tool spans in its own
	// callId-keyed state instead of relying on trace.SpanFromContext(ctx) —
	// which only ever resolves the single "current" span in ctx and breaks
	// when two integrations are registered at once (H5; mirrors TS's
	// per-integration `callStates` map in legacy-open-telemetry.ts /
	// open-telemetry.ts, keyed by event.callId).
	CallID string
	// OperationType is the canonical AI operation name, e.g. "ai.generateText".
	OperationType string
	ModelProvider string
	ModelID       string
	// Settings holds the caller-supplied telemetry configuration.
	// nil means telemetry was not configured for this call.
	Settings *Settings
	// Prompt, System, and Messages are only populated when
	// Settings.ShouldRecordInputs() is true.
	Prompt string
	System string
	// Messages carries the caller-supplied message list (generateText/
	// streamText/generateObject/streamObject), used to build
	// gen_ai.input.messages on the root span (fc15550, 12cfe40).
	Messages []types.Message
	// PromptString is the caller's string prompt (TS `prompt: string`) for
	// generateText / streamText when Messages was normalized from it, or nil
	// when the caller gave messages. TS standardizePrompt keeps the string
	// as the user message content ({"role":"user","content":"hi"}), which
	// the legacy root ai.prompt records as is. Only populated when inputs
	// are recorded. Not used by object, embed or rerank operations, which
	// use Prompt.
	PromptString *string
	// InstructionMessages are the call's instructions given as system
	// messages (TS instructions: SystemModelMessage[]), only populated when
	// inputs are recorded. The GenAI integration records one
	// gen_ai.system_instructions part per message; System is used when it
	// is empty.
	InstructionMessages []types.Message
	// ValueCount is populated for batch value operations such as embedMany.
	ValueCount int
	// Dimensions is the requested embedding output dimensions, when set
	// (embed / embedMany).
	Dimensions *int
	// Headers carries caller-supplied request headers, emitted as
	// ai.request.headers.* when OpenTelemetryOptions.Headers is set (18651f6).
	Headers map[string]string
	// Schema, SchemaName, and SchemaDescription are populated for
	// generateObject/streamObject and emitted as ai.schema* when
	// OpenTelemetryOptions.Schema is set (18651f6).
	Schema            map[string]interface{}
	SchemaName        string
	SchemaDescription string
	// RuntimeContext and ToolsContext contain only keys explicitly included by
	// Settings.IncludeRuntimeContext and Settings.IncludeToolsContext.
	RuntimeContext map[string]interface{}
	ToolsContext   map[string]interface{}

	// MaxOutputTokens, Temperature, TopP, TopK, PresencePenalty,
	// FrequencyPenalty, StopSequences, and Seed are call-level generation
	// settings, emitted by LegacyOpenTelemetry as ai.settings.<key> on the
	// root span, mirroring the TS SDK's per-operation "settings" object built
	// before getBaseTelemetryAttributes (otel/src/legacy-open-telemetry.ts
	// onGenerateStart/onObjectOperationStart). StopSequences only applies to
	// generateText/streamText — TS's onObjectOperationStart settings object
	// omits it for generateObject/streamObject.
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	// MaxRetries is emitted as ai.settings.maxRetries. TS includes it in
	// every operation's settings object (generateText, generateObject,
	// embed, embedMany, rerank all set it).
	MaxRetries *int
	// SettingsOutput carries generateObject/streamObject's output mode
	// ("object"/"array"/"enum"/"no-schema" etc.), emitted directly as
	// ai.settings.output. TS sets this outside the settings object
	// (`'ai.settings.output': event.output`), unconditionally rather than as
	// part of getBaseTelemetryAttributes.
	SettingsOutput string
	// Values holds the embedMany input strings, JSON-encoded per element and
	// emitted as ai.values (TS: event.values.map(v => JSON.stringify(v))).
	// For ai.embed (a single value), Prompt already carries the raw input
	// and LegacyOpenTelemetry JSON-encodes it into ai.value instead.
	Values []string
	// Documents holds the rerank input (typically []string or
	// []map[string]interface{}), JSON-encoded per element and emitted as
	// ai.documents (TS: event.documents.map(d => JSON.stringify(d))).
	Documents interface{}

	// Text is the speech input text for "ai.generateSpeech". Emitted as
	// ai.request.text (input-gated) and, for the GenAI integration, folded
	// into a synthetic gen_ai.input.messages user message, mirroring TS
	// onAudioOperationStart's `text` field (open-telemetry.ts /
	// legacy-open-telemetry.ts).
	Text string
	// AudioByteLength is the input audio size in bytes for "ai.transcribe",
	// emitted as ai.request.audio.size (input-gated).
	AudioByteLength *int64
	// AudioMediaType is the input audio media type for "ai.transcribe",
	// emitted as ai.request.audio.mediaType (LegacyOpenTelemetry) /
	// ai.request.audio.media_type (OpenTelemetry), input-gated.
	AudioMediaType string

	// Voice, OutputFormat, Instructions, Speed and Language are the speech
	// request settings for "ai.generateSpeech" ("" / nil when not given),
	// mirroring TS GenerateSpeechStartEvent voice / outputFormat /
	// instructions / speed / language (speech-events.ts). The detected
	// transcription language is TelemetryFinishEvent.Language.
	Voice        string
	OutputFormat string
	Instructions string
	Speed        *float64
	Language     string
	// ProviderOptions are the caller's provider-specific options for
	// "ai.generateSpeech", "ai.transcribe" and "ai.streamTranscribe" (TS
	// providerOptions on the speech and transcription start events).
	ProviderOptions map[string]interface{}
	// InputAudioFormat is the raw input format for "ai.streamTranscribe"
	// (TS StreamTranscriptionStartEvent.inputAudioFormat), nil otherwise.
	InputAudioFormat *TelemetryAudioFormat
	// TimestampGranularities are the requested shared timing granularities
	// for "ai.transcribe" ("word" / "segment"), nil when not specified (TS
	// TranscriptionStartEvent.timestampGranularities).
	TimestampGranularities []string

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryAudioFormat is a raw audio format (TS SharedV4AudioFormat): the
// encoding, e.g. "audio/pcm", and the sample rate in Hz when applicable.
type TelemetryAudioFormat struct {
	Type string `json:"type"`
	Rate *int   `json:"rate,omitempty"`
}

// TelemetryAudioResponse is the response metadata of a speech or
// transcription model call (TS SpeechModelResponseMetadata /
// TranscriptionModelResponseMetadata).
type TelemetryAudioResponse struct {
	Timestamp time.Time         `json:"timestamp"`
	ModelID   string            `json:"modelId"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      interface{}       `json:"body,omitempty"`
}

// TelemetryTranscriptTiming is one transcript segment or word with its
// timing (TS {text, startSecond, endSecond}).
type TelemetryTranscriptTiming struct {
	Text        string  `json:"text"`
	StartSecond float64 `json:"startSecond"`
	EndSecond   float64 `json:"endSecond"`
}

// TelemetryStepStartEvent is passed to TelemetryIntegration.OnStepStart.
type TelemetryStepStartEvent struct {
	Settings *Settings
	// CallID identifies the logical call this step belongs to (H5). See
	// TelemetryStartEvent.CallID.
	CallID string
	// OperationType is the canonical AI operation name, e.g. "ai.generateText".
	// Used to name the per-step OTel child span.
	OperationType string
	StepNumber    int
	ModelProvider string
	ModelID       string
	// ToolChoice is the effective tool choice for this step, emitted as
	// ai.prompt.toolChoice when OpenTelemetryOptions.ToolChoice is set
	// (152c67c, 18651f6). The zero value (Type == "") means unset.
	ToolChoice     types.ToolChoice
	RuntimeContext map[string]interface{}
	ToolsContext   map[string]interface{}
	// Steps are the results of the previous steps, empty for the first step
	// (TS GenerateTextStepStartEvent.steps). Their runtime and tools
	// contexts hold only the keys the call's Options include
	// (RestrictStepContexts; TS restrictStepResult), whatever the
	// recording flags.
	Steps []types.StepResult
	// PromptMessages carries the exact prompt sent to the provider for this
	// step, emitted as ai.prompt.messages (input-gated, JSON-encoded) by
	// LegacyOpenTelemetry.OnStepStart, mirroring TS's onStepStart
	// (legacy-open-telemetry.ts: `'ai.prompt.messages': {input: () =>
	// stringifyForTelemetry(event.promptMessages)}`). The step's messages
	// stand in for TS's LanguageModelV4Prompt; legacyPromptMessagesJSON
	// writes them in the V4 shape, led by System / InstructionMessages as
	// system messages.
	PromptMessages []types.Message
	// System is the step's system / instructions text, which TS folds into
	// the LanguageModelV4Prompt as the leading system message
	// (convertToLanguageModelPrompt), so ai.prompt.messages starts with it.
	// InstructionMessages are the instructions given as system messages (TS
	// instructions: SystemModelMessage[]), one system message each; System
	// is used when it is empty. Both are only populated when inputs are
	// recorded.
	System              string
	InstructionMessages []types.Message
	// StepTools carries the tool definitions available for this step,
	// emitted as ai.prompt.tools (input-gated, one JSON string per tool)
	// mirroring TS's `'ai.prompt.tools': {input: () =>
	// event.stepTools?.map(tool => JSON.stringify(tool))}`.
	StepTools []types.Tool

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// LanguageModelCallStartEvent is emitted immediately before a provider model call.
type LanguageModelCallStartEvent struct {
	Settings      *Settings
	CallID        string
	ModelProvider string
	ModelID       string
	Prompt        interface{}
	Tools         interface{}

	// System carries the effective system/instructions text for this call,
	// used for gen_ai.system_instructions in the GenAI integration.
	System string
	// InstructionMessages are the step instructions given as system messages
	// (TS instructions: SystemModelMessage[]): the GenAI chat span records one
	// gen_ai.system_instructions part per message, and System is used when it
	// is empty.
	InstructionMessages []types.Message
	// Messages are the step's messages as the caller sees them (TS
	// languageModelCallStartEvent.messages), which the GenAI chat span of a
	// text call formats into gen_ai.input.messages. When nil it formats the
	// messages of Prompt instead.
	Messages []types.Message

	// Request settings, used for gen_ai.request.* in the GenAI integration.
	Temperature      *float64
	MaxOutputTokens  *int
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	// Reasoning is the call's reasoning setting (TS languageModelCallStartEvent
	// reasoning); nil when the call sets none.
	Reasoning *types.ReasoningLevel

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// LanguageModelCallEndEvent is emitted after a provider model call returns and
// before client-side tool execution begins.
type LanguageModelCallEndEvent struct {
	Settings      *Settings
	CallID        string
	ModelProvider string
	ModelID       string
	FinishReason  string
	Usage         TelemetryUsage
	Content       interface{}
	ResponseID    string
	Performance   LanguageModelCallPerformance
	// ProviderMetadata holds provider-specific response metadata, emitted as
	// ai.response.providerMetadata when OpenTelemetryOptions.ProviderMetadata
	// is set (18651f6).
	ProviderMetadata map[string]interface{}
	// RequestURL is the HTTP origin of the endpoint the provider reported for
	// this model call ("https://host[:port]"; never a path or credentials),
	// or "" when unknown. OpenTelemetry records it as server.address and
	// server.port. Mirrors TS `LanguageModelCallEndEvent.request.url`
	// (934100cad4).
	RequestURL string

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// LanguageModelCallPerformance contains timing statistics for provider model work.
type LanguageModelCallPerformance struct {
	ResponseTimeMs                 int64                         `json:"responseTimeMs"`
	EffectiveOutputTokensPerSecond float64                       `json:"effectiveOutputTokensPerSecond"`
	OutputTokensPerSecond          *float64                      `json:"outputTokensPerSecond,omitempty"`
	InputTokensPerSecond           *float64                      `json:"inputTokensPerSecond,omitempty"`
	EffectiveTotalTokensPerSecond  float64                       `json:"effectiveTotalTokensPerSecond"`
	TimeToFirstOutputMs            *int64                        `json:"timeToFirstOutputMs,omitempty"`
	TimeBetweenOutputChunksMs      *types.OutputChunkTimingStats `json:"timeBetweenOutputChunksMs,omitempty"`
}

// EmbeddingModelCallStartEvent is emitted immediately before an embedding model call.
type EmbeddingModelCallStartEvent struct {
	Settings      *Settings
	CallID        string
	EmbedCallID   string
	OperationID   string
	ModelProvider string
	ModelID       string
	Values        []string
	// Dimensions is the requested embedding output dimensions, when set.
	Dimensions *int

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// EmbeddingModelCallEndEvent is emitted after an embedding model call
// attempt concludes — either with a result (Error nil) or with the error
// that attempt failed with (Error non-nil). Firing this on BOTH outcomes
// (not just success) is what lets OnEmbedEnd close every span
// OnEmbedStart ever opened exactly once, immediately, including for a
// retried attempt that ultimately failed (embed_many_batching.go /
// embed.go's withEmbedRetry loop): without this, a failed attempt's nested
// doEmbed span would stay open forever once a later retry succeeds, since
// OnEnd's root-span close never sweeps leftover per-attempt spans (matching
// neither TS's onEmbedOperationEnd, which has the same gap, nor a
// leak-free Go implementation).
type EmbeddingModelCallEndEvent struct {
	Settings      *Settings
	CallID        string
	EmbedCallID   string
	OperationID   string
	ModelProvider string
	ModelID       string
	Values        []string
	Embeddings    [][]float64
	Usage         types.EmbeddingUsage
	// Error is set when this attempt failed (the model call returned an
	// error). OnEmbedEnd records it on the span (matching TS onError's
	// recordErrorOnSpan) instead of setting usage/embeddings attributes.
	Error error

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// RerankingModelCallStartEvent is emitted immediately before a reranking model call.
type RerankingModelCallStartEvent struct {
	Settings      *Settings
	CallID        string
	OperationID   string
	ModelProvider string
	ModelID       string
	Documents     interface{}
	DocumentsType string
	Query         string
	TopN          *int

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// RerankingModelCallEndEvent is emitted after a reranking model call attempt
// concludes — either with a result (Error nil) or with the error that
// attempt failed with (Error non-nil). Firing this on BOTH outcomes (not
// just success) is what lets OnRerankEnd close the single "doRerank" span
// OnRerankStart opens exactly once, immediately, before a retry's
// OnRerankStart call overwrites st.rerankSpan (Go) / state.rerankSpan (TS)
// with the next attempt's span: without this, a failed attempt's span
// becomes unreachable — orphaned by the overwrite, so neither OnRerankEnd
// nor OnError/OnAbort's rerankSpan sweep can ever close it (the same gap
// exists in TS's rerank.ts/open-telemetry.ts: onRerankEnd is only notified
// on success, and state.rerankSpan is unconditionally overwritten by the
// next onRerankStart).
type RerankingModelCallEndEvent struct {
	Settings      *Settings
	CallID        string
	OperationID   string
	ModelProvider string
	ModelID       string
	DocumentsType string
	Ranking       []types.RerankItem
	// Error is set when this attempt failed (the model call returned an
	// error). OnRerankEnd records it on the span (matching TS onError's
	// recordErrorOnSpan) instead of setting ranking attributes.
	Error error

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryToolCallStartEvent is passed to TelemetryIntegration.OnToolExecutionStart.
type TelemetryToolCallStartEvent struct {
	Settings *Settings
	// CallID identifies the logical (generateText/streamText/...) call this
	// tool call belongs to (H5), distinct from ToolCallID which identifies
	// the individual tool invocation. See TelemetryStartEvent.CallID.
	CallID     string
	ToolCallID string
	ToolName   string
	Args       map[string]interface{}
	// ProviderExecuted marks a tool the provider runs (TS toolCall.providerExecuted):
	// its execute_tool span is gen_ai.tool.type "extension".
	ProviderExecuted bool
	// ArgsText is the tool call's input as the model sent it (the raw JSON
	// text), when known. The integrations record Args in its key order (TS
	// toolCall.input keeps the parsed object's order); without it Args is
	// written in sorted key order.
	ArgsText    string
	ToolContext map[string]interface{}

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryToolCallFinishEvent is passed to TelemetryIntegration.OnToolExecutionEnd.
type TelemetryToolCallFinishEvent struct {
	Settings *Settings
	// CallID identifies the logical call this tool call belongs to (H5). See
	// TelemetryToolCallStartEvent.CallID.
	CallID      string
	ToolCallID  string
	ToolName    string
	Args        map[string]interface{}
	Result      interface{}
	Error       error
	DurationMs  int64
	ToolContext map[string]interface{}

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryChunkEvent is passed to TelemetryIntegration.OnChunk (streaming only).
type TelemetryChunkEvent struct {
	Settings *Settings
	// ChunkType mirrors provider.ChunkType values: "text", "tool-call", "tool-result", etc.
	ChunkType string
	// Text is populated for text-type chunks.
	Text string
}

// TelemetryStepFinishEvent is the deprecated name for step-end telemetry.
//
// Deprecated: use TelemetryStepEndEvent.
type TelemetryStepFinishEvent struct {
	// CallID identifies the logical call this step belongs to (H5). See
	// TelemetryStartEvent.CallID.
	CallID string
	// OperationType is the canonical AI operation name for the call this step
	// belongs to (e.g. "ai.generateText", "ai.generateObject"). Legacy
	// integrations use it to pick the TS-equivalent per-operation step-end
	// attribute shape: generateText/streamText's onStepEnd (text/reasoning/
	// toolCalls/files + detailed usage) vs generateObject/streamObject's
	// deprecated-but-still-dispatched onObjectStepEnd (ai.response.object +
	// a smaller usage set, legacy-open-telemetry.ts).
	OperationType string
	StepNumber    int
	FinishReason  string
	Usage         TelemetryUsage

	// Text is the generated text for this step.
	// Integrations should check Settings.ShouldRecordOutputs() before recording.
	Text string

	// Reasoning is the reasoning/thinking text of this step with the parts
	// joined by "\n" (see JoinReasoning), the legacy ai.response.reasoning
	// value. Integrations should check Settings.ShouldRecordOutputs() before recording.
	Reasoning string

	// ReasoningParts are the step's reasoning parts. The legacy integration
	// records ai.response.reasoning whenever there is one, even when every
	// part's text is empty (TS `reasoning.length > 0`).
	ReasoningParts []types.ReasoningContent

	// ReasoningFiles are the step's reasoning file parts. TS counts them in
	// `reasoning.length > 0`, so the legacy integration records
	// ai.response.reasoning (their text is empty) for a step with only
	// reasoning files.
	ReasoningFiles []types.ReasoningFileContent

	// ToolCalls made by the model in this step.
	// Integrations should check Settings.ShouldRecordOutputs() before recording.
	ToolCalls []types.ToolCall

	// Files holds model-generated output files for this step.
	// Integrations should check Settings.ShouldRecordOutputs() before recording.
	Files []types.GeneratedFileContent

	// ToolResults are the results of the tool calls of this step, including
	// failed calls, which carry Error. StepResult.ToolResults holds only the
	// successful ones (TS toolResults); the failures are here because this
	// event has no content to carry TS's tool-error parts. Integrations
	// should check Settings.ShouldRecordOutputs() before recording.
	ToolResults []types.ToolResult

	// Content is the step's content parts in the order the model produced
	// them (TS StepResult.content, which the TS step-end event is). Hidden
	// outputs empty it (TS filterTelemetryEvent `content: []`).
	Content []types.ContentPart

	// Sources are the step's sources (TS StepResult.sources). The bundled
	// OpenTelemetry integrations write no attribute from it (TS reads none);
	// custom integrations see it, and hidden outputs empty it.
	Sources []types.SourceContent

	// The fields below complete the TS StepResult the step-end event is
	// (generate-text-events.ts GenerateTextStepEndEvent = StepResult). Fill
	// them with SetStepResult. Hidden outputs / inputs empty them as TS
	// filterTelemetryEvent does; Request and Response lose their Body to
	// the credential redaction and the filter by field name.

	// ModelProvider and ModelID are TS `model.provider` / `model.modelId`.
	ModelProvider string
	ModelID       string
	// RawFinishReason is TS `rawFinishReason` ("" is undefined).
	RawFinishReason string
	// ReasoningText is TS `reasoningText` (the reasoning parts' text
	// concatenated; "" is undefined, as TS asReasoningText returns undefined
	// for an empty text). Hidden outputs clear it.
	ReasoningText string
	// StaticToolCalls / DynamicToolCalls / StaticToolResults /
	// DynamicToolResults are TS's static / dynamic splits of toolCalls and
	// toolResults (the successful results only, unlike ToolResults here).
	StaticToolCalls    []types.ToolCall
	DynamicToolCalls   []types.ToolCall
	StaticToolResults  []types.ToolResult
	DynamicToolResults []types.ToolResult
	// Warnings are the step's provider warnings (TS `warnings`).
	Warnings []types.Warning
	// Request and Response are TS `request` / `response` of the step.
	Request  types.StepRequest
	Response types.StepResponse
	// ExperimentalSteeringMessages are TS `experimental_steeringMessages`.
	// Hidden inputs empty them.
	ExperimentalSteeringMessages []types.Message

	// ProviderMetadata holds provider-specific response metadata for this step.
	ProviderMetadata map[string]interface{}

	// ResponseID is the provider-assigned response identifier for this step.
	ResponseID string

	// ResponseModelID is the model ID reported in the provider response.
	ResponseModelID string

	// ResponseTimestamp is when the provider response was received.
	ResponseTimestamp time.Time

	// Performance carries step timing (TimeToFirstOutputMs, ResponseTimeMs,
	// EffectiveOutputTokensPerSecond), mirroring TS's event.performance.
	// LegacyOpenTelemetry.OnStepEnd uses it for the ai.response.msToFirstChunk/
	// msToFinish/avgOutputTokensPerSecond attributes and the
	// ai.stream.firstChunk/ai.stream.finish span events (ai.streamText only),
	// and for the ai.stream.msToFirstChunk attribute/event on the
	// generateObject/streamObject onObjectStepEnd shape (TimeToFirstOutputMs
	// only; always nil for non-streaming generateObject, matching TS's
	// `msToFirstChunk: undefined`).
	Performance LanguageModelCallPerformance

	// Settings holds the caller-supplied telemetry configuration.
	Settings       *Settings
	RuntimeContext map[string]interface{}
	ToolsContext   map[string]interface{}

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryStepEndEvent is the canonical name for TelemetryStepFinishEvent.
type TelemetryStepEndEvent = TelemetryStepFinishEvent

type deprecatedStepFinishHandler interface {
	OnStepFinish(ctx context.Context, e TelemetryStepFinishEvent)
}

// TelemetryFinishEvent is passed to TelemetryIntegration.OnFinish.
type TelemetryFinishEvent struct {
	// CallID identifies the logical call this root span belongs to (H5). See
	// TelemetryStartEvent.CallID.
	CallID string
	// OperationType is the canonical AI operation name (e.g. "ai.generateText",
	// "ai.generateObject", "ai.embed", "ai.embedMany", "ai.rerank"). Legacy
	// integrations dispatch on it to reproduce TS's per-operation OnEnd shape
	// (onGenerateEnd / onObjectOperationEnd / onEmbedOperationEnd /
	// onRerankOperationEnd in legacy-open-telemetry.ts), which differ in
	// which attributes they emit on the root span.
	OperationType string
	FinishReason  string
	Usage         TelemetryUsage
	ModelProvider string
	ModelID       string
	// Text is the full generated text. Integrations should check
	// Settings.ShouldRecordOutputs() before recording this value.
	Text string
	// Reasoning is the reasoning/thinking text of the final step with the
	// parts joined by "\n" (see JoinReasoning), emitted as ai.response.reasoning (output-gated) for ai.generateText/
	// ai.streamText, mirroring TS onGenerateEnd's
	// `event.finalStep.reasoning`.
	Reasoning string
	// ToolCalls made in the final step, emitted as ai.response.toolCalls
	// (output-gated) for ai.generateText/ai.streamText only.
	ToolCalls []types.ToolCall
	// Files holds any model-generated output files (e.g. images, audio).
	// Integrations should check Settings.ShouldRecordOutputs() before recording file data.
	Files []types.GeneratedFileContent
	// Sources are the sources of all steps, in order (TS
	// GenerateTextEndEvent.sources). The bundled OpenTelemetry integrations
	// write no attribute from it (TS reads none); custom integrations see it,
	// and hidden outputs empty it (TS filterTelemetryEvent `sources: []`).
	Sources []types.SourceContent
	// ToolResults and ReasoningParts feed the GenAI integration's root-span
	// gen_ai.output.messages (TS onGenerateEnd): the tool results of every
	// step and the reasoning parts of the final step.
	ToolResults    []types.ToolResult
	ReasoningParts []types.ReasoningContent
	// ReasoningFiles are the final step's reasoning file parts (see
	// TelemetryStepFinishEvent.ReasoningFiles).
	ReasoningFiles []types.ReasoningFileContent
	// Content is the content generated in all steps, in the order the model
	// produced it (TS GenerateTextEndEvent.content, `steps.flatMap(step =>
	// step.content)`). When non-nil the GenAI integration builds the root
	// span's gen_ai.output.messages from it in one ordered pass (TS
	// formatOutputContent, 71410a4755); when nil it falls back to Text,
	// ReasoningParts, ToolCalls, ToolResults and Files.
	Content []types.ContentPart
	// The fields below complete TS GenerateTextEndEvent for the
	// generate-shaped root end events (generateText, streamText, the agent
	// loop, the workflow agent). Fill them with SetEndFromSteps.
	//
	// StepNumber is the final step's number (TS `stepNumber`).
	StepNumber int
	// RawFinishReason is the final step's raw finish reason.
	RawFinishReason string
	// ReasoningText is the final step's reasoning text ("" is undefined).
	ReasoningText string
	// StoppedBy is why the tool loop stopped (TS `stoppedBy`: "model",
	// "stop-condition", "tool-without-execute" or "approval"); "" when the
	// run does not report it (the workflow agent's end event has none).
	StoppedBy string
	// StaticToolCalls / DynamicToolCalls / StaticToolResults /
	// DynamicToolResults split ToolCalls / ToolResults of all steps.
	StaticToolCalls    []types.ToolCall
	DynamicToolCalls   []types.ToolCall
	StaticToolResults  []types.ToolResult
	DynamicToolResults []types.ToolResult
	// ResponseMessages are the response messages of the call (TS
	// `responseMessages`; the workflow agent's end event has none).
	ResponseMessages []types.Message
	// Request is the final step's request metadata (TS `request`).
	Request types.StepRequest
	// FinalResponse is the final step's response metadata (TS `response`;
	// Response holds the speech / transcription response instead).
	FinalResponse types.StepResponse
	// Steps are the results of all steps (TS `steps`) and FinalStep the
	// last one (TS `finalStep`).
	Steps     []types.StepResult
	FinalStep *types.StepResult
	// Object holds the parsed result for ai.generateObject/ai.streamObject,
	// emitted as ai.response.object (output-gated, JSON-encoded) instead of
	// ai.response.text/reasoning/toolCalls/files, mirroring TS's
	// onObjectOperationEnd.
	Object interface{}
	// Embedding holds the embed/embedMany result: a single []float64 for
	// ai.embed, or a [][]float64 for ai.embedMany, emitted as ai.embedding /
	// ai.embeddings respectively (output-gated, JSON-encoded per value),
	// mirroring TS's onEmbedOperationEnd. Not used by other operations.
	Embedding      interface{}
	Settings       *Settings
	RuntimeContext map[string]interface{}
	ToolsContext   map[string]interface{}
	// ProviderMetadata holds the final step's provider-specific response
	// metadata, emitted as ai.response.providerMetadata when
	// OpenTelemetryOptions.ProviderMetadata is set (18651f6).
	ProviderMetadata map[string]interface{}

	// AudioByteLength is the audio size in bytes: the generated output audio
	// for "ai.generateSpeech" (emitted as ai.response.audio.size), or the
	// input audio for "ai.transcribe" (emitted as ai.request.audio.size).
	// Mirrors TS onAudioOperationEnd's outputAudio/inputAudio distinction.
	AudioByteLength *int64
	// AudioMediaType mirrors AudioByteLength: output media type for
	// "ai.generateSpeech" (ai.response.audio.mediaType /
	// ai.response.audio.media_type), input media type for "ai.transcribe"
	// (ai.request.audio.mediaType / ai.request.audio.media_type).
	AudioMediaType string
	// AudioFormat is the generated audio format for "ai.generateSpeech"
	// only, emitted as ai.response.audio.format.
	AudioFormat string
	// ProviderUsage is the provider's raw, JSON-compatible usage object for
	// "ai.generateSpeech"/"ai.transcribe"/"ai.streamTranscribe" (TS
	// GenerateSpeechEndEvent/TranscriptionEndEvent/
	// StreamTranscriptionEndEvent's `usage` field, added in TS 8c659885c5 /
	// #21427). Flattened into numeric span attributes by
	// getProviderUsageAttributes (provider_usage_attributes.go) and emitted
	// as a raw JSON string on ai.response.usage, mirroring TS's
	// onAudioOperationEnd.
	ProviderUsage map[string]interface{}
	// Warnings, Response, Segments, Words, Language and DurationInSeconds
	// are the speech / transcription end-event fields (TS
	// GenerateSpeechEndEvent warnings / response; TranscriptionEndEvent and
	// StreamTranscriptionEndEvent warnings / response / segments / words /
	// language / durationInSeconds). Words is for "ai.transcribe" only.
	// Text carries the speech input text or the transcript.
	Warnings          []types.Warning
	Response          *TelemetryAudioResponse
	Segments          []TelemetryTranscriptTiming
	Words             []TelemetryTranscriptTiming
	Language          string
	DurationInSeconds *float64

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryErrorEvent is passed to TelemetryIntegration.OnError.
type TelemetryErrorEvent struct {
	Settings *Settings
	Error    error
	// RuntimeContext, ToolsContext and Steps are set on step errors only
	// (OnStepError): TS GenerateTextStepErrorEvent is the step start event
	// plus the error. They hold only what the call's Options include, as on
	// TelemetryStepStartEvent. Root errors leave them nil.
	RuntimeContext map[string]interface{}
	ToolsContext   map[string]interface{}
	Steps          []types.StepResult
	// CallID, when set, lets an integration defensively close a nested span
	// it opened for this call (e.g. the "ai.decide.doDecide" span from
	// OnDecisionModelCallStart) that would otherwise leak because the
	// corresponding *End event is never notified on an error path. Other
	// operations leave this empty and are unaffected.
	CallID string

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryAbortEvent is emitted when a generation is aborted by context
// cancellation or timeout.
type TelemetryAbortEvent struct {
	Settings *Settings
	CallID   string
	Reason   error
	Steps    []types.StepResult

	// AIVersion is the version of the Go AI SDK that emitted the event. The
	// Fire* helpers set it, overwriting any caller value. Mirrors the TS
	// `aiVersion` field the telemetry dispatcher adds to every event (TS #23958).
	AIVersion string
}

// TelemetryUsage carries token counts for telemetry events.
type TelemetryUsage struct {
	InputTokens              *int64
	OutputTokens             *int64
	TotalTokens              *int64
	CacheReadInputTokens     *int64
	CacheCreationInputTokens *int64
	ReasoningTokens          *int64
	// NoCacheInputTokens tracks tokens that bypassed the cache (ai.usage.inputTokenDetails.noCacheTokens).
	NoCacheInputTokens *int64
	// OutputTextTokens tracks text-only output tokens (ai.usage.outputTokenDetails.textTokens).
	OutputTextTokens *int64
}

// ---------------------------------------------------------------------------
// TelemetryIntegration interface
// ---------------------------------------------------------------------------

// TelemetryIntegration receives lifecycle events from AI operations and
// translates them into backend-specific observability records (OTel spans,
// metrics, logs, etc.).
//
// Implementations must be safe for concurrent use — multiple goroutines may
// call any method simultaneously.
//
// The interface mirrors the TypeScript AI SDK's TelemetryIntegration type:
// all methods map 1-to-1, with Go-idiomatic naming.
type TelemetryIntegration interface {
	// OnStart is called once before the first LLM request.
	// Implementations that create a root span should embed it in the returned
	// context (e.g. via trace.ContextWithSpan) for downstream nesting, but
	// should track it themselves in their own CallID-keyed state (e.Settings'
	// events all carry a CallID — see TelemetryStartEvent.CallID) rather than
	// relying on trace.SpanFromContext(ctx) to find it again later: when
	// multiple integrations are registered, FireOnStart/FireOnStepStart/etc
	// thread ctx through each of them in turn, so trace.SpanFromContext(ctx)
	// only ever resolves whichever integration ran last (H5). See
	// LegacyOpenTelemetry/OpenTelemetry in this package for the pattern.
	OnStart(ctx context.Context, e TelemetryStartEvent) context.Context

	// OnStepStart is called at the beginning of each LLM step.
	// Implementations that create a per-step child span should embed it in the
	// returned context so OnStepEnd can retrieve and end it.
	OnStepStart(ctx context.Context, e TelemetryStepStartEvent) context.Context

	// OnToolExecutionStart is called just before each tool's Execute function runs.
	// TypeScript equivalent: onToolExecutionStart.
	// Return a (possibly modified) context; OTel implementations may start a
	// child span and embed it for OnToolExecutionEnd.
	OnToolExecutionStart(ctx context.Context, e TelemetryToolCallStartEvent) context.Context

	// OnToolExecutionEnd is called after each tool's Execute function returns,
	// whether the execution succeeded or failed.
	// TypeScript equivalent: onToolExecutionEnd.
	OnToolExecutionEnd(ctx context.Context, e TelemetryToolCallFinishEvent)

	// OnToolCallStart is the previous Go name for OnToolExecutionStart.
	//
	// Deprecated: use OnToolExecutionStart.
	OnToolCallStart(ctx context.Context, e TelemetryToolCallStartEvent) context.Context

	// OnToolCallFinish is the previous Go name for OnToolExecutionEnd.
	//
	// Deprecated: use OnToolExecutionEnd.
	OnToolCallFinish(ctx context.Context, e TelemetryToolCallFinishEvent)

	// OnChunk is retained for source compatibility with older integrations.
	// New telemetry dispatchers do not emit chunk events.
	//
	// Deprecated: use OnStepEnd, OnLanguageModelCallEnd, and OnEnd.
	OnChunk(ctx context.Context, e TelemetryChunkEvent)

	// OnStepEnd is called after each LLM step completes.
	OnStepEnd(ctx context.Context, e TelemetryStepEndEvent)

	// OnFinish is called once when the AI operation completes successfully.
	// OTel implementations should end the root span here.
	//
	// Deprecated: implement OnEnd instead.
	OnFinish(ctx context.Context, e TelemetryFinishEvent)

	// OnError is called when the AI operation fails with an error.
	// OTel implementations should record the error on the span and end it.
	OnError(ctx context.Context, e TelemetryErrorEvent)

	// ExecuteTool wraps tool execution, enabling integrations to create nested
	// child spans for tool→generateText chains.
	// Implementations MUST call execute and return its result unchanged.
	// The default (NoopTelemetryIntegration) delegates directly to execute.
	ExecuteTool(
		ctx context.Context,
		toolName string,
		args map[string]interface{},
		execute func(ctx context.Context, args map[string]interface{}) (interface{}, error),
	) (interface{}, error)
}

// Telemetry is the stable name for telemetry integrations.
type Telemetry = TelemetryIntegration

type languageModelCallStartHandler interface {
	OnLanguageModelCallStart(context.Context, LanguageModelCallStartEvent) context.Context
}

type languageModelCallEndHandler interface {
	OnLanguageModelCallEnd(context.Context, LanguageModelCallEndEvent)
}

type abortHandler interface {
	OnAbort(context.Context, TelemetryAbortEvent)
}

// stepErrorHandler is implemented by integrations that close a still-open
// step (and, for GenAI, model-call/"chat") span when the step failed before
// it produced a result — see FireOnStepError.
type stepErrorHandler interface {
	OnStepError(context.Context, TelemetryErrorEvent)
}

type endHandler interface {
	OnEnd(context.Context, TelemetryFinishEvent)
}

type embedStartHandler interface {
	OnEmbedStart(context.Context, EmbeddingModelCallStartEvent)
}

type embedFinishHandler interface {
	OnEmbedFinish(context.Context, EmbeddingModelCallEndEvent)
}

type embedEndHandler interface {
	OnEmbedEnd(context.Context, EmbeddingModelCallEndEvent)
}

type rerankStartHandler interface {
	OnRerankStart(context.Context, RerankingModelCallStartEvent)
}

type rerankFinishHandler interface {
	OnRerankFinish(context.Context, RerankingModelCallEndEvent)
}

type rerankEndHandler interface {
	OnRerankEnd(context.Context, RerankingModelCallEndEvent)
}

// ---------------------------------------------------------------------------
// NoopTelemetryIntegration
// ---------------------------------------------------------------------------

// NoopTelemetryIntegration implements TelemetryIntegration with all no-ops.
// It is used as the default when no integration has been registered, and by
// callers that want to temporarily suppress telemetry.
type NoopTelemetryIntegration struct{}

func (NoopTelemetryIntegration) OnStart(ctx context.Context, _ TelemetryStartEvent) context.Context {
	return ctx
}
func (NoopTelemetryIntegration) OnStepStart(ctx context.Context, _ TelemetryStepStartEvent) context.Context {
	return ctx
}
func (NoopTelemetryIntegration) OnToolExecutionStart(ctx context.Context, _ TelemetryToolCallStartEvent) context.Context {
	return ctx
}
func (NoopTelemetryIntegration) OnToolExecutionEnd(_ context.Context, _ TelemetryToolCallFinishEvent) {
}
func (NoopTelemetryIntegration) OnToolCallStart(ctx context.Context, _ TelemetryToolCallStartEvent) context.Context {
	return ctx
}
func (NoopTelemetryIntegration) OnToolCallFinish(_ context.Context, _ TelemetryToolCallFinishEvent) {
}
func (NoopTelemetryIntegration) OnChunk(_ context.Context, _ TelemetryChunkEvent)     {}
func (NoopTelemetryIntegration) OnStepEnd(_ context.Context, _ TelemetryStepEndEvent) {}
func (NoopTelemetryIntegration) OnFinish(_ context.Context, _ TelemetryFinishEvent)   {}
func (NoopTelemetryIntegration) OnError(_ context.Context, _ TelemetryErrorEvent)     {}
func (NoopTelemetryIntegration) OnAbort(_ context.Context, _ TelemetryAbortEvent)     {}
func (NoopTelemetryIntegration) ExecuteTool(
	ctx context.Context,
	_ string,
	args map[string]interface{},
	execute func(context.Context, map[string]interface{}) (interface{}, error),
) (interface{}, error) {
	return execute(ctx, args)
}

// ---------------------------------------------------------------------------
// OTelTelemetryIntegration
// ---------------------------------------------------------------------------

// LegacyOpenTelemetry translates TelemetryIntegration events into the SDK's
// original "ai.*"-shaped OpenTelemetry spans, matching TS's
// `otel/src/legacy-open-telemetry.ts` LegacyOpenTelemetry class. Register it
// (or construct one with NewLegacyOpenTelemetry to configure a tracer or
// EnrichSpan) to enable OTel tracing:
//
//	telemetry.RegisterTelemetryIntegration(telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{}))
//
// The zero value is valid and uses the global OTel tracer provider, matching
// TS's `new LegacyOpenTelemetry()` with no options.
type LegacyOpenTelemetry struct {
	tracer     trace.Tracer
	enrichSpan EnrichSpanFunc
	inst       *integrationInstance
}

// integrationInstance tags one constructed integration so its per-call state
// is its own: TS keeps a callStates map per integration instance, so two
// instances of the same class (two exporters) never share spans. Copies of
// an integration value share the tag. A zero-value integration has none and
// keys its state by callId alone.
type integrationInstance struct{ prefix string }

var integrationInstanceCount atomic.Uint64

func newIntegrationInstance() *integrationInstance {
	return &integrationInstance{prefix: "i" + strconv.FormatUint(integrationInstanceCount.Add(1), 10) + "\x00"}
}

// instanceStateKey scopes callID to inst. An empty callID stays empty.
func instanceStateKey(inst *integrationInstance, callID string) string {
	if callID == "" || inst == nil {
		return callID
	}
	return inst.prefix + callID
}

func (i LegacyOpenTelemetry) stateKey(callID string) string { return instanceStateKey(i.inst, callID) }

// LegacyOpenTelemetryOptions configures a LegacyOpenTelemetry integration.
type LegacyOpenTelemetryOptions struct {
	// Tracer is the OTel tracer to use. Defaults to the global tracer
	// provider's "ai" tracer (LegacyTracerName) when nil, as TS.
	Tracer trace.Tracer
	// EnrichSpan adds custom attributes to spans as they are created.
	// SDK-managed attributes win on key collisions. A per-call
	// Settings.EnrichSpan, when set, overrides this constructor-level value.
	EnrichSpan EnrichSpanFunc
}

// NewLegacyOpenTelemetry creates a LegacyOpenTelemetry integration
// configured with a tracer and/or EnrichSpan function, matching TS's
// `new LegacyOpenTelemetry({tracer, enrichSpan})` (9b47dea).
func NewLegacyOpenTelemetry(opts LegacyOpenTelemetryOptions) LegacyOpenTelemetry {
	return LegacyOpenTelemetry{tracer: opts.Tracer, enrichSpan: opts.EnrichSpan, inst: newIntegrationInstance()}
}

// tracerFor resolves the tracer this integration should use: a no-op tracer
// when telemetry is disabled, the constructor-configured tracer when set,
// else the shared GetTracer fallback (global "ai" tracer, as TS).
func (i LegacyOpenTelemetry) tracerFor(settings *Settings) trace.Tracer {
	if !Enabled(settings) {
		return noop.NewTracerProvider().Tracer(LegacyTracerName)
	}
	if i.tracer != nil {
		return i.tracer
	}
	return GetTracer(settings)
}

// OTelTelemetryIntegration is a deprecated alias for LegacyOpenTelemetry.
//
// Deprecated: use LegacyOpenTelemetry / NewLegacyOpenTelemetry.
type OTelTelemetryIntegration = LegacyOpenTelemetry

type otelSpanEntry struct {
	span trace.Span
	// toolDefs is used only by the GenAI OpenTelemetry integration's
	// languageModel span entries: the declared tool definitions captured at
	// OnLanguageModelCallStart, merged with provider-executed tool calls
	// observed at OnLanguageModelCallEnd (5ad6abf).
	toolDefs []*jsonorder.Object
}

var otelModelCallSpans sync.Map

func otelSpanKey(kind, callID string) string {
	return kind + ":" + callID
}

func modelCallID(parts ...string) string {
	for _, part := range parts {
		if part != "" {
			return part
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// H5: per-callID call state (LegacyOpenTelemetry)
// ---------------------------------------------------------------------------
//
// FireOnStart/FireOnStepStart/etc thread ctx through every registered
// integration in turn (each integration's OnStart/OnStepStart embeds its own
// span in the returned ctx via tracer.Start, which uses OTel's single
// well-known "current span" context key). With only one integration
// registered this is harmless, but with two — e.g. LegacyOpenTelemetry and
// OpenTelemetry (GenAI) — the second integration's span silently becomes the
// "current" span, so trace.SpanFromContext(ctx) inside OnEnd/OnError/OnAbort/
// OnStepStart/etc can only ever find the LAST integration's span. The other
// integration's root span (and any span it derives from a wrong "parent")
// never gets the right end attributes and never gets ended at all — a span
// leak on every call.
//
// TS avoids this by giving each integration class its own `callStates =
// new Map<string, CallState>()`, keyed by the event's callId
// (packages/otel/src/legacy-open-telemetry.ts / open-telemetry.ts): every
// lifecycle method looks up its OWN state for event.callId (only the
// operation starts create it; the others return when there is none) and
// reads/writes rootSpan/stepSpan/toolSpans/etc there, never through ambient
// OTel context. This ports that: legacyCallState is LegacyOpenTelemetry's own
// per-call bookkeeping (a parallel, GenAI-specific genAICallState exists in
// open_telemetry.go so the two integrations' state can never collide), keyed
// by CallID in the package-level legacyCallStates map — LegacyOpenTelemetry
// is a small value type constructed fresh per NewLegacyOpenTelemetry call
// (like the pre-existing otelModelCallSpans for embed/rerank/decision), so
// its mutable span bookkeeping has always lived in package-level state rather
// than the struct itself.
//
// ctx is still threaded through and still carries the correct parent span for
// nesting: every span-creating method here resolves ITS OWN parent from this
// state (never trace.SpanFromContext(ctx)) and explicitly rebases ctx onto
// that parent via trace.ContextWithSpan before calling tracer.Start, so a
// step/tool/etc span is correctly nested under this integration's own
// root/step span regardless of what the other integration did to ctx.
type legacyCallState struct {
	mu        sync.Mutex
	rootSpan  trace.Span
	stepSpan  trace.Span
	toolSpans spanSet
	// embedSpans holds the nested "doEmbed" span(s) for this call, keyed by
	// EmbedCallID (a single ai.embed call has one entry; ai.embedMany's
	// batch splitting can have several concurrently) — mirrors TS's
	// state.embedSpans Map. rerankSpan holds the single nested "doRerank"
	// span — mirrors TS's state.rerankSpan. Both are closed defensively by
	// OnError/OnAbort (mirroring TS) so a provider failure that skips
	// OnEmbedEnd/OnRerankEnd doesn't leak them.
	embedSpans spanSet
	rerankSpan trace.Span
	// tracer is the tracer that started rootSpan; child spans use it too,
	// as TS uses this.tracer for every span.
	tracer          trace.Tracer
	baseAttrs       []attribute.KeyValue
	settings        legacySettings
	runtimeCtxAttrs []attribute.KeyValue
	// operationType is the root's operation (TS state.operationId), which
	// names and shapes the step spans: a WorkflowAgent stream run reports
	// its steps from the delegated stream ("ai.streamText") under the
	// "ai.workflowAgent.stream" root.
	operationType string
	// objectHint is the last object step's parsed text (ordered), whose
	// key order the root ai.response.object keeps (TS JSON.stringify of the
	// object parsed from the model text).
	objectHint interface{}
}

// legacyStepOperation returns the operation that shapes a step span: the
// root's (TS state.operationId) when the call has a root, else the event's.
func legacyStepOperation(key, eventOperation string) string {
	if st := legacyLoadedState(key); st != nil {
		st.mu.Lock()
		op := st.operationType
		st.mu.Unlock()
		if op != "" {
			return op
		}
	}
	return eventOperation
}

var legacyCallStates sync.Map // map[string]*legacyCallState, keyed by CallID

// legacyState returns (creating if necessary) LegacyOpenTelemetry's call
// state for callID. Returns nil for an empty callID (defensive: an event
// from a call site that hasn't been migrated to populate CallID yet).
func legacyState(callID string) *legacyCallState {
	if callID == "" {
		return nil
	}
	v, _ := legacyCallStates.LoadOrStore(callID, &legacyCallState{})
	return v.(*legacyCallState)
}

// legacyLoadedState returns LegacyOpenTelemetry's call state for callID
// without creating it (TS this.callStates.get), or nil.
func legacyLoadedState(callID string) *legacyCallState {
	if callID == "" {
		return nil
	}
	if v, ok := legacyCallStates.Load(callID); ok {
		return v.(*legacyCallState)
	}
	return nil
}

// legacyDeleteState removes callID's call state once its root span has ended
// (mirrors TS's this.cleanupCallState(event.callId), called at the end of
// onGenerateEnd/onObjectOperationEnd/onEmbedOperationEnd/onRerankOperationEnd/
// onAbort/onError).
func legacyDeleteState(callID string) {
	if callID != "" {
		legacyCallStates.Delete(callID)
	}
}

// legacyChildTracer returns the tracer that started the call's root span
// (TS this.tracer), falling back to the parent span's provider's "ai" tracer.
// key is the state key (i.stateKey(callID)).
func legacyChildTracer(key string, parent trace.Span) trace.Tracer {
	if key != "" {
		if st := legacyLoadedState(key); st != nil {
			st.mu.Lock()
			t := st.tracer
			st.mu.Unlock()
			if t != nil {
				return t
			}
		}
	}
	return parent.TracerProvider().Tracer(LegacyTracerName)
}

// legacyRootSpanFor resolves LegacyOpenTelemetry's own root span for callID.
// An empty callID (a call site that doesn't populate CallID) falls back to
// trace.SpanFromContext(ctx); a callID with no recorded root span yields a
// non-recording span, as TS returns when getCallState finds none. Like TS
// getCallState it never creates call state.
func legacyRootSpanFor(callID string, ctx context.Context) trace.Span {
	if callID == "" {
		return trace.SpanFromContext(ctx)
	}
	// TS `if (!state?.rootSpan) return;`: without our own root span the span
	// in ctx belongs to the caller or to another integration, so return a
	// non-recording span and let the handler stop.
	if st := legacyLoadedState(callID); st != nil {
		st.mu.Lock()
		span := st.rootSpan
		st.mu.Unlock()
		if span != nil {
			return span
		}
	}
	return trace.SpanFromContext(context.Background())
}

// finiteFloat64Attr returns the attribute for a JS number value (see
// jsNumberAttr), or false when the value is NaN or ±Inf. OTLP does not
// support non-finite floats; mirrors TS sanitizeAttributeValue
// (otel/src/sanitize-attribute-value.ts).
func finiteFloat64Attr(key string, v float64) (attribute.KeyValue, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return attribute.KeyValue{}, false
	}
	return jsNumberAttr(key, v), true
}

// jsNumberAttr is a JS number attribute as OpenTelemetry JS exports it
// (@opentelemetry/otlp-transformer toAnyValue: `Number.isInteger(value) ?
// intValue : doubleValue`): an integral value (1, 0, 2048) is an int64
// attribute, any other a float64 one. A non-finite value stays float64.
func jsNumberAttr(key string, v float64) attribute.KeyValue {
	if isJSInteger(v) {
		return attribute.Int64(key, int64(v))
	}
	return attribute.Float64(key, v)
}

// isJSInteger is JS Number.isInteger for a value an int64 can hold.
func isJSInteger(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v == math.Trunc(v) &&
		v >= -9.223372036854775808e18 && v < 9.223372036854775808e18
}

// finiteFloat64Slice returns values unchanged, or false if any element is
// NaN/±Inf (TS drops the whole array in that case; see sanitizeAttributeValue).
func finiteFloat64Slice(values []float64) ([]float64, bool) {
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
	}
	return values, true
}

// setFiniteFloat64 appends a Float64 attribute.KeyValue to attrs, skipping
// non-finite values (NaN/±Inf), which are otherwise silently dropped or
// rejected by OTLP exporters. Common source: tokens-per-second metrics
// computed with a zero-duration denominator.
func setFiniteFloat64(attrs []attribute.KeyValue, key string, v float64) []attribute.KeyValue {
	if kv, ok := finiteFloat64Attr(key, v); ok {
		return append(attrs, kv)
	}
	return attrs
}

// customSpanAttributes builds attributes from an EnrichSpan function. A
// per-call Settings.EnrichSpan takes precedence over the integration's
// constructor-level EnrichSpan (ctorEnrich), matching TS's per-call/
// constructor EnrichSpan precedence (c025d60).
func customSpanAttributes(ctx context.Context, ctorEnrich EnrichSpanFunc, settings *Settings, opts EnrichSpanOptions) []attribute.KeyValue {
	enrich := ctorEnrich
	if settings != nil && settings.EnrichSpan != nil {
		enrich = settings.EnrichSpan
	}
	if enrich == nil {
		return nil
	}
	var attrs map[string]interface{}
	if f := guard.CallIsolated(context.Background(), "EnrichSpan", func() { attrs = enrich(ctx, opts) }, nil); f != nil {
		return nil
	}
	if len(attrs) == 0 {
		return nil
	}
	out := make([]attribute.KeyValue, 0, len(attrs))
	for key, value := range attrs {
		if kv, ok := enrichAttribute(key, value); ok {
			out = append(out, kv)
		}
	}
	return out
}

// enrichAttribute converts one EnrichSpan value like TS sanitizeAttributes
// followed by OTel's attribute check: strings, booleans and finite numbers
// are kept; an array keeps its primitives when they all have one type (and,
// for numbers, are all finite); anything else (null, objects, mixed or empty
// arrays) is dropped. Go types JS does not have are read by kind: a named
// string or number type is that primitive, every integer and float kind is a
// number, and a pointer is the value it points at.
func enrichAttribute(key string, value interface{}) (attribute.KeyValue, bool) {
	rv, ok := derefValue(reflect.ValueOf(value))
	if !ok {
		return attribute.KeyValue{}, false
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			// Bytes are binary data (a JS Uint8Array is not an attribute
			// value), not a list of numbers.
			return attribute.KeyValue{}, false
		}
		return enrichArrayAttribute(key, rv)
	case reflect.String:
		return attribute.String(key, rv.String()), true
	case reflect.Bool:
		return attribute.Bool(key, rv.Bool()), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return attribute.Int64(key, rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if u := rv.Uint(); u <= math.MaxInt64 {
			return attribute.Int64(key, int64(u)), true
		}
		return finiteFloat64Attr(key, float64(rv.Uint()))
	case reflect.Float32, reflect.Float64:
		return finiteFloat64Attr(key, rv.Float())
	}
	return attribute.KeyValue{}, false
}

// derefValue follows pointers and interfaces; false for an invalid value or
// a nil pointer (TS null).
func derefValue(rv reflect.Value) (reflect.Value, bool) {
	for n := 0; rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface); n++ {
		// A chain longer than maxPointerChain (type P *P) holds no value.
		if rv.IsNil() || n >= maxPointerChain {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	return rv, rv.IsValid()
}

// enrichArrayAttribute is sanitizeAttributeValue for an array: only the
// string, number and boolean items count, and they must share one type, so
// an empty array is dropped. A slice whose element type is an integer kind
// stays an int64 slice; other numbers are float64s.
func enrichArrayAttribute(key string, items reflect.Value) (attribute.KeyValue, bool) {
	var strs []string
	var nums []float64
	var ints []int64
	var bools []bool
	intElems := true
	switch items.Type().Elem().Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
	default:
		intElems = false
	}
	for n := 0; n < items.Len(); n++ {
		item, ok := derefValue(items.Index(n))
		if !ok {
			continue
		}
		switch item.Kind() {
		case reflect.String:
			strs = append(strs, item.String())
		case reflect.Bool:
			bools = append(bools, item.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			nums = append(nums, float64(item.Int()))
			ints = append(ints, item.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			u := item.Uint()
			nums = append(nums, float64(u))
			if u > math.MaxInt64 {
				intElems = false
			}
			ints = append(ints, int64(u))
		case reflect.Float32, reflect.Float64:
			nums = append(nums, item.Float())
		}
	}
	kinds := 0
	for _, n := range []int{len(strs), len(nums), len(bools)} {
		if n > 0 {
			kinds++
		}
	}
	if kinds != 1 {
		return attribute.KeyValue{}, false
	}
	switch {
	case len(strs) > 0:
		return attribute.StringSlice(key, strs), true
	case len(bools) > 0:
		return attribute.BoolSlice(key, bools), true
	case intElems:
		return attribute.Int64Slice(key, ints), true
	}
	if finite, ok := finiteFloat64Slice(nums); ok {
		// OpenTelemetry JS exports each element by its own type; a Go
		// attribute slice has one type, so a list of integral values is an
		// int64 list.
		allIntegral := true
		for _, f := range finite {
			if !isJSInteger(f) {
				allIntegral = false
				break
			}
		}
		if allIntegral {
			ints := make([]int64, len(finite))
			for i, f := range finite {
				ints[i] = int64(f)
			}
			return attribute.Int64Slice(key, ints), true
		}
		return attribute.Float64Slice(key, finite), true
	}
	return attribute.KeyValue{}, false
}

// settingsFunctionID returns settings.FunctionID, or "" when settings is nil.
func settingsFunctionID(settings *Settings) string {
	if settings == nil {
		return ""
	}
	return settings.FunctionID
}

// legacyRecordSpanError mirrors TS recordSpanError in legacy-open-telemetry.ts:
// an exception event plus an error status carrying the message. Unlike the
// GenAI integration's recordErrorOnSpan it does not add
// http.response.status_code.
func legacyRecordSpanError(span trace.Span, err error) {
	if err == nil {
		return
	}
	if _, statusOnly := err.(errorEventWithoutError); statusOnly || isHiddenToolError(err) {
		span.SetStatus(codes.Error, "")
		return
	}
	recordSpanException(span, err)
	span.SetStatus(codes.Error, err.Error())
}

// legacyOperationNameAttrs mirrors TS's assembleOperationName
// (otel/src/assemble-operation-name.ts): operation.name is "<operationID>
// <functionID>" when functionID is set, else just operationID; resource.name
// and ai.telemetry.functionId are only set when functionID is non-empty (TS:
// `telemetry?.functionId` is undefined otherwise, and selectAttributes drops
// undefined values). The real OTel span name is never suffixed with
// functionID — TS always names spans after the bare operation id
// (`this.tracer.startSpan(event.operationId, ...)`); functionID surfaces
// only through these attributes.
func legacyOperationNameAttrs(operationID, functionID string) []attribute.KeyValue {
	opName := operationID
	if functionID != "" {
		opName += " " + functionID
	}
	attrs := []attribute.KeyValue{
		attribute.String("operation.name", opName),
		attribute.String("ai.operationId", operationID),
	}
	if functionID != "" {
		attrs = append(attrs,
			attribute.String("resource.name", functionID),
			attribute.String("ai.telemetry.functionId", functionID),
		)
	}
	return attrs
}

// legacySettings holds the call-level generation settings TS folds into a
// plain "settings" object before getBaseTelemetryAttributes
// (legacy-open-telemetry.ts onGenerateStart/onObjectOperationStart/
// onEmbedOperationStart/onRerankOperationStart/onDecideOperationStart).
// Every operation sets MaxRetries; only generateText/streamText set
// StopSequences.
type legacySettings struct {
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	MaxRetries       *int
}

// legacySettingsAttrs builds "ai.settings.<key>" attributes, skipping unset
// (nil) fields — mirroring selectAttributes() dropping settings-object
// entries whose value is undefined.
func legacySettingsAttrs(s legacySettings) []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if s.MaxOutputTokens != nil {
		attrs = append(attrs, attribute.Int("ai.settings.maxOutputTokens", *s.MaxOutputTokens))
	}
	if s.Temperature != nil {
		if kv, ok := finiteFloat64Attr("ai.settings.temperature", *s.Temperature); ok {
			attrs = append(attrs, kv)
		}
	}
	if s.TopP != nil {
		if kv, ok := finiteFloat64Attr("ai.settings.topP", *s.TopP); ok {
			attrs = append(attrs, kv)
		}
	}
	if s.TopK != nil {
		attrs = append(attrs, attribute.Int("ai.settings.topK", *s.TopK))
	}
	if s.PresencePenalty != nil {
		if kv, ok := finiteFloat64Attr("ai.settings.presencePenalty", *s.PresencePenalty); ok {
			attrs = append(attrs, kv)
		}
	}
	if s.FrequencyPenalty != nil {
		if kv, ok := finiteFloat64Attr("ai.settings.frequencyPenalty", *s.FrequencyPenalty); ok {
			attrs = append(attrs, kv)
		}
	}
	if len(s.StopSequences) > 0 {
		attrs = append(attrs, attribute.StringSlice("ai.settings.stopSequences", s.StopSequences))
	}
	if s.Seed != nil {
		attrs = append(attrs, attribute.Int("ai.settings.seed", *s.Seed))
	}
	if s.MaxRetries != nil {
		attrs = append(attrs, attribute.Int("ai.settings.maxRetries", *s.MaxRetries))
	}
	return attrs
}

// legacyBaseAttrs builds ai.model.provider, ai.model.id, ai.settings.<key>,
// and ai.request.headers.<name>, mirroring TS's getBaseTelemetryAttributes
// (otel/src/get-base-telemetry-attributes.ts). Runtime context attrs
// (ai.settings.context.*) are handled separately by runtimeContextAttributes
// since callers need that slice standalone to stash for descendant spans.
func legacyBaseAttrs(modelProvider, modelID string, settings legacySettings, headers map[string]string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("ai.model.provider", modelProvider),
		attribute.String("ai.model.id", modelID),
	}
	attrs = append(attrs, legacySettingsAttrs(settings)...)
	for k, v := range headers {
		attrs = append(attrs, attribute.String("ai.request.headers."+k, v))
	}
	return attrs
}

// legacyJSONEachElement JSON-encodes each element of a slice-typed value
// individually, mirroring TS's `values.map(v => JSON.stringify(v))` used for
// ai.values (embedMany) and ai.documents (rerank, whose documents may be
// []string or []map[string]interface{}). Returns nil for unsupported or nil
// input.
func legacyJSONEachElement(v interface{}) []string {
	switch docs := v.(type) {
	case []string:
		out := make([]string, len(docs))
		for i, d := range docs {
			out[i] = legacyJSONOrEmpty(d)
		}
		return out
	case []map[string]interface{}:
		out := make([]string, len(docs))
		for i, d := range docs {
			out[i] = legacyJSONOrEmpty(d)
		}
		return out
	case []interface{}:
		out := make([]string, len(docs))
		for i, d := range docs {
			out[i] = legacyJSONOrEmpty(d)
		}
		return out
	default:
		return nil
	}
}

// legacyJSONOrEmpty JSON-encodes v, returning "" if it cannot be marshaled.
func legacyJSONOrEmpty(v interface{}) string {
	b, err := jsonstr.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// legacyPromptJSON builds the "ai.prompt" JSON attribute value for
// generateText/streamText/generateObject/streamObject root spans, mirroring
// TS's onGenerateStart (`JSON.stringify({system, messages})`) and
// onObjectOperationStart (`JSON.stringify({system, prompt, messages})`) in
// legacy-open-telemetry.ts. Field order matches the TS object-literal
// insertion order (Go struct fields marshal in declared order, unlike map
// keys which json.Marshal sorts alphabetically); `omitempty` mirrors
// JSON.stringify dropping undefined fields. Messages have the TS
// ModelMessage keys (role, content, providerOptions; see
// legacyModelMessages). A string prompt (promptString, generateText /
// streamText) is recorded as TS standardizePrompt keeps it:
// {"role":"user","content":"hi"}; other messages keep their parts.
//
// When the instructions were given as system messages (TS
// `instructions: SystemModelMessage[]`), `system` is that array in the TS
// SystemModelMessage shape ({role, content, providerOptions}, content the
// message text) rather than the joined text, as `JSON.stringify` writes
// `event.instructions`.
func legacyPromptJSON(isObjectOp bool, system, prompt string, messages, instructionMessages []types.Message, promptString *string) string {
	var sys interface{}
	if len(instructionMessages) > 0 {
		sys = legacySystemMessages(instructionMessages)
	} else if system != "" {
		sys = system
	}
	// An empty, non-nil message list is recorded as [] (TS messages: []);
	// only nil (TS undefined) is left out.
	// Messages are the TS ModelMessage shape (no Go-only tool_calls / name
	// keys); a string prompt is the user message's string content (TS
	// standardizePrompt).
	var msgs *[]interface{}
	switch {
	case !isObjectOp && promptString != nil:
		list := legacyModelMessages(nil, promptString)
		msgs = &list
	case messages != nil:
		list := legacyModelMessages(messages, nil)
		msgs = &list
	}
	if isObjectOp {
		v := struct {
			System   interface{}    `json:"system,omitempty"`
			Prompt   string         `json:"prompt,omitempty"`
			Messages *[]interface{} `json:"messages,omitempty"`
		}{System: sys, Prompt: prompt, Messages: msgs}
		return legacyJSONOrEmpty(v)
	}
	v := struct {
		System   interface{}    `json:"system,omitempty"`
		Messages *[]interface{} `json:"messages,omitempty"`
	}{System: sys, Messages: msgs}
	return legacyJSONOrEmpty(v)
}

// legacySystemMessage is the JSON shape of a TS SystemModelMessage
// ({role: 'system', content: string, providerOptions?}).
type legacySystemMessage struct {
	Role            string                 `json:"role"`
	Content         string                 `json:"content"`
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`
}

// legacySystemMessages converts instruction messages to the TS
// SystemModelMessage JSON shape. A Go system message holds its text in text
// parts; their texts are concatenated into the single TS content string.
func legacySystemMessages(messages []types.Message) []legacySystemMessage {
	out := make([]legacySystemMessage, 0, len(messages))
	for _, m := range messages {
		var text strings.Builder
		for _, part := range m.Content {
			switch p := part.(type) {
			case types.TextContent:
				text.WriteString(p.Text)
			case *types.TextContent:
				if p != nil {
					text.WriteString(p.Text)
				}
			}
		}
		out = append(out, legacySystemMessage{Role: "system", Content: text.String(), ProviderOptions: m.ProviderOptions})
	}
	return out
}

// legacyBaseAttrsKey is a private context key carrying the root span's
// ai.model.provider/id + ai.settings.* + ai.request.headers.* attributes
// down to the nested doGenerate/doStream step span, mirroring TS's reuse of
// `state.baseTelemetryAttributes` in onStepStart.
type legacyBaseAttrsKey struct{}

// legacyRequestSettingsKey is a private context key carrying the root
// call's request settings (maxOutputTokens/temperature/topP/topK/
// presencePenalty/frequencyPenalty/stopSequences) down to the nested
// doGenerate/doStream step span, mirroring TS's reuse of `state.settings` in
// onStepStart/onObjectStepStart to populate that span's gen_ai.request.*
// attributes (frequency_penalty, max_tokens, presence_penalty,
// stop_sequences, temperature, top_k, top_p).
type legacyRequestSettingsKey struct{}

// OnStart starts the root OTel span and embeds it in the returned context.
// Returns ctx unchanged when settings explicitly disables telemetry.
// Attribute shape mirrors TS's onGenerateStart / onObjectOperationStart /
// onEmbedOperationStart / onRerankOperationStart (legacy-open-telemetry.ts):
// ai.model.provider/id, ai.settings.<key>, ai.request.headers.<name>, and
// operation.name/resource.name/ai.telemetry.functionId (assembleOperationName)
// are emitted for every operation; gen_ai.system/gen_ai.request.model are
// NOT part of the TS root span (they only appear on the nested
// doGenerate/doStream step span) and are no longer emitted here.
func (i LegacyOpenTelemetry) OnStart(ctx context.Context, e TelemetryStartEvent) context.Context {
	if !Enabled(e.Settings) {
		return ctx
	}
	tracer := i.tracerFor(e.Settings)
	ctx, span := tracer.Start(ctx, e.OperationType)
	if attrs := customSpanAttributes(ctx, i.enrichSpan, e.Settings, EnrichSpanOptions{
		SpanType:       SpanTypeOperation,
		OperationType:  e.OperationType,
		RuntimeContext: e.RuntimeContext,
	}); len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}

	functionID := ""
	if e.Settings != nil {
		functionID = e.Settings.FunctionID
	}
	span.SetAttributes(legacyOperationNameAttrs(e.OperationType, functionID)...)

	settings := legacySettings{
		MaxOutputTokens:  e.MaxOutputTokens,
		Temperature:      e.Temperature,
		TopP:             e.TopP,
		TopK:             e.TopK,
		PresencePenalty:  e.PresencePenalty,
		FrequencyPenalty: e.FrequencyPenalty,
		Seed:             e.Seed,
		MaxRetries:       e.MaxRetries,
	}
	// TS onGenerateStart (every operation the other handlers do not take,
	// the WorkflowAgent roots included) records stopSequences;
	// onObjectOperationStart and the embed/rerank/audio handlers do not.
	if legacyGenerateStartOperation(e.OperationType) {
		settings.StopSequences = e.StopSequences
	}
	switch e.OperationType {
	case "ai.generateSpeech", "ai.transcribe", "ai.streamTranscribe":
		// TS onAudioOperationStart (legacy-open-telemetry.ts 280-317)
		// records no ai.settings.*, even with the event's maxRetries
		// (cr-r91-provc-to-carry).
		settings = legacySettings{}
	}
	baseAttrs := legacyBaseAttrs(e.ModelProvider, e.ModelID, settings, e.Headers)
	span.SetAttributes(baseAttrs...)
	// Stashed so the nested doGenerate/doStream step span can reuse the same
	// base attributes, matching TS's state.baseTelemetryAttributes reuse.
	ctx = context.WithValue(ctx, legacyBaseAttrsKey{}, baseAttrs)
	// Stashed so the nested doGenerate/doStream step span can also reuse the
	// raw request settings, matching TS's state.settings reuse in
	// onStepStart/onObjectStepStart for gen_ai.request.* attributes.
	ctx = context.WithValue(ctx, legacyRequestSettingsKey{}, settings)

	// H5: record this integration's own root span (and the base attrs/
	// settings needed to build descendant spans) in callId-keyed state, so
	// OnStepStart/OnEmbedStart/OnRerankStart/OnToolExecutionStart/OnEnd/
	// OnError/OnAbort can find it by CallID instead of trace.SpanFromContext.
	if e.CallID != "" {
		st := legacyState(i.stateKey(e.CallID))
		st.mu.Lock()
		st.rootSpan = span
		st.tracer = tracer
		st.baseAttrs = baseAttrs
		st.settings = settings
		st.operationType = e.OperationType
		st.mu.Unlock()
	}

	recordInputs := e.Settings.ShouldRecordInputs()

	switch e.OperationType {
	case "ai.embed":
		// TS onEmbedOperationStart sets ai.value (not ai.prompt) for a
		// single embed call, input-gated and JSON-encoded. An empty value
		// is recorded too (TS JSON.stringify("") is `""`).
		if recordInputs {
			span.SetAttributes(attribute.String("ai.value", legacyJSONOrEmpty(e.Prompt)))
		}
	case "ai.embedMany":
		// TS sets ai.values (array of individually JSON-encoded strings),
		// input-gated — not ai.prompt and not a bare count.
		if recordInputs {
			if values := legacyJSONEachElement(e.Values); len(values) > 0 {
				span.SetAttributes(attribute.StringSlice("ai.values", values))
			}
		}
	case "ai.rerank":
		// TS sets ai.documents (array of individually JSON-encoded
		// strings), input-gated — no ai.prompt/query attribute at all.
		if recordInputs {
			if docs := legacyJSONEachElement(e.Documents); len(docs) > 0 {
				span.SetAttributes(attribute.StringSlice("ai.documents", docs))
			}
		}
	case "ai.generateSpeech", "ai.transcribe", "ai.streamTranscribe":
		// TS onAudioOperationStart: ai.request.text (generateSpeech) and
		// ai.request.audio.size/mediaType (transcribe/streamTranscribe), all
		// input-gated. No ai.prompt/ai.settings.* attributes for audio
		// operations.
		// TS: text == null ? undefined : ... — generateSpeech always has a
		// text (an empty one is recorded too); transcription events have none.
		if recordInputs && (e.Text != "" || e.OperationType == "ai.generateSpeech") {
			span.SetAttributes(attribute.String("ai.request.text", e.Text))
		}
		if recordInputs && e.AudioByteLength != nil {
			span.SetAttributes(attribute.Int64("ai.request.audio.size", *e.AudioByteLength))
		}
		if recordInputs && e.AudioMediaType != "" {
			span.SetAttributes(attribute.String("ai.request.audio.mediaType", e.AudioMediaType))
		}
	default:
		// generateText/streamText/generateObject/streamObject: ai.prompt is
		// a JSON object (see legacyPromptJSON), not the bare prompt string.
		// TS always calls JSON.stringify(...) here when recordInputs is
		// true (selectAttributes only checks `resolved != null`, and the
		// object literal is never nullish), so this is unconditional on
		// content — matching that rather than gating on any field being
		// non-empty.
		isObjectOp := e.OperationType == "ai.generateObject" || e.OperationType == "ai.streamObject"
		if recordInputs {
			if promptJSON := legacyPromptJSON(isObjectOp, e.System, e.Prompt, e.Messages, e.InstructionMessages, e.PromptString); promptJSON != "" {
				span.SetAttributes(attribute.String("ai.prompt", promptJSON))
			}
		}
		if isObjectOp {
			// TS: 'ai.schema' is input-gated; schema.name/description and
			// settings.output are plain (unconditional) values.
			if recordInputs && len(e.Schema) > 0 {
				if b, err := jsonstr.Marshal(e.Schema); err == nil {
					span.SetAttributes(attribute.String("ai.schema", string(b)))
				}
			}
			if e.SchemaName != "" {
				span.SetAttributes(attribute.String("ai.schema.name", e.SchemaName))
			}
			if e.SchemaDescription != "" {
				span.SetAttributes(attribute.String("ai.schema.description", e.SchemaDescription))
			}
			if e.SettingsOutput != "" {
				span.SetAttributes(attribute.String("ai.settings.output", e.SettingsOutput))
			}
		}
	}

	if attrs := runtimeContextAttributes(e.RuntimeContext); len(attrs) > 0 {
		span.SetAttributes(attrs...)
		// Stashed so descendant spans (e.g. tool call spans) can also carry
		// the flattened ai.settings.context.* attrs, matching TS's
		// baseTelemetryAttributes reuse (0651c5f). RuntimeContext here is
		// already filtered by Settings.IncludeRuntimeContext upstream.
		ctx = context.WithValue(ctx, runtimeContextAttrsKey{}, attrs)
		if e.CallID != "" {
			if st := legacyState(i.stateKey(e.CallID)); st != nil {
				st.mu.Lock()
				st.runtimeCtxAttrs = attrs
				st.mu.Unlock()
			}
		}
	}
	return ctx // span is embedded via OTel context propagation
}

// legacyGenerateStartOperation reports whether TS LegacyOpenTelemetry.onStart
// routes operationType to onGenerateStart: anything but the embed, rerank,
// object and audio operations.
func legacyGenerateStartOperation(operationType string) bool {
	switch operationType {
	case "ai.embed", "ai.embedMany", "ai.rerank", "ai.generateObject", "ai.streamObject",
		"ai.generateSpeech", "ai.transcribe", "ai.streamTranscribe":
		return false
	}
	return true
}

// legacyInheritedAttrs returns the attributes a nested span (doGenerate/
// doStream step, doEmbed, doRerank, doDecide) copies from its root: TS
// `...state.baseTelemetryAttributes`, which getBaseTelemetryAttributes builds
// from the model, settings, headers and the runtime context
// (ai.settings.context.*). It reads this integration's callID state and falls
// back to the values OnStart stashed in ctx.
func legacyInheritedAttrs(ctx context.Context, callID string) []attribute.KeyValue {
	var base, runtimeCtx []attribute.KeyValue
	if callID != "" {
		if v, ok := legacyCallStates.Load(callID); ok {
			st := v.(*legacyCallState)
			st.mu.Lock()
			base, runtimeCtx = st.baseAttrs, st.runtimeCtxAttrs
			st.mu.Unlock()
		}
	}
	if base == nil {
		base, _ = ctx.Value(legacyBaseAttrsKey{}).([]attribute.KeyValue)
	}
	if runtimeCtx == nil {
		runtimeCtx, _ = ctx.Value(runtimeContextAttrsKey{}).([]attribute.KeyValue)
	}
	out := make([]attribute.KeyValue, 0, len(base)+len(runtimeCtx))
	return append(append(out, base...), runtimeCtx...)
}

// runtimeContextAttrsKey is a private context key carrying the root span's
// flattened ai.settings.context.* attributes down to descendant spans.
type runtimeContextAttrsKey struct{}

// runtimeContextAttributes flattens a runtime context map into
// "ai.settings.context.<path>" attributes, mirroring TS's
// getRuntimeContextAttributes (otel/src/supplemental-attributes.ts): nested
// objects recurse, arrays and other primitives are kept as-is, and nil
// values are skipped.
//
// TS writes every flattened key into one object, so a dotted key that names
// the same path as a nested one ({"a.b": 1, "a": {"b": 2}}) yields a single
// attribute holding the later entry's value (and a later value the sanitizer
// drops removes it). Go keeps one attribute per name the same way, visiting
// entries in runtimeContextObject order.
func runtimeContextAttributes(runtimeContext map[string]interface{}) []attribute.KeyValue {
	if len(runtimeContext) == 0 {
		return nil
	}
	acc := &runtimeContextAccumulator{index: map[string]int{}}
	acc.add("ai.settings.context", runtimeContext)
	if acc.truncated {
		acc.attrs = append(acc.attrs, attribute.Bool("ai.settings.context.truncated", true))
		acc.valid = append(acc.valid, true)
	}
	var attrs []attribute.KeyValue
	for i, kv := range acc.attrs {
		if acc.valid[i] {
			attrs = append(attrs, kv)
		}
	}
	return attrs
}

// runtimeContextAccumulator is TS's attributes object: one slot per name in
// first-write order, the last write's value (or none when the sanitizer
// rejects it).
type runtimeContextAccumulator struct {
	attrs []attribute.KeyValue
	valid []bool
	index map[string]int
	path  *cycleguard.Path
	// visits bounds the walk (one attribute per path: a value that holds one
	// container from many places has 2^k of them); truncated says it was cut.
	visits    int
	truncated bool
}

func (a *runtimeContextAccumulator) add(key string, value interface{}) {
	if value == nil || a.truncated {
		return
	}
	if a.visits++; a.visits > maxTelemetryVisits {
		a.truncated = true
		return
	}
	// The runtime context is the caller's own value: one that contains
	// itself (or is nested past cycleguard.MaxDepth) has no finite set of
	// attributes, so the part that would repeat is left out.
	if a.path == nil {
		a.path = cycleguard.New()
	}
	ref, err := a.path.Enter(value)
	if err != nil {
		return
	}
	defer a.path.Leave(ref)
	if keys, get, ok := runtimeContextObject(value); ok {
		for _, nestedKey := range keys {
			a.add(key+"."+nestedKey, get(nestedKey))
		}
		return
	}
	// Arrays and primitives are kept as they are, then sanitized like every
	// TS attribute value (selectAttributes -> sanitizeAttributeValue). An
	// ordered decode's json.Number leaves are numbers (jsonorder.Plain).
	kv, ok := enrichAttribute(key, jsonorder.Plain(value))
	if i, seen := a.index[key]; seen {
		a.attrs[i], a.valid[i] = kv, ok
		return
	}
	a.index[key] = len(a.attrs)
	a.attrs = append(a.attrs, kv)
	a.valid = append(a.valid, ok)
}

// runtimeContextObject returns the entries of a value TS treats as an object
// to flatten (typeof 'object', not an array): any string-keyed map, an
// ordered object, or a struct by its JSON fields. Entries come in the order
// TS Object.entries would visit them where Go can see one: an ordered object
// (*jsonorder.Object) keeps its wire order and a struct its JSON field order.
// A map has none, so its keys are sorted (array-index keys first, as JS
// enumerates them), the order Go serializes the same map.
func runtimeContextObject(value interface{}) ([]string, func(string) interface{}, bool) {
	switch obj := value.(type) {
	case map[string]interface{}:
		return jsonorder.FromMap(obj).Keys(), func(k string) interface{} { return obj[k] }, true
	case *jsonorder.Object:
		if obj == nil {
			return nil, nil, false
		}
		return obj.Keys(), func(k string) interface{} {
			v, _ := obj.Get(k)
			return v
		}, true
	}
	rv := reflect.ValueOf(value)
	for n := 0; rv.Kind() == reflect.Pointer; n++ {
		// A pointer chain longer than maxPointerChain (a self-referencing
		// named pointer type, type P *P) is not an object.
		if rv.IsNil() || n >= maxPointerChain {
			return nil, nil, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, nil, false
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return jsonorder.FromMap(out).Keys(), func(k string) interface{} { return out[k] }, true
	case reflect.Struct:
		// the size-limited encoder first (a struct that holds a container from many
		// places is 2^k attributes: such a value is a leaf), the plain one only for
		// a value it could not drop members of
		var b []byte
		var err error
		if f := guard.CallIsolated(context.Background(), "struct marshaler", func() {
			b, err = jsonstr.StdMarshalOmittingUnsupported(rv.Interface())
			var unsupported *json.UnsupportedValueError
			if errwalk.AsTarget(err, &unsupported) {
				b, err = jsonstr.StdMarshalRecovering(rv.Interface())
			}
		}, nil); f != nil || err != nil {
			return nil, nil, false
		}
		tree, ok := jsonorder.Parse(b)
		if !ok {
			return nil, nil, false
		}
		obj, ok := tree.(*jsonorder.Object)
		if !ok {
			return nil, nil, false
		}
		return obj.Keys(), func(k string) interface{} {
			v, _ := obj.Get(k)
			return v
		}, true
	}
	return nil, nil, false
}

// stepSpanFor resolves this integration's open step span for callID from its
// own call state (TS state.stepSpan). Only an event without a CallID falls
// back to the step span in ctx, which holds only the last registered
// integration's span.
func (i LegacyOpenTelemetry) stepSpanFor(ctx context.Context, callID string) (trace.Span, bool) {
	if key := i.stateKey(callID); key != "" {
		// TS `if (!state?.stepSpan) return;`: a step span in ctx is not
		// necessarily ours.
		if v, ok := legacyCallStates.Load(key); ok {
			st := v.(*legacyCallState)
			st.mu.Lock()
			span := st.stepSpan
			st.mu.Unlock()
			if span != nil {
				return span, true
			}
		}
		return nil, false
	}
	span, ok := ctx.Value(stepSpanKey{}).(trace.Span)
	return span, ok
}

// requestSettingsFor returns the root call's settings from this
// integration's call state (TS state.settings), falling back to the values
// OnStart stashed in ctx. FireOnStart returns the last integration's ctx, so
// with another integration registered after this one the ctx value is
// missing.
func (i LegacyOpenTelemetry) requestSettingsFor(ctx context.Context, callID string) (legacySettings, bool) {
	if st := legacyLoadedState(i.stateKey(callID)); st != nil {
		st.mu.Lock()
		settings, hasRoot := st.settings, st.rootSpan != nil
		st.mu.Unlock()
		if hasRoot {
			return settings, true
		}
	}
	settings, ok := ctx.Value(legacyRequestSettingsKey{}).(legacySettings)
	return settings, ok
}

// stepSpanKey is a private context key used to pass the OTel step span from
// OnStepStart to OnStepFinish without relying on trace.SpanFromContext (which
// would return the innermost span, potentially set by provider-level tracing).
type stepSpanKey struct{}

// legacyStepOperationID returns the TS-equivalent nested step operation id
// ("ai.generateText.doGenerate" / "ai.streamText.doStream" /
// "ai.generateObject.doGenerate" / "ai.streamObject.doStream"), mirroring
// TS's stepOperationId ternary in onStepStart/onObjectStepStart
// (legacy-open-telemetry.ts). Used only for the ai.operationId/
// operation.name attributes — Go keeps its own descriptive step span name
// (see OnStepStart) rather than reusing this as the literal span name.
func legacyStepOperationID(operationType string) string {
	switch operationType {
	case "ai.streamText":
		return "ai.streamText.doStream"
	case "ai.streamObject":
		return "ai.streamObject.doStream"
	case "ai.generateObject":
		return "ai.generateObject.doGenerate"
	default:
		return "ai.generateText.doGenerate"
	}
}

// OnStepStart creates a child OTel span for the step and embeds it in the
// returned context via stepSpanKey, mirroring the TS SDK's onStepStart span.
// In addition to the pre-existing gen_ai.request.model/gen_ai.system
// attributes (dual-emitted alongside ai.* in TS), it now reuses the root
// span's ai.model.provider/id + ai.settings.* + ai.request.headers.*
// (stashed via legacyBaseAttrsKey by OnStart, mirroring TS's
// state.baseTelemetryAttributes reuse) and adds
// operation.name/resource.name/ai.telemetry.functionId/ai.operationId for
// the nested doGenerate/doStream operation (assembleOperationName).
func (i LegacyOpenTelemetry) OnStepStart(ctx context.Context, e TelemetryStepStartEvent) context.Context {
	// H5: resolve this integration's OWN root span by CallID rather than
	// trace.SpanFromContext(ctx), which — with two integrations registered —
	// would return whichever integration's OnStart ran last.
	rootSpan := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !rootSpan.IsRecording() {
		return ctx
	}
	tracer := legacyChildTracer(i.stateKey(e.CallID), rootSpan)
	// Explicitly rebase ctx onto our own root span before creating the step
	// span, so it nests correctly under LegacyOpenTelemetry's root even if
	// ctx's ambient "current span" belongs to another registered integration.
	ctx = trace.ContextWithSpan(ctx, rootSpan)
	opType := legacyStepOperation(i.stateKey(e.CallID), e.OperationType)
	if opType == "" {
		opType = "ai.step"
	}
	// The span's real Name is the bare step operation id (e.g.
	// "ai.generateText.doGenerate", "ai.streamText.doStream"), matching TS's
	// `this.tracer.startSpan(stepOperationId, ...)` (legacy-open-telemetry.ts
	// onStepStart/onObjectStepStart) and the snapshot span names (e.g.
	// "ai.streamText.doStream"). This mirrors the root span convention (bare
	// operationId as Name, functionID-suffixed only in the operation.name
	// attribute below).
	spanName := legacyStepOperationID(opType)
	ctx, stepSpan := tracer.Start(ctx, spanName)
	if attrs := customSpanAttributes(ctx, i.enrichSpan, e.Settings, EnrichSpanOptions{
		SpanType:       SpanTypeStep,
		OperationType:  opType,
		RuntimeContext: e.RuntimeContext,
	}); len(attrs) > 0 {
		stepSpan.SetAttributes(attrs...)
	}
	stepSpan.SetAttributes(
		attribute.String("gen_ai.request.model", e.ModelID),
		attribute.String("gen_ai.system", e.ModelProvider),
	)
	// gen_ai.request.* settings attributes, sourced from the root call's
	// settings (stashed via legacyRequestSettingsKey by OnStart) rather than
	// any per-step override — mirroring TS onStepStart/onObjectStepStart,
	// which both read from state.settings (set once at ai.<op>Start), never
	// from per-step values. gen_ai.request.stop_sequences is only set for
	// generateText/streamText steps (onObjectStepStart omits it); OnStart
	// above populates legacySettings.StopSequences only for the operations TS
	// routes to onGenerateStart.
	if settings, ok := i.requestSettingsFor(ctx, e.CallID); ok {
		if settings.FrequencyPenalty != nil {
			if kv, ok := finiteFloat64Attr("gen_ai.request.frequency_penalty", *settings.FrequencyPenalty); ok {
				stepSpan.SetAttributes(kv)
			}
		}
		if settings.MaxOutputTokens != nil {
			stepSpan.SetAttributes(attribute.Int("gen_ai.request.max_tokens", *settings.MaxOutputTokens))
		}
		if settings.PresencePenalty != nil {
			if kv, ok := finiteFloat64Attr("gen_ai.request.presence_penalty", *settings.PresencePenalty); ok {
				stepSpan.SetAttributes(kv)
			}
		}
		if legacyGenerateStartOperation(opType) {
			if len(settings.StopSequences) > 0 {
				stepSpan.SetAttributes(attribute.StringSlice("gen_ai.request.stop_sequences", settings.StopSequences))
			}
		}
		if settings.Temperature != nil {
			if kv, ok := finiteFloat64Attr("gen_ai.request.temperature", *settings.Temperature); ok {
				stepSpan.SetAttributes(kv)
			}
		}
		if settings.TopK != nil {
			stepSpan.SetAttributes(attribute.Int("gen_ai.request.top_k", *settings.TopK))
		}
		if settings.TopP != nil {
			if kv, ok := finiteFloat64Attr("gen_ai.request.top_p", *settings.TopP); ok {
				stepSpan.SetAttributes(kv)
			}
		}
	}
	functionID := ""
	if e.Settings != nil {
		functionID = e.Settings.FunctionID
	}
	stepSpan.SetAttributes(legacyOperationNameAttrs(legacyStepOperationID(opType), functionID)...)
	stepSpan.SetAttributes(legacyInheritedAttrs(ctx, i.stateKey(e.CallID))...)
	// TS's onStepStart sets 'ai.model.provider'/'ai.model.id' from the
	// step's own event.provider/event.modelId AFTER spreading
	// state.baseTelemetryAttributes, so a step whose model differs from the
	// initial call (e.g. via a per-step model override) reports its own
	// model rather than the root's. Set these after the baseAttrs reuse
	// above so they take precedence (OTel SetAttributes keeps the latest
	// value per key).
	stepSpan.SetAttributes(
		attribute.String("ai.model.provider", e.ModelProvider),
		attribute.String("ai.model.id", e.ModelID),
	)

	// ai.prompt.messages / ai.prompt.tools / ai.prompt.toolChoice, input-gated
	// (H3 follow-up 4): mirrors TS's onStepStart (generateText/streamText) and
	// onObjectStepStart (generateObject/streamObject, ai.prompt.messages
	// only — object calls never populate StepTools/ToolChoice, so those two
	// attributes are naturally absent there).
	recordInputs := e.Settings.ShouldRecordInputs()
	if recordInputs {
		// TS stringifyForTelemetry(event.promptMessages): the V4 prompt with
		// the instructions as leading system messages.
		if len(e.PromptMessages) > 0 || e.System != "" || len(e.InstructionMessages) > 0 {
			if text, ok := legacyPromptMessagesJSON(e.System, e.InstructionMessages, e.PromptMessages); ok {
				stepSpan.SetAttributes(attribute.String("ai.prompt.messages", text))
			}
		}
		if len(e.StepTools) > 0 {
			// TS: event.stepTools.map(tool => JSON.stringify(tool)), the
			// prepared language-model tools.
			tools := make([]string, 0, len(e.StepTools))
			for _, t := range e.StepTools {
				if b, err := jsonstr.Marshal(languageModelToolDefinition(t)); err == nil {
					tools = append(tools, string(b))
				}
			}
			if len(tools) > 0 {
				stepSpan.SetAttributes(attribute.StringSlice("ai.prompt.tools", tools))
			}
		}
		if e.ToolChoice.Type != "" {
			if b, err := jsonstr.Marshal(e.ToolChoice); err == nil {
				stepSpan.SetAttributes(attribute.String("ai.prompt.toolChoice", string(b)))
			}
		}
	}
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.stepSpan = stepSpan
			st.mu.Unlock()
		}
	}
	return context.WithValue(ctx, stepSpanKey{}, stepSpan)
}

// LegacyOpenTelemetry intentionally has no OnLanguageModelCallStart/
// OnLanguageModelCallEnd methods (H4 item 1): TS's LegacyOpenTelemetry
// (legacy-open-telemetry.ts) never implements the optional
// onLanguageModelCallStart/onLanguageModelCallEnd Telemetry hooks at all —
// only the GenAI OpenTelemetry class (open-telemetry.ts) does, where the
// nested "chat <model>" span IS the doGenerate/doStream inference span. In
// TS's Legacy integration, the step span created by onStepStart/
// onObjectStepStart (this file's OnStepStart, above) already *is* the
// doGenerate/doStream span — there is no separate nested model-call span.
// Go previously added its own LegacyOpenTelemetry.OnLanguageModelCallStart/
// End that created an extra "chat <model>" span with Go-only attributes
// (ai.response.responseTimeMs, effectiveOutputTokensPerSecond, etc. — none
// of which TS's Legacy step span carries either). Removing these methods
// means LegacyOpenTelemetry no longer satisfies languageModelCallStartHandler/
// languageModelCallEndHandler, so FireOnLanguageModelCallStart/End's
// type-assertion loop (below) silently skips it — matching TS exactly, and
// ensuring that with both LegacyOpenTelemetry and OpenTelemetry registered,
// only OpenTelemetry (GenAI) produces a "chat <model>" span. Every attribute
// TS's onStepStart/onStepEnd put on the step span from model-call data
// (gen_ai.system, gen_ai.request.model, gen_ai.response.finish_reasons,
// gen_ai.response.id, gen_ai.usage.input_tokens/output_tokens, etc.) was
// already being dual-set on the step span by OnStepStart (above) and
// OnStepEnd (below) — nothing needed to move.

// OnEmbedStart creates a child span for the nested doEmbed model call.
// Mirrors TS's onEmbedStart (legacy-open-telemetry.ts): the span is named
// after event.operationId ("ai.embed.doEmbed" / "ai.embedMany.doEmbed", set
// by pkg/ai), reuses the root span's base attributes (ai.model.provider/id +
// ai.settings.* + ai.request.headers.*, stashed by OnStart), and carries no
// gen_ai.* attributes at all — those are a Go-only addition that doesn't
// exist on this span in TS (H3 follow-up 2).
func (i LegacyOpenTelemetry) OnEmbedStart(ctx context.Context, e EmbeddingModelCallStartEvent) {
	// H5: resolve our own root span by CallID rather than
	// trace.SpanFromContext(ctx).
	parent := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !parent.IsRecording() {
		return
	}
	callID := modelCallID(e.EmbedCallID, e.CallID, e.OperationID)
	tracer := legacyChildTracer(i.stateKey(e.CallID), parent)
	spanName := e.OperationID
	if spanName == "" {
		spanName = "ai.embed.doEmbed"
	}
	_, span := tracer.Start(trace.ContextWithSpan(ctx, parent), spanName)
	if attrs := customSpanAttributes(ctx, i.enrichSpan, e.Settings, EnrichSpanOptions{
		SpanType:      SpanTypeEmbedding,
		OperationType: e.OperationID,
		CallID:        callID,
	}); len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
	functionID := settingsFunctionID(e.Settings)
	span.SetAttributes(legacyOperationNameAttrs(spanName, functionID)...)
	span.SetAttributes(legacyInheritedAttrs(ctx, i.stateKey(e.CallID))...)
	if e.Settings.ShouldRecordInputs() && len(e.Values) > 0 {
		span.SetAttributes(attribute.StringSlice("ai.values", legacyJSONEachElement(e.Values)))
	}
	if callID != "" {
		otelModelCallSpans.Store(otelSpanKey("embedding", i.stateKey(callID)), otelSpanEntry{span: span})
	}
	// H5: also record it in our own callId-keyed state (mirrors TS's
	// state.embedSpans.set(event.embedCallId, ...)) so OnError/OnAbort can
	// defensively close it if the provider call itself fails before
	// OnEmbedEnd ever fires — otherwise this span leaks (TS's onError/onAbort
	// both iterate state.embedSpans.values()).
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.embedSpans.set(e.EmbedCallID, span)
			st.mu.Unlock()
		}
	}
}

// OnEmbedEnd records embedding attributes and ends the doEmbed span. Mirrors
// TS's onEmbedEnd: only ai.embeddings (output-gated) and ai.usage.tokens —
// no gen_ai.* here either. When e.Error is set (a failed retry attempt —
// embed_many_batching.go/embed.go fire this event on every attempt's
// outcome, not just the one that ultimately succeeds), the span is closed
// with an error status instead (mirrors TS onError/onAbort's
// recordErrorOnSpan+end handling of state.embedSpans, applied here per
// attempt so no span is ever left open for OnEnd to leak — see the doc
// comment on EmbeddingModelCallEndEvent).
func (i LegacyOpenTelemetry) OnEmbedEnd(_ context.Context, e EmbeddingModelCallEndEvent) {
	callID := modelCallID(e.EmbedCallID, e.CallID, e.OperationID)
	value, ok := otelModelCallSpans.LoadAndDelete(otelSpanKey("embedding", i.stateKey(callID)))
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.embedSpans.take(e.EmbedCallID)
			st.mu.Unlock()
		}
	}
	if !ok {
		return
	}
	entry, ok := value.(otelSpanEntry)
	if !ok || !entry.span.IsRecording() {
		return
	}
	if e.Error != nil {
		legacyRecordSpanError(entry.span, e.Error)
		entry.span.End()
		return
	}
	if e.Settings.ShouldRecordOutputs() && len(e.Embeddings) > 0 {
		entry.span.SetAttributes(attribute.StringSlice("ai.embeddings", jsonStringifyEach(e.Embeddings)))
	}
	// ai.usage.tokens is a plain value in TS (not {output: ...}), so it is
	// never gated by recordOutputs; sanitizeAttributeValue drops it when
	// usage.tokens is NaN (provider returned no usage). The count is an
	// integer, which OpenTelemetry JS exports as an int value, so it is an
	// Int64 like the root span's copy.
	if tokens, ok := embeddingUsageTokens(e.Usage); ok {
		entry.span.SetAttributes(attribute.Int64("ai.usage.tokens", tokens))
	}
	entry.span.End()
}

// OnRerankStart creates a child span for the nested doRerank model call.
// Mirrors TS's onRerankStart: span named after event.operationId
// ("ai.rerank.doRerank"), reuses the root span's base attributes, and
// carries no gen_ai.* (H3 follow-up 2).
func (i LegacyOpenTelemetry) OnRerankStart(ctx context.Context, e RerankingModelCallStartEvent) {
	// H5: resolve our own root span by CallID rather than
	// trace.SpanFromContext(ctx).
	parent := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !parent.IsRecording() {
		return
	}
	callID := modelCallID(e.CallID, e.OperationID)
	tracer := legacyChildTracer(i.stateKey(e.CallID), parent)
	spanName := e.OperationID
	if spanName == "" {
		spanName = "ai.rerank.doRerank"
	}
	_, span := tracer.Start(trace.ContextWithSpan(ctx, parent), spanName)
	if attrs := customSpanAttributes(ctx, i.enrichSpan, e.Settings, EnrichSpanOptions{
		SpanType:      SpanTypeReranking,
		OperationType: e.OperationID,
		CallID:        callID,
	}); len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
	functionID := settingsFunctionID(e.Settings)
	span.SetAttributes(legacyOperationNameAttrs(spanName, functionID)...)
	span.SetAttributes(legacyInheritedAttrs(ctx, i.stateKey(e.CallID))...)
	if e.Settings.ShouldRecordInputs() && e.Documents != nil {
		if docs := legacyJSONEachElement(e.Documents); len(docs) > 0 {
			span.SetAttributes(attribute.StringSlice("ai.documents", docs))
		}
	}
	if callID != "" {
		otelModelCallSpans.Store(otelSpanKey("reranking", i.stateKey(callID)), otelSpanEntry{span: span})
	}
	// H5: also record it in our own callId-keyed state (mirrors TS's
	// state.rerankSpan = {span, context}) so OnError/OnAbort can defensively
	// close it if the provider call itself fails before OnRerankEnd fires.
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.rerankSpan = span
			st.mu.Unlock()
		}
	}
}

// OnRerankEnd records reranking attributes and ends the doRerank span.
// Mirrors TS's onRerankEnd: ai.ranking.type (plain) and ai.ranking
// (output-gated) — no result count, no gen_ai.*. When e.Error is set (a
// failed retry attempt — rerank.go fires this event on every attempt's
// outcome, not just the one that ultimately succeeds), the span is closed
// with an error status instead (mirrors TS onError/onAbort's
// recordErrorOnSpan+end handling of state.rerankSpan, applied here per
// attempt so the span is never orphaned by the next attempt's OnRerankStart
// overwriting st.rerankSpan — see the doc comment on
// RerankingModelCallEndEvent).
func (i LegacyOpenTelemetry) OnRerankEnd(_ context.Context, e RerankingModelCallEndEvent) {
	callID := modelCallID(e.CallID, e.OperationID)
	value, ok := otelModelCallSpans.LoadAndDelete(otelSpanKey("reranking", i.stateKey(callID)))
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.rerankSpan = nil
			st.mu.Unlock()
		}
	}
	if !ok {
		return
	}
	entry, ok := value.(otelSpanEntry)
	if !ok || !entry.span.IsRecording() {
		return
	}
	if e.Error != nil {
		legacyRecordSpanError(entry.span, e.Error)
		entry.span.End()
		return
	}
	entry.span.SetAttributes(attribute.String("ai.ranking.type", e.DocumentsType))
	if e.Settings.ShouldRecordOutputs() {
		if len(e.Ranking) > 0 {
			entry.span.SetAttributes(attribute.StringSlice("ai.ranking", rankingJSONEach(e.Ranking)))
		}
	}
	entry.span.End()
}

// OnToolExecutionStart starts a child span for tool execution and embeds it.
// Mirrors TS's onToolExecutionStart (legacy-open-telemetry.ts): the real
// span name is the bare "ai.toolCall" (never suffixed with the tool name —
// same span-naming rule as legacyOperationNameAttrs elsewhere), with the
// tool name carried only by the ai.toolCall.name attribute and by
// operation.name/resource.name/ai.telemetry.functionId
// (assembleOperationName({operationId: 'ai.toolCall', telemetry})).
func (i LegacyOpenTelemetry) OnToolExecutionStart(ctx context.Context, e TelemetryToolCallStartEvent) context.Context {
	// H5: parent the tool span under OUR OWN step span specifically,
	// resolved by CallID — mirrors TS's onToolExecutionStart
	// (legacy-open-telemetry.ts), which requires state.stepContext exactly
	// (no root fallback: `if (!state?.stepContext) return;`) rather than
	// trace.SpanFromContext(ctx) (which — with two integrations registered —
	// could return the other integration's "current" span).
	var span trace.Span
	if e.CallID != "" {
		st := legacyLoadedState(i.stateKey(e.CallID))
		if st == nil {
			return ctx
		}
		st.mu.Lock()
		span = st.stepSpan
		st.mu.Unlock()
		if span == nil || !span.IsRecording() {
			return ctx
		}
	} else {
		span = trace.SpanFromContext(ctx)
		if !span.IsRecording() {
			return ctx
		}
	}
	tracer := legacyChildTracer(i.stateKey(e.CallID), span)
	ctx, child := tracer.Start(trace.ContextWithSpan(ctx, span), "ai.toolCall")
	if attrs := customSpanAttributes(ctx, i.enrichSpan, e.Settings, EnrichSpanOptions{
		SpanType: SpanTypeTool,
		CallID:   e.ToolCallID,
	}); len(attrs) > 0 {
		child.SetAttributes(attrs...)
	}
	functionID := ""
	if e.Settings != nil {
		functionID = e.Settings.FunctionID
	}
	child.SetAttributes(legacyOperationNameAttrs("ai.toolCall", functionID)...)
	child.SetAttributes(
		attribute.String("ai.toolCall.name", e.ToolName),
		attribute.String("ai.toolCall.id", e.ToolCallID),
	)
	// ai.toolCall.args is output-gated in TS (`output: () => ...`), not
	// input-gated — the model's tool-call arguments are treated as part of
	// the generation's output.
	if e.Settings.ShouldRecordOutputs() && e.Args != nil {
		if b, err := jsonstr.Marshal(orderedToolInput(e.Args, e.ArgsText)); err == nil {
			child.SetAttributes(attribute.String("ai.toolCall.args", string(b)))
		}
	}
	// Runtime context attrs on tool call spans (0651c5f): reuse the root
	// span's already-flattened ai.settings.context.* attrs (TS filters
	// state.baseTelemetryAttributes), since TelemetryToolCallStartEvent
	// carries no RuntimeContext of its own. The call state holds this
	// integration's own; ctx holds only the last integration's.
	var runtimeCtxAttrs []attribute.KeyValue
	if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
		st.mu.Lock()
		runtimeCtxAttrs = st.runtimeCtxAttrs
		st.mu.Unlock()
	} else {
		runtimeCtxAttrs, _ = ctx.Value(runtimeContextAttrsKey{}).([]attribute.KeyValue)
	}
	child.SetAttributes(runtimeCtxAttrs...)
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			st.toolSpans.set(e.ToolCallID, child)
			st.mu.Unlock()
		}
	}
	return ctx
}

// OnToolExecutionEnd ends the tool execution child span, mirroring TS's
// onToolExecutionEnd: a successful call records ai.toolCall.result
// (output-gated, JSON-encoded), a failed one records the error on the span
// instead. No duration attribute is recorded (TS legacy-open-telemetry.ts
// 741-771 has none).
func (i LegacyOpenTelemetry) OnToolExecutionEnd(ctx context.Context, e TelemetryToolCallFinishEvent) {
	// H5: look up OUR OWN tool span by (CallID, ToolCallID) instead of
	// trace.SpanFromContext(ctx). TS returns when there is no such span
	// (`if (!toolSpanEntry) return;`): the span in ctx may belong to another
	// integration or to the caller.
	var span trace.Span
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			span = st.toolSpans.take(e.ToolCallID)
			st.mu.Unlock()
		}
		if span == nil {
			return
		}
	} else {
		span = trace.SpanFromContext(ctx)
	}
	if !span.IsRecording() {
		return
	}
	if e.Error != nil {
		legacyRecordSpanError(span, e.Error)
	} else if e.Settings.ShouldRecordOutputs() && e.Result != nil {
		if b, err := jsonstr.Marshal(e.Result); err == nil {
			span.SetAttributes(attribute.String("ai.toolCall.result", string(b)))
		}
	}
	span.End()
}

// OnToolCallStart is the previous Go name for OnToolExecutionStart.
//
// Deprecated: use OnToolExecutionStart.
func (i LegacyOpenTelemetry) OnToolCallStart(ctx context.Context, e TelemetryToolCallStartEvent) context.Context {
	return i.OnToolExecutionStart(ctx, e)
}

// OnToolCallFinish is the previous Go name for OnToolExecutionEnd.
//
// Deprecated: use OnToolExecutionEnd.
func (i LegacyOpenTelemetry) OnToolCallFinish(ctx context.Context, e TelemetryToolCallFinishEvent) {
	i.OnToolExecutionEnd(ctx, e)
}

func (i LegacyOpenTelemetry) OnChunk(_ context.Context, _ TelemetryChunkEvent) {}

// legacyToolCallsJSON JSON-encodes tool calls as TS's onStepEnd/onGenerateEnd
// `event.toolCalls.map(tc => ({toolCallId, toolName, input}))`.
func legacyToolCallsJSON(toolCalls []types.ToolCall) (string, bool) {
	if len(toolCalls) == 0 {
		return "", false
	}
	type toolCallEntry struct {
		ToolCallID string      `json:"toolCallId"`
		ToolName   string      `json:"toolName"`
		Input      interface{} `json:"input"`
	}
	entries := make([]toolCallEntry, len(toolCalls))
	for i, tc := range toolCalls {
		entries[i] = toolCallEntry{ToolCallID: tc.ID, ToolName: tc.ToolName, Input: orderedToolInput(tc.Arguments, tc.RawArguments)}
	}
	b, err := jsonstr.Marshal(entries)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// rankingJSONEach JSON-encodes each ranking entry as TS
// `event.ranking.map(r => JSON.stringify(r))`, whose entries are
// `{index, relevanceScore}`. types.RerankItem has no JSON tags, so marshaling
// it directly would write {"Index":..,"RelevanceScore":..}.
func rankingJSONEach(ranking []types.RerankItem) []string {
	type rankingEntry struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevanceScore"`
	}
	entries := make([]rankingEntry, len(ranking))
	for i, r := range ranking {
		entries[i] = rankingEntry{Index: r.Index, RelevanceScore: r.RelevanceScore}
	}
	return jsonStringifyEach(entries)
}

// legacyFilesJSON JSON-encodes generated files as TS's
// `event.files.map(f => ({type: 'file', mediaType, data: f.base64}))`.
func legacyFilesJSON(files []types.GeneratedFileContent) (string, bool) {
	if len(files) == 0 {
		return "", false
	}
	type fileEntry struct {
		Type      string `json:"type"`
		MediaType string `json:"mediaType"`
		Data      string `json:"data"`
	}
	entries := make([]fileEntry, len(files))
	for i, f := range files {
		entries[i] = fileEntry{Type: "file", MediaType: f.MediaType, Data: generatedFileBase64(f)}
	}
	b, err := jsonstr.Marshal(entries)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// legacyFullUsageAttrs builds the ai.usage.* attribute set TS's onStepEnd/
// onGenerateEnd (legacy-open-telemetry.ts) emit for generateText/streamText:
// inputTokens/outputTokens/totalTokens/reasoningTokens/cachedInputTokens plus
// the detailed inputTokenDetails.*/outputTokenDetails.* breakdown. No
// gen_ai.* attributes are included — callers add those separately where TS
// does (OnStepEnd only; the root OnEnd never dual-emits gen_ai.usage.*, H3
// follow-up 3).
func legacyFullUsageAttrs(u TelemetryUsage) []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if u.InputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.inputTokens", *u.InputTokens))
	}
	if u.OutputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.outputTokens", *u.OutputTokens))
	}
	if u.TotalTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.totalTokens", *u.TotalTokens))
	}
	if u.ReasoningTokens != nil {
		attrs = append(attrs,
			attribute.Int64("ai.usage.reasoningTokens", *u.ReasoningTokens),
			attribute.Int64("ai.usage.outputTokenDetails.reasoningTokens", *u.ReasoningTokens),
		)
	}
	if u.CacheReadInputTokens != nil {
		attrs = append(attrs,
			attribute.Int64("ai.usage.cachedInputTokens", *u.CacheReadInputTokens),
			attribute.Int64("ai.usage.inputTokenDetails.cacheReadTokens", *u.CacheReadInputTokens),
		)
	}
	if u.CacheCreationInputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.inputTokenDetails.cacheWriteTokens", *u.CacheCreationInputTokens))
	}
	if u.NoCacheInputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.inputTokenDetails.noCacheTokens", *u.NoCacheInputTokens))
	}
	if u.OutputTextTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.outputTokenDetails.textTokens", *u.OutputTextTokens))
	}
	return attrs
}

// legacyObjectUsageAttrs builds the smaller ai.usage.* set TS's
// onObjectStepEnd/onObjectOperationEnd emit for generateObject/streamObject:
// inputTokens/outputTokens/totalTokens/reasoningTokens/cachedInputTokens
// only — no inputTokenDetails.*/outputTokenDetails.* breakdown.
func legacyObjectUsageAttrs(u TelemetryUsage) []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if u.InputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.inputTokens", *u.InputTokens))
	}
	if u.OutputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.outputTokens", *u.OutputTokens))
	}
	if u.TotalTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.totalTokens", *u.TotalTokens))
	}
	if u.ReasoningTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.reasoningTokens", *u.ReasoningTokens))
	}
	if u.CacheReadInputTokens != nil {
		attrs = append(attrs, attribute.Int64("ai.usage.cachedInputTokens", *u.CacheReadInputTokens))
	}
	return attrs
}

// isLegacyObjectOperation reports whether operationType is generateObject or
// streamObject, the operations that use the deprecated-but-still-dispatched
// onObjectStepStart/onObjectStepEnd/onObjectOperationEnd attribute shapes.
func isLegacyObjectOperation(operationType string) bool {
	return operationType == "ai.generateObject" || operationType == "ai.streamObject"
}

// OnStepEnd records step-level OTel attributes on the child step span created
// by OnStepStart and ends the span. Mirrors the TS SDK's onStepEnd
// (generateText/streamText) and, for generateObject/streamObject, the
// deprecated-but-still-dispatched onObjectStepEnd — a materially different
// shape (ai.response.object instead of text/reasoning/toolCalls/files, and
// the smaller legacyObjectUsageAttrs usage set), matching TS's dispatch on
// state.operationId (H3 follow-up 3).
func (i LegacyOpenTelemetry) OnStepEnd(ctx context.Context, e TelemetryStepEndEvent) {
	stepSpan, ok := i.stepSpanFor(ctx, e.CallID)
	if !ok || !stepSpan.IsRecording() {
		return
	}
	if e.FinishReason == string(types.FinishReasonError) {
		stepSpan.SetStatus(codes.Error, "")
	}
	recordOutputs := e.Settings.ShouldRecordOutputs()

	// TS drops an undefined finish reason (selectAttributes).
	if e.FinishReason != "" {
		stepSpan.SetAttributes(attribute.String("ai.response.finishReason", e.FinishReason))
	}

	// TS onStepEnd shapes the span by the root's operation (state.operationId).
	stepOp := legacyStepOperation(i.stateKey(e.CallID), e.OperationType)
	if isLegacyObjectOperation(stepOp) {
		// onObjectStepEnd: ai.response.object (re-parsed/re-stringified JSON
		// text, falling back to the raw text on parse failure, mirroring TS's
		// try/catch), no reasoning/toolCalls/files. Empty text is recorded as
		// "" (JSON.parse throws, so TS records the raw text).
		if recordOutputs {
			// JSON.stringify(JSON.parse(text)) keeps the model's key order.
			objectAttr := e.Text
			if tree, ok := jsonorder.Parse([]byte(e.Text)); ok {
				objectAttr = jsonorder.Stringify(tree)
				if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
					st.mu.Lock()
					st.objectHint = tree
					st.mu.Unlock()
				}
			}
			stepSpan.SetAttributes(attribute.String("ai.response.object", objectAttr))
		}
		// onObjectStepEnd sets ai.stream.msToFirstChunk directly (bypassing
		// the recordOutputs-gated attribute set entirely, like TS) and adds
		// an "ai.stream.firstChunk" span event, only when the step actually
		// streamed a first chunk — always nil for non-streaming
		// generateObject, matching TS's `msToFirstChunk: undefined` there.
		if e.Performance.TimeToFirstOutputMs != nil {
			ms := *e.Performance.TimeToFirstOutputMs
			stepSpan.SetAttributes(attribute.Int64("ai.stream.msToFirstChunk", ms))
			stepSpan.AddEvent("ai.stream.firstChunk", trace.WithAttributes(
				attribute.Int64("ai.stream.msToFirstChunk", ms),
			))
		}
	} else {
		// TS records ai.response.text even when it is empty (a tool-call-only
		// step): selectAttributes only drops null/undefined.
		if recordOutputs {
			stepSpan.SetAttributes(attribute.String("ai.response.text", e.Text))
		}
		// TS: event.reasoning.length > 0 ? joined text : undefined (reasoning
		// holds the reasoning file parts too).
		if recordOutputs && (e.Reasoning != "" || len(e.ReasoningParts) > 0 || len(e.ReasoningFiles) > 0) {
			stepSpan.SetAttributes(attribute.String("ai.response.reasoning", e.Reasoning))
		}
		if recordOutputs {
			if s, ok := legacyToolCallsJSON(e.ToolCalls); ok {
				stepSpan.SetAttributes(attribute.String("ai.response.toolCalls", s))
			}
			if s, ok := legacyFilesJSON(e.Files); ok {
				stepSpan.SetAttributes(attribute.String("ai.response.files", s))
			}
		}
		// ai.response.msToFirstChunk/msToFinish/avgOutputTokensPerSecond and
		// the matching "ai.stream.firstChunk"/"ai.stream.finish" span events
		// are ai.streamText-only (TS's onStepEnd `isStreamText` gate) and,
		// like the msTo* fields above, are plain values in TS's
		// selectAttributes call, not {output: ...} — so they're never gated
		// by recordOutputs.
		isStreamText := stepOp == "ai.streamText"
		if isStreamText {
			if e.Performance.TimeToFirstOutputMs != nil {
				ms := *e.Performance.TimeToFirstOutputMs
				stepSpan.SetAttributes(attribute.Int64("ai.response.msToFirstChunk", ms))
				stepSpan.AddEvent("ai.stream.firstChunk", trace.WithAttributes(
					attribute.Int64("ai.response.msToFirstChunk", ms),
				))
			}
			stepSpan.SetAttributes(
				attribute.Int64("ai.response.msToFinish", e.Performance.ResponseTimeMs),
			)
			// ai.response.avgOutputTokensPerSecond goes through selectAttributes
			// (sanitizeAttributeValue drops NaN) as a regular attribute, but
			// TS's addEvent call below bypasses selectAttributes entirely, so
			// the event attribute is NOT NaN-filtered — pass the raw value,
			// matching TS exactly.
			stepSpan.SetAttributes(setFiniteFloat64(nil, "ai.response.avgOutputTokensPerSecond", e.Performance.EffectiveOutputTokensPerSecond)...)
			stepSpan.AddEvent("ai.stream.finish", trace.WithAttributes(
				attribute.Int64("ai.response.msToFinish", e.Performance.ResponseTimeMs),
				jsNumberAttr("ai.response.avgOutputTokensPerSecond", e.Performance.EffectiveOutputTokensPerSecond),
			))
		}
	}

	if e.ResponseID != "" {
		stepSpan.SetAttributes(
			attribute.String("ai.response.id", e.ResponseID),
			attribute.String("gen_ai.response.id", e.ResponseID),
		)
	}
	if e.ResponseModelID != "" {
		stepSpan.SetAttributes(
			attribute.String("ai.response.model", e.ResponseModelID),
			attribute.String("gen_ai.response.model", e.ResponseModelID),
		)
	}
	if !e.ResponseTimestamp.IsZero() {
		// TS response.timestamp.toISOString(), expanded years included.
		if iso, ok := jsdate.ISOString(e.ResponseTimestamp); ok {
			stepSpan.SetAttributes(attribute.String("ai.response.timestamp", iso))
		}
	}
	if e.ProviderMetadata != nil {
		if b, err := jsonstr.Marshal(e.ProviderMetadata); err == nil {
			stepSpan.SetAttributes(attribute.String("ai.response.providerMetadata", string(b)))
		}
	}

	stepSpan.SetAttributes(finishReasonsAttrs(e.FinishReason)...)
	if e.Usage.InputTokens != nil {
		stepSpan.SetAttributes(attribute.Int64("gen_ai.usage.input_tokens", *e.Usage.InputTokens))
	}
	if e.Usage.OutputTokens != nil {
		stepSpan.SetAttributes(attribute.Int64("gen_ai.usage.output_tokens", *e.Usage.OutputTokens))
	}

	if isLegacyObjectOperation(stepOp) {
		stepSpan.SetAttributes(legacyObjectUsageAttrs(e.Usage)...)
	} else {
		stepSpan.SetAttributes(legacyFullUsageAttrs(e.Usage)...)
	}

	stepSpan.End()
	// H5: clear the recorded step span so OnAbort/OnError (which also close
	// state.stepSpan if it's still set, mirroring TS's onAbort/onError) don't
	// try to end it a second time.
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			if st.stepSpan == stepSpan {
				st.stepSpan = nil
			}
			st.mu.Unlock()
		}
	}
}

// OnStepError closes an in-flight step span when the provider call itself
// failed (doGenerate/doStream returned an error), so no OnStepEnd will ever
// fire for it — H4 item 2's "span leak on provider error" fix. Callers pass
// the most deeply-nested ctx available at the failure site (typically the
// ctx returned by FireOnLanguageModelCallStart), so ctx.Value(stepSpanKey{})
// still resolves via ctx's ancestor chain regardless of what other
// integrations layered on top of it afterward — unlike trace.SpanFromContext
// (used by OnError/OnEnd for the root span), a typed context key lookup is
// safe to call with a nested ctx without risk of touching another
// integration's span. Mirrors TS onError's `if (state.stepSpan) {
// recordSpanError(...); state.stepSpan.end(); }` when e.Error is set, or
// onAbort's `state.stepSpan.end()` (no error status) when it's nil.
func (i LegacyOpenTelemetry) OnStepError(ctx context.Context, e TelemetryErrorEvent) {
	stepSpan, ok := i.stepSpanFor(ctx, e.CallID)
	if !ok || !stepSpan.IsRecording() {
		return
	}
	if e.Error != nil {
		legacyRecordSpanError(stepSpan, e.Error)
	}
	stepSpan.End()
	if e.CallID != "" {
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			if st.stepSpan == stepSpan {
				st.stepSpan = nil
			}
			st.mu.Unlock()
		}
	}
}

// OnEnd sets output attributes on the root span and ends it. Dispatches on
// e.OperationType to reproduce TS's per-operation onEnd shape
// (onGenerateEnd / onObjectOperationEnd / onEmbedOperationEnd /
// onRerankOperationEnd in legacy-open-telemetry.ts), which differ
// materially: only generateText/streamText gets ai.response.text/reasoning/
// toolCalls/files and the full usage breakdown; generateObject/streamObject
// gets ai.response.object and a reduced usage set; embed/embedMany gets only
// ai.embedding(s); rerank gets nothing beyond finishReason (H3 follow-up 3).
// gen_ai.usage.* is never dual-emitted here (H1 already dropped
// gen_ai.system/gen_ai.request.model from the root span for the same
// reason: TS's onXEnd methods never set gen_ai.* on the root span at all).
func (i LegacyOpenTelemetry) OnEnd(ctx context.Context, e TelemetryFinishEvent) {
	// The end is terminal for the call: its state goes even when no span is
	// recording, so a late event cannot leave an entry behind.
	defer legacyDeleteState(i.stateKey(e.CallID))
	// H5: resolve OUR OWN root span by CallID instead of
	// trace.SpanFromContext(ctx), which — with a second integration also
	// registered — would silently resolve to that other integration's span
	// and leave ours never ended.
	span := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !span.IsRecording() {
		return
	}
	if e.FinishReason == string(types.FinishReasonError) {
		span.SetStatus(codes.Error, "")
	}
	recordOutputs := e.Settings.ShouldRecordOutputs()

	switch e.OperationType {
	case "ai.embed", "ai.embedMany":
		i.legacyOnEmbedOperationEnd(span, e, recordOutputs)
	case "ai.rerank":
		// TS onRerankOperationEnd sets nothing beyond ending the span.
	case "ai.generateObject", "ai.streamObject":
		var hint interface{}
		if st := legacyLoadedState(i.stateKey(e.CallID)); st != nil {
			st.mu.Lock()
			hint = st.objectHint
			st.mu.Unlock()
		}
		i.legacyOnObjectOperationEnd(span, e, recordOutputs, hint)
	case "ai.generateSpeech", "ai.transcribe", "ai.streamTranscribe":
		recordInputs := e.Settings.ShouldRecordInputs()
		i.legacyOnAudioOperationEnd(span, e, recordInputs, recordOutputs)
	default:
		i.legacyOnGenerateEnd(span, e, recordOutputs)
	}
	span.End()
	legacyDeleteState(i.stateKey(e.CallID))
}

// legacyOnAudioOperationEnd mirrors TS's onAudioOperationEnd
// (legacy-open-telemetry.ts): ai.request.audio.* for the transcribe input
// audio, ai.response.text for the transcript, ai.response.audio.* for the
// generateSpeech output audio, and ai.response.usage/providerMetadata, all
// output-gated except ai.request.audio.* which stays input-gated via the
// event already being nil when RecordInputs is false (callers only
// populate AudioByteLength/AudioMediaType when safe to record).
func (i LegacyOpenTelemetry) legacyOnAudioOperationEnd(span trace.Span, e TelemetryFinishEvent, recordInputs, recordOutputs bool) {
	isSpeech := e.OperationType == "ai.generateSpeech"
	if !isSpeech && recordInputs {
		if e.AudioByteLength != nil {
			span.SetAttributes(attribute.Int64("ai.request.audio.size", *e.AudioByteLength))
		}
		if e.AudioMediaType != "" {
			span.SetAttributes(attribute.String("ai.request.audio.mediaType", e.AudioMediaType))
		}
	}
	if recordOutputs {
		// TS: 'segments' in event ? {output: () => event.text} : undefined, so a
		// transcription records its text even when empty.
		if !isSpeech {
			span.SetAttributes(attribute.String("ai.response.text", e.Text))
		}
		if isSpeech {
			if e.AudioByteLength != nil {
				span.SetAttributes(attribute.Int64("ai.response.audio.size", *e.AudioByteLength))
			}
			if e.AudioMediaType != "" {
				span.SetAttributes(attribute.String("ai.response.audio.mediaType", e.AudioMediaType))
			}
			if e.AudioFormat != "" {
				span.SetAttributes(attribute.String("ai.response.audio.format", e.AudioFormat))
			}
		}
	}
	if attrs := getProviderUsageAttributes(e.ProviderUsage, "ai.usage"); len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
	if e.ProviderUsage != nil {
		if b, err := jsonstr.Marshal(e.ProviderUsage); err == nil {
			span.SetAttributes(attribute.String("ai.response.usage", string(b)))
		}
	}
	if e.ProviderMetadata != nil {
		if b, err := jsonstr.Marshal(e.ProviderMetadata); err == nil {
			span.SetAttributes(attribute.String("ai.response.providerMetadata", string(b)))
		}
	}
}

// JoinReasoning is the value of the legacy ai.response.reasoning attribute:
// the reasoning parts' text joined with "\n" (TS legacy-open-telemetry.ts),
// unlike StepResult.ReasoningText, which concatenates with no separator
// (asReasoningText). Empty for no parts.
func JoinReasoning(parts []types.ReasoningContent) string {
	texts := make([]string, len(parts))
	for i, part := range parts {
		texts[i] = part.Text
	}
	return strings.Join(texts, "\n")
}

// legacyOnGenerateEnd mirrors TS's onGenerateEnd (generateText/streamText).
func (i LegacyOpenTelemetry) legacyOnGenerateEnd(span trace.Span, e TelemetryFinishEvent, recordOutputs bool) {
	if e.FinishReason != "" {
		span.SetAttributes(attribute.String("ai.response.finishReason", e.FinishReason))
	}
	if recordOutputs {
		// Empty text is recorded too (TS `event.text ?? undefined`).
		span.SetAttributes(attribute.String("ai.response.text", e.Text))
		// TS: finalStep.reasoning.length > 0 ? joined text : undefined.
		if e.Reasoning != "" || len(e.ReasoningParts) > 0 || len(e.ReasoningFiles) > 0 {
			span.SetAttributes(attribute.String("ai.response.reasoning", e.Reasoning))
		}
		if s, ok := legacyToolCallsJSON(e.ToolCalls); ok {
			span.SetAttributes(attribute.String("ai.response.toolCalls", s))
		}
		if s, ok := legacyFilesJSON(e.Files); ok {
			span.SetAttributes(attribute.String("ai.response.files", s))
		}
	}
	if e.ProviderMetadata != nil {
		if b, err := jsonstr.Marshal(e.ProviderMetadata); err == nil {
			span.SetAttributes(attribute.String("ai.response.providerMetadata", string(b)))
		}
	}
	span.SetAttributes(legacyFullUsageAttrs(e.Usage)...)
}

// legacyOnObjectOperationEnd mirrors TS's onObjectOperationEnd
// (generateObject/streamObject): ai.response.object instead of text, and the
// smaller legacyObjectUsageAttrs usage set.
//
// hint is the last object step's ordered parse: a Go map object is written
// in the model's key order (TS JSON.stringify(event.object)); a
// json.RawMessage or ordered object keeps its own order.
func (i LegacyOpenTelemetry) legacyOnObjectOperationEnd(span trace.Span, e TelemetryFinishEvent, recordOutputs bool, hint interface{}) {
	if e.FinishReason != "" {
		span.SetAttributes(attribute.String("ai.response.finishReason", e.FinishReason))
	}
	if recordOutputs && e.Object != nil {
		obj := e.Object
		if _, ordered := jsonorder.Normalize(obj); !ordered && hint != nil {
			obj = jsonorder.Hinted{V: obj, Hint: hint}
		}
		if b, err := jsonstr.Marshal(obj); err == nil {
			span.SetAttributes(attribute.String("ai.response.object", string(b)))
		}
	}
	if e.ProviderMetadata != nil {
		if b, err := jsonstr.Marshal(e.ProviderMetadata); err == nil {
			span.SetAttributes(attribute.String("ai.response.providerMetadata", string(b)))
		}
	}
	span.SetAttributes(legacyObjectUsageAttrs(e.Usage)...)
}

// legacyOnEmbedOperationEnd mirrors TS's onEmbedOperationEnd: ai.embedding
// (ai.embed) or ai.embeddings (ai.embedMany) output-gated, plus
// ai.usage.tokens which — like the nested doEmbed span's copy — is a plain
// value in TS (not {output: ...}), so it is set unconditionally (subject
// only to telemetry being enabled, not recordOutputs). No finishReason.
func (i LegacyOpenTelemetry) legacyOnEmbedOperationEnd(span trace.Span, e TelemetryFinishEvent, recordOutputs bool) {
	if e.Usage.TotalTokens != nil {
		span.SetAttributes(attribute.Int64("ai.usage.tokens", *e.Usage.TotalTokens))
	}
	if !recordOutputs || e.Embedding == nil {
		return
	}
	switch v := e.Embedding.(type) {
	case [][]float64:
		if len(v) > 0 {
			span.SetAttributes(attribute.StringSlice("ai.embeddings", jsonStringifyEach(v)))
		}
	case []float64:
		if b, err := jsonstr.Marshal(v); err == nil {
			span.SetAttributes(attribute.String("ai.embedding", string(b)))
		}
	}
}

// OnFinish is a deprecated compatibility alias for OnEnd.
func (i LegacyOpenTelemetry) OnFinish(ctx context.Context, e TelemetryFinishEvent) {
	i.OnEnd(ctx, e)
}

// OnError records the error on the call's still-open child spans and the
// root span and ends them, in TS onError order (closeOpenChildSpans). The
// nested "ai.decide.doDecide" span is closed here too, since
// OnDecisionModelCallEnd is never notified on an error path (decide.ts
// notifies onDecisionModelCallEnd only on success).
func (i LegacyOpenTelemetry) OnError(ctx context.Context, e TelemetryErrorEvent) {
	// Terminal for the call (also when it arrives after OnEnd, as for a
	// generateText output parse failure): never leave state behind.
	defer legacyDeleteState(i.stateKey(e.CallID))
	spanErr := errorEventSpanError(e.Error)
	i.closeOpenChildSpans(e.CallID, spanErr)
	span := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !span.IsRecording() {
		return
	}
	legacyRecordSpanError(span, spanErr)
	span.End()
	legacyDeleteState(i.stateKey(e.CallID))
}

// OnAbort ends the call's still-open child spans (LegacyOpenTelemetry has no
// chat span of its own, unlike GenAI's OpenTelemetry) and then the root span,
// with plain .end() calls and no abort reason, in TS onAbort order
// (closeOpenChildSpans). H5: all are resolved by CallID from our own state
// (never trace.SpanFromContext(ctx)/ctx.Value(stepSpanKey{}) alone), so this
// closes the right spans even when another integration is also registered.
func (i LegacyOpenTelemetry) OnAbort(ctx context.Context, e TelemetryAbortEvent) {
	defer legacyDeleteState(i.stateKey(e.CallID))
	i.closeOpenChildSpans(e.CallID, nil)
	if e.CallID == "" {
		if stepSpan, ok := ctx.Value(stepSpanKey{}).(trace.Span); ok && stepSpan.IsRecording() {
			stepSpan.End()
		}
	}
	span := legacyRootSpanFor(i.stateKey(e.CallID), ctx)
	if !span.IsRecording() {
		return
	}
	span.End()
	legacyDeleteState(i.stateKey(e.CallID))
}

// closeOpenChildSpans ends callID's still-open child spans in the order TS
// legacy onAbort ends them: the tool spans (in start order, TS
// `state.toolSpans.values()`), the step span, the embedding spans (in start
// order), the rerank span and the decision span. A non-nil err is recorded
// on each first (onError). TS legacy onError leaves tool spans open; Go ends
// them first, with the error, so they are not leaked. Without a CallID none
// is known.
func (i LegacyOpenTelemetry) closeOpenChildSpans(callID string, err error) {
	if callID == "" {
		return
	}
	end := func(span trace.Span) {
		if span == nil || !span.IsRecording() {
			return
		}
		if err != nil {
			legacyRecordSpanError(span, err)
		}
		span.End()
	}
	key := i.stateKey(callID)
	var stepSpan, rerankSpan trace.Span
	var toolSpans, embedSpans []trace.Span
	var embedKeys []string
	if st := legacyLoadedState(key); st != nil {
		st.mu.Lock()
		stepSpan, st.stepSpan = st.stepSpan, nil
		rerankSpan, st.rerankSpan = st.rerankSpan, nil
		toolSpans = st.toolSpans.drain()
		embedKeys, embedSpans = st.embedSpans.drainKeyed()
		st.mu.Unlock()
	}
	// The embedding and rerank spans are also stored in otelModelCallSpans
	// (OnEmbedStart/OnRerankStart); drop those entries with them so a call
	// whose OnEmbedEnd/OnRerankEnd never fires leaves nothing behind.
	for _, embedCallID := range embedKeys {
		otelModelCallSpans.Delete(otelSpanKey("embedding", i.stateKey(modelCallID(embedCallID, callID))))
	}
	otelModelCallSpans.Delete(otelSpanKey("reranking", key))
	for _, span := range toolSpans {
		end(span)
	}
	end(stepSpan)
	for _, span := range embedSpans {
		end(span)
	}
	end(rerankSpan)
	if value, ok := otelModelCallSpans.LoadAndDelete(otelSpanKey("decision", key)); ok {
		if entry, ok := value.(otelSpanEntry); ok {
			end(entry.span)
		}
	}
}

// ExecuteLanguageModelCall runs the provider call with the call's open step
// span (ai.<op>.doGenerate / doStream) as the active span, so
// auto-instrumented provider requests become its children (TS
// LegacyOpenTelemetry.executeLanguageModelCall). Without an open step span
// for the call it runs execute unchanged.
func (i LegacyOpenTelemetry) ExecuteLanguageModelCall(
	ctx context.Context,
	e LanguageModelCallStartEvent,
	execute func(context.Context) (interface{}, error),
) (interface{}, error) {
	if e.CallID != "" {
		if span, ok := i.stepSpanFor(ctx, e.CallID); ok && span != nil {
			ctx = trace.ContextWithSpan(ctx, span)
		}
	}
	return execute(ctx)
}

var _ LanguageModelCallExecutor = LegacyOpenTelemetry{}

// ExecuteTool delegates directly to execute. Nested span support can be added here.
func (i LegacyOpenTelemetry) ExecuteTool(
	ctx context.Context,
	_ string,
	args map[string]interface{},
	execute func(context.Context, map[string]interface{}) (interface{}, error),
) (interface{}, error) {
	return execute(ctx, args)
}

// ---------------------------------------------------------------------------
// Registry — slice-based for composite fan-out (Gap 2)
// ---------------------------------------------------------------------------

var (
	mu           sync.RWMutex
	integrations []TelemetryIntegration
)

// RegisterTelemetryIntegration appends integrations to the global registry,
// in order (TS registerTelemetry(...integrations)). A call with no
// integrations changes nothing. Passing only NoopTelemetryIntegration{}
// resets to the quiet default for backward compatibility with older tests and
// examples. Safe to call concurrently with fire functions.
func RegisterTelemetryIntegration(list ...TelemetryIntegration) {
	if len(list) == 0 {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	all := append([]TelemetryIntegration(nil), list...)
	if len(all) == 1 {
		if _, ok := all[0].(NoopTelemetryIntegration); ok {
			integrations = all
			return
		}
		if len(integrations) == 1 {
			if _, ok := integrations[0].(NoopTelemetryIntegration); ok {
				integrations = nil
			}
		}
	}
	integrations = append(integrations, all...)
}

// AddTelemetryIntegration appends i to the list of registered integrations.
// All registered integrations receive every event (fan-out).
// Safe to call concurrently with fire functions.
func AddTelemetryIntegration(i TelemetryIntegration) {
	mu.Lock()
	defer mu.Unlock()
	integrations = append(integrations, i)
}

// HasIntegrations reports whether any non-noop integration is registered.
func HasIntegrations() bool {
	mu.RLock()
	defer mu.RUnlock()
	for _, i := range integrations {
		if _, noop := i.(NoopTelemetryIntegration); !noop {
			return true
		}
	}
	return false
}

// ClearTelemetryIntegrations removes all registered integrations.
// After this call, telemetry events are silently discarded.
func ClearTelemetryIntegrations() {
	mu.Lock()
	defer mu.Unlock()
	integrations = nil
}

// GetTelemetryIntegration returns the first registered integration, or
// NoopTelemetryIntegration if none has been registered.
// Provided for backward compatibility; prefer the Fire* functions.
func GetTelemetryIntegration() TelemetryIntegration {
	mu.RLock()
	defer mu.RUnlock()
	if len(integrations) == 0 {
		return NoopTelemetryIntegration{}
	}
	return integrations[0]
}

// snapshot returns a copy of the integrations slice under read-lock.
func snapshot() []TelemetryIntegration {
	mu.RLock()
	defer mu.RUnlock()
	return append([]TelemetryIntegration(nil), integrations...)
}

// snapshotFor resolves the integrations of one call: per-call Integrations
// when non-nil (an empty slice means none, as TS `integrations: []`), else
// the global ones (TS `telemetry?.integrations != null ? ... : globals`).
func snapshotFor(settings *Settings) []TelemetryIntegration {
	if settings != nil && settings.Integrations != nil {
		return append([]TelemetryIntegration(nil), settings.Integrations...)
	}
	return snapshot()
}

func telemetryDisabled(settings *Settings) bool {
	return !Enabled(settings)
}

// ---------------------------------------------------------------------------
// Fire functions — fan-out to all registered integrations
// ---------------------------------------------------------------------------

// Every integration callback runs through guard.CallIsolated. TS
// mergeCallbacks ignores errors thrown by an integration (Promise.allSettled),
// so a panicking integration must not fail the generation it observes, and a
// runtime.Goexit in one must not end the goroutine that fires the event.

// FireOnStart calls OnStart on every registered integration.
//
// H5: every integration is given the SAME base ctx (not the previous
// integration's result), matching TS's per-integration onStart — each of
// TS's LegacyOpenTelemetry/OpenTelemetry independently computes its root
// span's parent from `context.active()` (the ambient context at the time
// FireOnStart was called), never from another integration's just-created
// span. If ctx were threaded through the loop instead, the second
// integration's tracer.Start call would nest its root span as a CHILD of the
// first integration's root span (wrong: TS's root spans are siblings), and —
// since OTel's trace.SpanFromContext only ever resolves the single "current"
// span — later OnEnd/OnError/OnAbort calls could only ever find the LAST
// integration's span, leaking every other integration's root span. Each
// integration now resolves its OWN root/step/tool spans from its own
// callId-keyed state (see legacyCallState / genAICallState) rather than
// trace.SpanFromContext(ctx), so which integration's span ends up as ctx's
// "current" span here no longer affects correctness — only which
// integration's span becomes the ambient parent for any real (non-telemetry)
// auto-instrumented provider HTTP spans. The last-processed integration's
// returned ctx is used for that; with a single integration registered this
// is byte-for-byte the previous behavior.
func FireOnStart(ctx context.Context, e TelemetryStartEvent) context.Context {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return ctx
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnStart, e)
	result := ctx
	for _, i := range snapshotFor(e.Settings) {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { result = i.OnStart(ctx, e) }, nil)
	}
	return result
}

// FireOnStepStart calls OnStepStart on every registered integration, threading
// the returned context through the chain so each integration can inject step spans.
func FireOnStepStart(ctx context.Context, e TelemetryStepStartEvent) context.Context {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return ctx
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnStepStart, e)
	for _, i := range snapshotFor(e.Settings) {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { ctx = i.OnStepStart(ctx, e) }, nil)
	}
	return ctx
}

// FireOnLanguageModelCallStart publishes and fans out a model-call start event.
// FireOnLanguageModelCallStart calls OnLanguageModelCallStart on every
// registered integration that implements it, threading ctx through each call
// so an integration (e.g. the OTel one) can embed a model-call span in the
// returned ctx. The caller should use the returned ctx for the actual
// provider call (594029e), so provider HTTP spans become children of it.
func FireOnLanguageModelCallStart(ctx context.Context, e LanguageModelCallStartEvent) context.Context {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return ctx
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnLanguageModelCallStart, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(languageModelCallStartHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { ctx = handler.OnLanguageModelCallStart(ctx, e) }, nil)
		}
	}
	return ctx
}

// FireOnLanguageModelCallEnd publishes and fans out a model-call end event.
func FireOnLanguageModelCallEnd(ctx context.Context, e LanguageModelCallEndEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnLanguageModelCallEnd, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(languageModelCallEndHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnLanguageModelCallEnd(ctx, e) }, nil)
		}
	}
}

// FireOnEmbedStart publishes and fans out an embedding model-call start event.
func FireOnEmbedStart(ctx context.Context, e EmbeddingModelCallStartEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnEmbedStart, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(embedStartHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnEmbedStart(ctx, e) }, nil)
		}
	}
}

// FireOnEmbedEnd publishes and fans out an embedding model-call end event.
func FireOnEmbedEnd(ctx context.Context, e EmbeddingModelCallEndEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnEmbedEnd, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(embedEndHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnEmbedEnd(ctx, e) }, nil)
			continue
		}
		if handler, ok := integration.(embedFinishHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnEmbedFinish(ctx, e) }, nil)
		}
	}
}

// FireOnEmbedFinish publishes and fans out an embedding model-call finish event.
//
// Deprecated: use FireOnEmbedEnd.
func FireOnEmbedFinish(ctx context.Context, e EmbeddingModelCallEndEvent) {
	FireOnEmbedEnd(ctx, e)
}

// FireOnRerankStart publishes and fans out a reranking model-call start event.
func FireOnRerankStart(ctx context.Context, e RerankingModelCallStartEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnRerankStart, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(rerankStartHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnRerankStart(ctx, e) }, nil)
		}
	}
}

// FireOnRerankEnd publishes and fans out a reranking model-call end event.
func FireOnRerankEnd(ctx context.Context, e RerankingModelCallEndEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnRerankEnd, e)
	for _, integration := range snapshotFor(e.Settings) {
		if handler, ok := integration.(rerankEndHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnRerankEnd(ctx, e) }, nil)
			continue
		}
		if handler, ok := integration.(rerankFinishHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnRerankFinish(ctx, e) }, nil)
		}
	}
}

// FireOnRerankFinish publishes and fans out a reranking model-call finish event.
//
// Deprecated: use FireOnRerankEnd.
func FireOnRerankFinish(ctx context.Context, e RerankingModelCallEndEvent) {
	FireOnRerankEnd(ctx, e)
}

// FireOnToolCallStart calls OnToolExecutionStart on every registered integration,
// threading the returned context through the chain.
func FireOnToolCallStart(ctx context.Context, e TelemetryToolCallStartEvent) context.Context {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return ctx
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnToolExecutionStart, e)
	for _, i := range snapshotFor(e.Settings) {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { ctx = i.OnToolExecutionStart(ctx, e) }, nil)
	}
	return ctx
}

// FireOnToolCallFinish calls OnToolExecutionEnd on every registered integration.
func FireOnToolCallFinish(ctx context.Context, e TelemetryToolCallFinishEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnToolExecutionEnd, e)
	for _, i := range snapshotFor(e.Settings) {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { i.OnToolExecutionEnd(ctx, e) }, nil)
	}
}

// FireOnChunk is retained for source compatibility with older integrations.
// The current TypeScript AI SDK no longer emits telemetry chunk events, so this
// function intentionally does not publish diagnostics or call integrations.
//
// Deprecated: chunk telemetry has been removed.
func FireOnChunk(ctx context.Context, e TelemetryChunkEvent) {
}

// FireOnStepFinish emits a step-end event.
//
// Deprecated: use FireOnStepEnd.
func FireOnStepFinish(ctx context.Context, e TelemetryStepFinishEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnStepEnd, e)
	PublishDiagnostic(ctx, DiagnosticEventOnStepFinish, e)
	// TS mergeCallbacks(onStepEnd, onStepFinish): every integration's
	// OnStepEnd, then the deprecated OnStepFinish handlers, each callback
	// isolated so a panicking OnStepEnd does not skip OnStepFinish.
	integrations := snapshotFor(e.Settings)
	for _, i := range integrations {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { i.OnStepEnd(ctx, e) }, nil)
	}
	for _, i := range integrations {
		if handler, ok := i.(deprecatedStepFinishHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnStepFinish(ctx, e) }, nil)
		}
	}
}

// FireOnStepEnd calls OnStepEnd on every registered integration.
func FireOnStepEnd(ctx context.Context, e TelemetryStepEndEvent) {
	FireOnStepFinish(ctx, e)
}

// FireOnEnd calls OnEnd on every registered integration, falling back to the
// deprecated OnFinish method for older integrations.
func FireOnEnd(ctx context.Context, e TelemetryFinishEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnEnd, e)
	for _, i := range snapshotFor(e.Settings) {
		if handler, ok := i.(endHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { handler.OnEnd(ctx, e) }, nil)
			continue
		}
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { i.OnFinish(ctx, e) }, nil)
	}
}

// FireOnFinish calls OnFinish on every registered integration.
//
// Deprecated: use FireOnEnd.
func FireOnFinish(ctx context.Context, e TelemetryFinishEvent) {
	FireOnEnd(ctx, e)
}

// FireOnError calls OnError on every registered integration.
func FireOnError(ctx context.Context, e TelemetryErrorEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnError, e)
	for _, i := range snapshotFor(e.Settings) {
		_ = guard.CallIsolated(context.Background(), "integration callback", func() { i.OnError(ctx, e) }, nil)
	}
}

// FireOnAbort calls OnAbort on every registered integration.
func FireOnAbort(ctx context.Context, e TelemetryAbortEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnAbort, e)
	for _, i := range snapshotFor(e.Settings) {
		if h, ok := i.(abortHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { h.OnAbort(ctx, e) }, nil)
		}
	}
}

// FireOnStepError closes a still-open step span (and, for the GenAI
// integration, the nested model-call/"chat" span) when the provider call
// itself failed, or a streamText step failed mid-stream before it produced a
// result (TS notifyStepError), so neither OnStepEnd nor
// OnLanguageModelCallEnd will ever fire for it (H4 item 2: "span leak on
// provider error"). Callers at the
// generateText/streamText/generateObject/streamObject provider-call failure
// sites pass the most deeply-nested ctx they have available (typically the
// ctx returned by FireOnLanguageModelCallStart) — unlike FireOnError/
// FireOnAbort's root-span handling (which keys off trace.SpanFromContext and
// is only ever called with the outer, unnested ctx), integrations implement
// OnStepError using their own private context key / CallID-keyed lookups, so
// it is safe to call from any ctx without risking closing another
// integration's span. Set e.Error to record an error status on the closed
// span (provider error); leave it nil to just close it without an error
// status (abort).
func FireOnStepError(ctx context.Context, e TelemetryErrorEvent) {
	e.AIVersion = sdkversion.Version
	if telemetryDisabled(e.Settings) {
		return
	}
	e = FilterEvent(e, e.Settings)
	PublishDiagnostic(ctx, DiagnosticEventOnStepError, e)
	for _, i := range snapshotFor(e.Settings) {
		if h, ok := i.(stepErrorHandler); ok {
			_ = guard.CallIsolated(context.Background(), "integration callback", func() { h.OnStepError(ctx, e) }, nil)
		}
	}
}

type aiVersionKey struct{}

// AIVersionFromContext returns the SDK version carried by the context passed
// to TelemetryIntegration.ExecuteTool, or "" for any other context. ExecuteTool
// has no event argument, so the version travels on ctx; TS passes `aiVersion`
// in the executeTool options (TS #23958).
func AIVersionFromContext(ctx context.Context) string {
	v, _ := ctx.Value(aiVersionKey{}).(string)
	return v
}

// FireExecuteTool chains ExecuteTool across all registered integrations (Gap 4).
// Each integration wraps the next; the actual tool function is at the innermost level.
func FireExecuteTool(
	ctx context.Context,
	toolName string,
	args map[string]interface{},
	execute func(ctx context.Context, args map[string]interface{}) (interface{}, error),
) (interface{}, error) {
	return FireExecuteToolWithSettings(ctx, nil, toolName, args, execute)
}

// FireExecuteToolWithSettings chains ExecuteTool across resolved integrations.
func FireExecuteToolWithSettings(
	ctx context.Context,
	settings *Settings,
	toolName string,
	args map[string]interface{},
	execute func(ctx context.Context, args map[string]interface{}) (interface{}, error),
) (interface{}, error) {
	if telemetryDisabled(settings) {
		return execute(ctx, args)
	}
	ctx = context.WithValue(ctx, aiVersionKey{}, sdkversion.Version)
	is := snapshotFor(settings)
	if len(is) == 0 {
		return execute(ctx, args)
	}
	// Build chain from the innermost (execute) outward.
	fn := execute
	if !settings.ShouldRecordInputs() {
		// TS filterTelemetryEvent hides toolCall.input from the executeTool
		// wrappers, while the tool itself still runs with its real input
		// (TS execute takes no arguments). The integrations see nil args;
		// the innermost call ignores what they pass and uses the original.
		original := args
		fn = func(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
			return execute(ctx, original)
		}
		args = nil
	}
	// TS wraps in registration order, so the last integration is outermost.
	for i := 0; i < len(is); i++ {
		fn = makeToolFn(is[i], toolName, fn)
	}
	return fn(ctx, args)
}

// makeToolFn avoids loop-variable capture issues when building the ExecuteTool chain.
func makeToolFn(
	integration TelemetryIntegration,
	toolName string,
	next func(context.Context, map[string]interface{}) (interface{}, error),
) func(context.Context, map[string]interface{}) (interface{}, error) {
	return func(ctx context.Context, args map[string]interface{}) (interface{}, error) {
		return integration.ExecuteTool(ctx, toolName, args, next)
	}
}

// errorEventWithoutError stands for an OnError event without an error: TS
// onError records `event.error ?? event`, a non-Error value, so the spans
// get an ERROR status without a message or an exception event.
type errorEventWithoutError struct{}

func (errorEventWithoutError) Error() string { return "" }

// errorEventSpanError is the error OnError records on its spans.
func errorEventSpanError(err error) error {
	if err == nil {
		return errorEventWithoutError{}
	}
	return err
}

// maxPointerChain bounds the pointer dereferences of one caller value (the
// bound providerutils uses for option pointer chains).
const maxPointerChain = 1000
