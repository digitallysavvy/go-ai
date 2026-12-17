package provider

import (
	"context"
	"encoding/json"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// LanguageModel represents a language model (V3 specification)
// This is the core interface that all language model providers must implement
type LanguageModel interface {
	// Metadata methods
	SpecificationVersion() string // Returns "v3" for V3 models
	Provider() string             // Returns the provider name (e.g., "openai", "anthropic")
	ModelID() string              // Returns the model ID (e.g., "gpt-4", "claude-3-opus")

	// Capability methods
	SupportsTools() bool            // Whether the model supports tool calling
	SupportsStructuredOutput() bool // Whether the model supports structured output (JSON mode)
	SupportsImageInput() bool       // Whether the model accepts image inputs

	// Generation methods
	DoGenerate(ctx context.Context, opts *GenerateOptions) (*types.GenerateResult, error)
	DoStream(ctx context.Context, opts *GenerateOptions) (TextStream, error)
}

// GenerateOptions contains all options for text generation
type GenerateOptions struct {
	// Prompt for the model (either text or messages)
	Prompt types.Prompt

	// AllowSystemMessages permits system-role messages in Prompt.Messages.
	// Defaults to false, matching the TypeScript SDK's messages conversion.
	AllowSystemMessages bool

	// AllowSystemInMessages is a TypeScript-compatible alias for
	// AllowSystemMessages. Either field enables system-role messages.
	AllowSystemInMessages bool

	// Temperature controls randomness (0.0 to 2.0, typically)
	Temperature *float64

	// Maximum number of tokens to generate
	MaxTokens *int

	// TopP (nucleus sampling) parameter
	TopP *float64

	// TopK parameter (for providers that support it)
	TopK *int

	// Frequency penalty (reduces repetition)
	FrequencyPenalty *float64

	// Presence penalty (encourages topic diversity)
	PresencePenalty *float64

	// Stop sequences that halt generation
	StopSequences []string

	// Tools available for the model to call
	Tools []types.Tool

	// IncludeRawChunks requests provider raw chunks in streams when supported.
	IncludeRawChunks bool

	// Tool choice strategy
	ToolChoice types.ToolChoice

	// RuntimeContext is user-defined runtime data for the call.
	RuntimeContext interface{}

	// ToolsContext is per-tool execution context for the call.
	ToolsContext map[string]interface{}

	// Response format (for structured output)
	ResponseFormat *ResponseFormat

	// Seed for deterministic generation
	Seed *int

	// Custom headers to send with the request
	Headers map[string]string

	// Maximum number of automatic tool call steps
	MaxSteps *int

	// Reasoning controls how much thinking effort the model applies.
	// nil means the field is unset (inherits the provider's own default).
	// Use types.ReasoningDefault to explicitly omit the field from API requests.
	// Providers map this to their native reasoning APIs (see types.ReasoningLevel).
	Reasoning *types.ReasoningLevel

	// SendReasoning controls whether reasoning/thinking stream parts are exposed
	// to consumers. nil and false both mean reasoning boundary chunks are
	// suppressed at the core stream layer; providers may additionally use this
	// to suppress reasoning deltas in their native APIs.
	SendReasoning *bool

	// Provider-specific options
	// These are passed directly to the provider and can contain any provider-specific settings
	// Example: map[string]interface{}{"openai": map[string]interface{}{"promptCacheRetention": "24h"}}
	ProviderOptions map[string]interface{}

	// Telemetry configuration for observability
	// Providers can use this to instrument their API calls with OpenTelemetry spans
	Telemetry *telemetry.Options
}

// ResponseFormat specifies the format of the response
// Updated in v6.0 to support name and description for provider guidance
type ResponseFormat struct {
	// Type of response format ("text", "json", "json_object", "json_schema")
	Type string

	// Schema for JSON response (when Type is "json" or "json_schema")
	// Can be a map[string]interface{} (JSON Schema) or schema.Schema
	Schema interface{}

	// Name is an optional name for the output
	// Used by some providers (e.g., OpenAI, Anthropic) for additional LLM guidance
	Name string

	// Description is an optional description of the expected output
	// Used by some providers for additional LLM guidance
	Description string
}

// TextStream represents a streaming text response.
//
// TextStream uses a Next()-based pattern for consuming stream chunks.
// This provides better type safety and is more idiomatic Go compared to
// the io.Reader interface.
//
// Example usage:
//
//	stream, err := model.DoStream(ctx, options)
//	if err != nil {
//	    return err
//	}
//	defer stream.Close()
//
//	for {
//	    chunk, err := stream.Next()
//	    if err != nil {
//	        if err.Error() == "EOF" {
//	            break
//	        }
//	        return err
//	    }
//
//	    switch chunk.Type {
//	    case provider.ChunkTypeText:
//	        fmt.Print(chunk.Text)
//	    case provider.ChunkTypeError:
//	        return fmt.Errorf("stream error: %v", chunk)
//	    }
//	}
//
// Note: The legacy io.Reader pattern (stream.Read()) is not supported.
// Use the Next() method shown above.
type TextStream interface {
	// Next returns the next chunk in the stream.
	// Returns io.EOF when the stream is complete.
	// Consumers should call Next() in a loop until io.EOF is returned.
	Next() (*StreamChunk, error)

	// Err returns any error that occurred during streaming.
	// Returns nil if the stream completed successfully or if the error was io.EOF.
	Err() error

	// Close closes the underlying stream and releases resources.
	// It's safe to call Close multiple times.
	// Calling Close will cause future Next() calls to return io.EOF.
	Close() error
}

// StreamRequestBody is an optional capability a TextStream implementation
// can additionally provide to expose the raw serialized request body sent
// to the provider for that stream, mirroring types.StepRequest.Body on the
// non-streaming DoGenerate path (TS doStream() resolves {request: {body}}
// alongside {stream}). pkg/ai/stream.go checks for this via a type
// assertion after opening the stream and, when present, copies it into the
// step's types.StepRequest.Body (hand-off: "stream request body field").
// A TextStream that doesn't implement this simply has an empty
// StepRequest.Body for streaming calls, as before.
type StreamRequestBody interface {
	// RequestBody returns the raw request body that was sent to open this
	// stream, or nil if unavailable.
	RequestBody() interface{}
}

// StreamRequestURL is an optional capability a TextStream implementation
// can provide to report the HTTP endpoint it posted to (TS doStream()
// {request: {url}}, 934100cad4). pkg/ai reduces it to its origin
// (types.StepRequest.URL) before results, callbacks or telemetry see it, so
// credentials, path, query and fragment never leave the provider. A stream
// that doesn't implement it reports no request URL.
type StreamRequestURL interface {
	// RequestURL returns the URL the stream was opened with, or "".
	RequestURL() string
}

// StreamResponseHeaders is an optional interface a TextStream can provide to
// report the HTTP response headers of the call that opened it (TS doStream()
// {response: {headers}}, returned beside the stream rather than as a stream
// part). pkg/ai reads it for the step response; a response-metadata part that
// carries headers still replaces them (v0.5 providers). Stream wrappers
// forward it like RequestURL.
type StreamResponseHeaders interface {
	// ResponseHeaders returns the HTTP response headers, or nil.
	ResponseHeaders() map[string]string
}

// StreamChunk represents a single chunk in a text stream
type StreamChunk struct {
	// Type of chunk
	Type ChunkType

	// ID identifies the content block this chunk belongs to.
	// Set on ChunkTypeTextStart/End, ChunkTypeReasoningStart/End, and their
	// corresponding delta chunks.  Matches the TypeScript SDK's `id` field on
	// text-start, text-delta, text-end, reasoning-start, reasoning-delta, and
	// reasoning-end stream parts.  Empty for chunk types that don't use block IDs.
	ID string

	// Text content (when Type is ChunkTypeText).
	// ChunkTypeTextStart and ChunkTypeTextEnd carry only an ID, no text.
	Text string

	// Reasoning content (when Type is ChunkTypeReasoning).
	// ChunkTypeReasoningStart and ChunkTypeReasoningEnd carry only an ID, no text.
	Reasoning string

	// Raw carries an unmodified provider chunk when Type is ChunkTypeRaw and the
	// caller requested Include.RawChunks / IncludeRawChunks.
	Raw interface{}

	// Tool call (when Type is ChunkTypeToolCall)
	ToolCall *types.ToolCall

	// Tool result (when Type is ChunkTypeToolResult).
	// Synthetic chunks emitted by streamText after deferred tool execution.
	ToolResult *types.ToolResult

	// Tool approval request (when Type is ChunkTypeToolApprovalRequest).
	ToolApprovalRequest *types.ToolApprovalRequestContent

	// Tool approval response (when Type is ChunkTypeToolApprovalResponse).
	ToolApprovalResponse *types.ToolApprovalResponseContent

	// Usage information (when Type is ChunkTypeUsage or ChunkTypeFinish)
	Usage *types.Usage

	// Finish reason (when Type is ChunkTypeFinish)
	FinishReason types.FinishReason

	// RawFinishReason is the raw, provider-specific finish/incomplete reason
	// string (when Type is ChunkTypeFinish), before normalization to
	// FinishReason. It mirrors types.GenerateResult.RawFinishReason for the
	// non-streaming path and is surfaced by StreamTextResult.RawFinishReason()
	// (TS raw finish reason passthrough). For a Responses response.failed
	// event it carries the failure's raw reason, or "error" if none was given.
	RawFinishReason string

	// StoppedBy says why the tool loop stopped, on the call-level finish
	// chunk that StreamText emits (TS finish part `stoppedBy`, 7760e33531):
	// "model", "stop-condition", "tool-without-execute" or "approval". Empty
	// on provider chunks and on chunks that carry no finish.
	StoppedBy string

	// Context management information (Anthropic-specific)
	// Contains statistics about automatic conversation history cleanup
	// Available when Type is ChunkTypeFinish or ChunkTypeMetadata
	ContextManagement interface{}

	// AbortReason provides context when a stream is aborted
	// This can be due to timeouts, user cancellation, or errors
	// Useful for debugging and understanding stream termination
	AbortReason string

	// Warnings carries provider warnings surfaced on stream-start chunks.
	Warnings []types.Warning

	// CustomContent carries provider-specific content when Type is ChunkTypeCustom.
	CustomContent *types.CustomContent

	// ReasoningFileContent carries a reasoning-generated file when Type is
	// ChunkTypeReasoningFile.
	ReasoningFileContent *types.ReasoningFileContent

	// SourceContent carries a citation or grounding reference when Type is
	// ChunkTypeSource.
	SourceContent *types.SourceContent

	// GeneratedFileContent carries a model-generated output file when Type is
	// ChunkTypeFile.
	GeneratedFileContent *types.GeneratedFileContent

	// ProviderMetadata carries provider-specific metadata attached to a stream
	// part.  Present on block-boundary chunk types (ChunkTypeTextStart,
	// ChunkTypeText, ChunkTypeTextEnd, ChunkTypeReasoningStart,
	// ChunkTypeReasoning, ChunkTypeReasoningEnd) when the provider returns
	// additional metadata alongside the content delta.  Matches the TS SDK's
	// optional `providerMetadata?: SharedV4ProviderMetadata` field on those
	// stream part types.
	ProviderMetadata json.RawMessage

	// Citations carries the references supporting the text block with this ID
	// when Type is ChunkTypeTextEnd (TS text-end `citations`).
	Citations []types.Citation

	// ResponseMetadata is set when Type == ChunkTypeResponseMetadata.
	// Carries the provider-level HTTP response metadata emitted early in the
	// stream (after headers arrive, before content begins).
	ResponseMetadata *ResponseMetadata

	// Err optionally carries a structured error for a ChunkTypeError chunk
	// (e.g. a *providererrors.ProviderError or a pre-built
	// *providererrors.StreamProviderError with provider-specific type/code/
	// statusCode/isRetryable already resolved). When nil, core falls back to
	// wrapping Text as a plain error and normalizing it generically
	// (pkg/ai/stream.go, providererrors.NormalizeStreamProviderError). A
	// provider that can distinguish real error metadata from a bare message
	// should set this instead of only Text, so streamRetries' retryability
	// classification is accurate (audit row 35841f5 / WG8).
	Err error

	// Request carries this step's request metadata when Type is
	// ChunkTypeStartStep. Mirrors the TS SDK's 'start-step' fullStream part's
	// `request` field (LanguageModelRequestMetadata).
	Request *types.StepRequest

	// Response carries this step's response metadata when Type is
	// ChunkTypeFinishStep. Does not include Response.Messages (populated
	// later on the aggregated types.StepResult, not on this chunk), matching
	// the TS SDK's 'finish-step' fullStream part's `response` field.
	Response *types.StepResponse

	// Performance carries this step's performance statistics when Type is
	// ChunkTypeFinishStep. Mirrors the TS SDK's 'finish-step' fullStream
	// part's `performance` field.
	Performance *types.StepPerformance

	// SteeringMessage carries the user message that was added to the run
	// when Type is ChunkTypeSteeringMessage (TS TextStreamSteeringMessagePart
	// `message: UserModelMessage`, packages/ai/src/generate-text/
	// stream-text-result.ts). Its Role is types.RoleUser. The steering
	// message's id travels in ID.
	SteeringMessage *types.Message

	// StepNumber is the number of the step whose model call received the
	// steering message, set when Type is ChunkTypeSteeringMessage (TS
	// TextStreamSteeringMessagePart `stepNumber`). nil on every other chunk
	// type.
	StepNumber *int

	// AttemptID, CommitAttemptID and WriteID relate a part of a durable
	// workflow model-call stream to the step execution that wrote it (TS
	// ModelCallStreamPart `attemptId`, `commitAttemptId`, `writeId`,
	// packages/workflow). They exist on that raw stream only: provider
	// models never set them, provider requests never carry them, and
	// workflow.CreateModelCallToUIChunkTransform drops them before the UI
	// stream. Empty means unset; an empty id is omitted from JSON, so a part
	// without ids encodes exactly as before they existed.
	//
	// AttemptID identifies one execution of a model step; it is announced
	// by a reset-step part and tagged on every part that execution writes.
	AttemptID string `json:"attemptId,omitempty"`
	// CommitAttemptID names the execution of the previous model step that
	// the workflow continued with (on a commit-step part or on the next part
	// the workflow writes).
	CommitAttemptID string `json:"commitAttemptId,omitempty"`
	// WriteID identifies a part the workflow asked a step to write; the same
	// part written again by a re-run of that step carries the same id.
	WriteID string `json:"writeId,omitempty"`
}

// ResponseMetadata is the payload of a ChunkTypeResponseMetadata chunk.
// Providers that know their response ID / model / timestamp before streaming
// content should emit exactly one of these as the first meaningful chunk.
// Mirrors the 'response-metadata' chunk type in the TypeScript SDK.
type ResponseMetadata struct {
	// ID is the provider-assigned response ID (e.g. "chatcmpl-abc123").
	ID string

	// Timestamp is when the provider started generating the response.
	// Zero value means the provider did not supply a timestamp.
	Timestamp time.Time

	// ModelID is the model that handled the request. May differ from the
	// model requested (e.g. when using model aliases).
	ModelID string

	// Headers are the raw HTTP response headers.
	Headers map[string]string
}

// ChunkType represents the type of stream chunk
type ChunkType string

const (
	// ChunkTypeText indicates a text content chunk
	ChunkTypeText ChunkType = "text"

	// ChunkTypeReasoning indicates a reasoning/thinking content chunk
	ChunkTypeReasoning ChunkType = "reasoning"

	// ChunkTypeToolCall indicates a tool call chunk
	ChunkTypeToolCall ChunkType = "tool-call"

	// ChunkTypeUsage indicates a usage information chunk
	ChunkTypeUsage ChunkType = "usage"

	// ChunkTypeStart is emitted exactly once, before any step's stream is
	// consumed, marking the beginning of the whole StreamText call. Carries
	// no payload. Mirrors the TS SDK's "start" fullStream part
	// (stream-text.ts:1855, `controller.enqueue({type:'start'})`).
	ChunkTypeStart ChunkType = "start"

	// ChunkTypeStartStep marks the start of one step in a multi-step stream,
	// carrying that step's Request and Warnings. Emitted once per step,
	// before that step's first other chunk. Mirrors the TS SDK's
	// "start-step" fullStream part (stream-text.ts:2829-2838).
	ChunkTypeStartStep ChunkType = "start-step"

	// ChunkTypeFinish indicates the call is complete: the final chunk with
	// the overall finish reason and total usage, emitted exactly once after
	// the last step's ChunkTypeFinishStep. Mirrors the TS SDK's top-level
	// "finish" fullStream part (stream-text.ts:3129-3136), which is distinct
	// from and never repeated per step (see ChunkTypeFinishStep for the
	// per-step signal).
	ChunkTypeFinish ChunkType = "finish"

	// ChunkTypeFinishStep marks the end of one step in a multi-step stream,
	// carrying that step's Response/Usage/Performance/FinishReason/
	// RawFinishReason/ProviderMetadata. Emitted once per step — including
	// the last one, immediately before the call-level ChunkTypeFinish —
	// whether the stream comes from the normal provider.LanguageModel.
	// DoStream loop or was produced outside it (e.g. a harness bridge
	// session that already ran its own model calls). Unlike ChunkTypeFinish
	// it never by itself means the whole call is over; a consumer should
	// expect either another ChunkTypeStartStep or the call-level
	// ChunkTypeFinish afterward. Mirrors the TS SDK's "finish-step"
	// fullStream part (stream-text.ts:3020-3033) and TS harness-v1-stream-
	// part.ts's "finish-step" (distinct from "finish"). See
	// state/parity/sep_23_2026/harness.md §3 ("P0 prerequisite").
	ChunkTypeFinishStep ChunkType = "finish-step"

	// ChunkTypeError indicates an error occurred
	ChunkTypeError ChunkType = "error"

	// ChunkTypeAbort indicates the stream was aborted by cancellation or timeout.
	// Mirrors the TypeScript SDK's "abort" stream part.
	ChunkTypeAbort ChunkType = "abort"

	// ChunkTypeToolResult is a synthetic chunk emitted by streamText after
	// deferred tool execution.  It carries the result of a tool call and is
	// forwarded to OnChunk consumers just like any other chunk, matching the
	// TypeScript AI SDK's tool-result forwarding behaviour.
	ChunkTypeToolResult ChunkType = "tool-result"

	// ChunkTypeToolApprovalRequest indicates that a tool call requires
	// approval before execution.
	ChunkTypeToolApprovalRequest ChunkType = "tool-approval-request"

	// ChunkTypeToolApprovalResponse indicates that a tool approval was granted
	// or denied.
	ChunkTypeToolApprovalResponse ChunkType = "tool-approval-response"

	// ChunkTypeToolOutputDenied indicates that a denied approval prevented tool
	// execution.
	ChunkTypeToolOutputDenied ChunkType = "tool-output-denied"

	// ChunkTypeTextStart marks the beginning of a text content block.
	// ID identifies which block subsequent ChunkTypeText and ChunkTypeTextEnd
	// chunks belong to.  Matches TS SDK's "text-start" stream part.
	ChunkTypeTextStart ChunkType = "text-start"

	// ChunkTypeTextEnd marks the end of a text content block identified by ID.
	// Matches TS SDK's "text-end" stream part.
	ChunkTypeTextEnd ChunkType = "text-end"

	// ChunkTypeReasoningStart marks the beginning of a reasoning/thinking block.
	// ID identifies which block subsequent ChunkTypeReasoning and
	// ChunkTypeReasoningEnd chunks belong to.  Matches TS SDK's "reasoning-start".
	ChunkTypeReasoningStart ChunkType = "reasoning-start"

	// ChunkTypeReasoningEnd marks the end of a reasoning/thinking block
	// identified by ID.  Matches TS SDK's "reasoning-end" stream part.
	ChunkTypeReasoningEnd ChunkType = "reasoning-end"

	// ChunkTypeCustom indicates a provider-specific content chunk that does not
	// map to any standardized type.  The chunk carries a CustomContent part.
	ChunkTypeCustom ChunkType = "custom"

	// ChunkTypeReasoningFile indicates a file generated by the model during
	// reasoning.  The chunk carries a ReasoningFileContent part.
	ChunkTypeReasoningFile ChunkType = "reasoning-file"

	// ChunkTypeSource indicates a citation or grounding reference emitted
	// alongside model output (e.g., XAI/Perplexity citations, Google grounding).
	// The chunk carries a SourceContent part.
	ChunkTypeSource ChunkType = "source"

	// ChunkTypeFile indicates a model-generated output file (e.g., a chart image
	// or audio clip produced by the model).  The chunk carries a
	// GeneratedFileContent part.
	ChunkTypeFile ChunkType = "file"

	// ChunkTypePing is a provider keep-alive part with no payload. Mirrors
	// the TS LanguageModelV4StreamPart `{ type: 'ping' }`
	// (packages/provider/src/language-model/v4/language-model-v4-stream-part.ts),
	// which a provider emits only when asked to (e.g. Anthropic's
	// includePings provider option).
	ChunkTypePing ChunkType = "ping"

	// ChunkTypeSteeringMessage reports a steering user message delivered to
	// the model call of step StepNumber; it is streamed before that step's
	// output. ID carries the steering message id and SteeringMessage the
	// message. This is an ai-level stream part, not a provider part: it
	// mirrors TS TextStreamSteeringMessagePart `{ type: 'steering-message',
	// id, message, stepNumber }` (packages/ai/src/generate-text/
	// stream-text-result.ts, emitted by stream-text.ts). Go's ai-level parts
	// (start, start-step, finish-step, tool-result, ...) share this
	// ChunkType set, so it is declared here. Providers never emit it.
	ChunkTypeSteeringMessage ChunkType = "steering-message"

	// ChunkTypeRaw carries the unmodified provider chunk requested by
	// Include.RawChunks. Providers should only emit this when GenerateOptions
	// IncludeRawChunks is true.
	ChunkTypeRaw ChunkType = "raw"

	// ChunkTypeToolInputStart marks the beginning of streaming tool input for a
	// custom function tool call.  The ToolCall field contains the tool call ID and
	// name.  Subsequent ChunkTypeToolInputDelta chunks carry incremental JSON and
	// ChunkTypeToolInputEnd marks completion.  A final ChunkTypeToolCall is always
	// emitted after ChunkTypeToolInputEnd with the fully assembled arguments.
	//
	// Only emitted for user-defined function tools (type: tool_use), not for
	// provider-executed tools (type: server_tool_use).
	ChunkTypeToolInputStart ChunkType = "tool-input-start"

	// ChunkTypeToolInputDelta carries an incremental chunk of tool input JSON
	// during eager input streaming.  The Text field contains the raw partial JSON
	// fragment exactly as received from the API.  Follows ChunkTypeToolInputStart.
	ChunkTypeToolInputDelta ChunkType = "tool-input-delta"

	// ChunkTypeToolInputEnd marks the end of tool input streaming for a custom
	// function tool.  The ToolCall field carries the tool call ID.  A
	// ChunkTypeToolCall chunk with the fully parsed arguments always follows.
	ChunkTypeToolInputEnd ChunkType = "tool-input-end"

	// ChunkTypeStreamStart is the first chunk emitted by a stream that has
	// pre-stream warnings (e.g. unsupported-setting).
	// The Warnings field carries the warnings; the chunk has no text content.
	// Consumers check chunk.Type == ChunkTypeStreamStart and read chunk.Warnings.
	ChunkTypeStreamStart ChunkType = "stream-start"

	// ChunkTypeResponseMetadata carries provider-level response metadata emitted
	// early in the stream (e.g. after HTTP response headers are received).
	// Providers that know their response ID / model / timestamp before streaming
	// content should emit exactly one of these as the first meaningful chunk.
	// Mirrors the 'response-metadata' chunk type in the TypeScript SDK.
	ChunkTypeResponseMetadata ChunkType = "response-metadata"

	// ChunkTypeFirstChunk is a synthetic stream lifecycle marker emitted before
	// the first meaningful stream chunk is forwarded.
	ChunkTypeFirstChunk ChunkType = "ai.stream.firstChunk"

	// ChunkTypeStreamFinish is a synthetic stream lifecycle marker emitted when
	// the stream has been fully consumed.
	ChunkTypeStreamFinish ChunkType = "ai.stream.finish"

	// ChunkTypeDiscardStep is a synthetic marker consumed by
	// ai.NewStreamTextResultFromParts: the content recorded for the step in
	// progress is dropped from the result (the chunks already forwarded stay
	// on the stream). It mirrors HarnessStreamTextResult
	// .discardCurrentStepContent, used when a suspended turn closes its
	// already-recorded step. It is never part of the public full stream.
	ChunkTypeDiscardStep ChunkType = "ai.stream.discardStep"
)

// EmbedModelOptions contains options forwarded to the embedding provider on each call.
// Mirrors the TS SDK's ProviderOptions pattern for generateText/generateImage.
type EmbedModelOptions struct {
	// ProviderOptions holds provider-specific options keyed by provider name.
	// Example: map[string]interface{}{"openai": map[string]interface{}{"dimensions": 256}}
	ProviderOptions map[string]interface{}

	// Headers are additional HTTP headers to send with the request.
	Headers map[string]string

	// Dimensions is the requested number of output dimensions for the
	// embeddings (the top-level `dimensions` setting). nil means unspecified.
	// It is validated as a positive integer by ai.Embed / ai.EmbedMany; support
	// and allowed values depend on the model and provider. Providers map it to
	// their native setting; an explicit provider option takes precedence.
	Dimensions *int
}

// EmbeddingModel represents an embedding model
type EmbeddingModel interface {
	// Metadata
	SpecificationVersion() string
	Provider() string
	ModelID() string

	// MaxEmbeddingsPerCall returns the maximum number of embeddings that can be
	// generated in a single API call. Returns 0 or negative for unlimited.
	MaxEmbeddingsPerCall() int

	// SupportsParallelCalls returns whether the model can handle multiple
	// embedding calls in parallel (for batch processing).
	SupportsParallelCalls() bool

	// Embedding methods
	// opts may be nil — callers that don't need provider options pass nil.
	DoEmbed(ctx context.Context, input string, opts *EmbedModelOptions) (*types.EmbeddingResult, error)
	DoEmbedMany(ctx context.Context, inputs []string, opts *EmbedModelOptions) (*types.EmbeddingsResult, error)
}

// ImageModel represents an image generation model
type ImageModel interface {
	// Metadata
	SpecificationVersion() string
	Provider() string
	ModelID() string

	// Image generation
	DoGenerate(ctx context.Context, opts *ImageGenerateOptions) (*types.ImageResult, error)
}

// imageModelSupportsFileInputs and imageModelSupportsMaskInputs are optional
// capability interfaces an ImageModel may implement to advertise whether it
// consumes ImageGenerateOptions.Files / .Mask for image editing. They are
// not part of the ImageModel interface itself (unlike TS's ImageModelV4,
// whose optional fields don't force every implementer to declare them, a Go
// interface method is never optional), so a model that doesn't implement
// them simply reports "unknown" via ImageModelSupportsFileInputs /
// ImageModelSupportsMaskInputs below. Mirrors the TypeScript SDK's
// ImageModelV4.supportsFileInputs / .supportsMaskInputs, resolved
// synchronously (a model needing asynchronous resolution does that work
// before returning, since Go has no promise type to mirror
// `PromiseLike<boolean | undefined>`).
type imageModelSupportsFileInputs interface {
	SupportsFileInputs() *bool
}

type imageModelSupportsMaskInputs interface {
	SupportsMaskInputs() *bool
}

// ImageModelSupportsFileInputs reports whether model advertises support for
// image file inputs (ImageGenerateOptions.Files) in image editing. It
// returns nil when the model does not implement the optional
// SupportsFileInputs() *bool capability, or when the model reports unknown
// support itself — both mean "unknown"; callers should only route file-input
// edit requests to the model when this resolves to a non-nil true.
func ImageModelSupportsFileInputs(model ImageModel) *bool {
	if m, ok := model.(imageModelSupportsFileInputs); ok {
		return m.SupportsFileInputs()
	}
	return nil
}

// ImageModelSupportsMaskInputs reports whether model advertises support for
// mask inputs (ImageGenerateOptions.Mask) in image editing. Mask support is
// advertised separately from file-input support because some models accept
// image file inputs without masks. Returns nil (unknown) when the model
// does not implement the optional SupportsMaskInputs() *bool capability.
func ImageModelSupportsMaskInputs(model ImageModel) *bool {
	if m, ok := model.(imageModelSupportsMaskInputs); ok {
		return m.SupportsMaskInputs()
	}
	return nil
}

// ImageGenerateOptions contains options for image generation
type ImageGenerateOptions struct {
	// Text prompt for image generation (optional for some operations like upscaling)
	Prompt string

	// Number of images to generate
	N *int

	// Size of the image (e.g., "1024x1024")
	Size string

	// Aspect ratio (e.g., "16:9", "1:1")
	AspectRatio string

	// Seed for reproducible generation
	Seed *int

	// Quality setting
	Quality string

	// Style setting
	Style string

	// Files for image editing or variation generation
	Files []ImageFile

	// Mask for inpainting operations
	Mask *ImageFile

	// Provider-specific options
	ProviderOptions map[string]interface{}

	// AbortSignal for cancellation
	AbortSignal context.Context

	// Additional HTTP headers
	Headers map[string]string
}

// ImageFile represents an image file for editing or variations
type ImageFile struct {
	// Type is "file" or "url"
	Type string

	// URL for type="url"
	URL string

	// Data for type="file": the raw bytes of the file (providers base64-encode
	// them where the wire needs it; it is not an already-encoded string).
	Data []byte

	// MediaType for type="file" (e.g., "image/png")
	MediaType string

	// ProviderOptions carries optional provider-specific options for the file
	// part (TS ImageModelV4File.providerOptions).
	ProviderOptions map[string]interface{}
}

// SpeechModel represents a speech synthesis model
type SpeechModel interface {
	// Metadata
	SpecificationVersion() string
	Provider() string
	ModelID() string

	// Speech synthesis
	DoGenerate(ctx context.Context, opts *SpeechGenerateOptions) (*types.SpeechResult, error)
}

// SpeechGenerateOptions contains options for speech synthesis
type SpeechGenerateOptions struct {
	// Text to convert to speech
	Text string

	// Voice to use
	Voice string

	// OutputFormat requests a specific audio container/codec.
	OutputFormat string

	// Instructions tune style, tone, accent, or other model-specific behavior.
	Instructions string

	// Speed of speech (0.25 to 4.0)
	Speed *float64

	// Language hint for multilingual speech models.
	Language string

	// ProviderOptions contains provider-specific request options.
	ProviderOptions map[string]interface{}

	// Additional HTTP headers
	Headers map[string]string
}

// TranscriptionModel represents a speech-to-text model
type TranscriptionModel interface {
	// Metadata
	SpecificationVersion() string
	Provider() string
	ModelID() string

	// Transcription
	DoTranscribe(ctx context.Context, opts *TranscriptionOptions) (*types.TranscriptionResult, error)
}

// TranscriptionOptions contains options for speech-to-text
type TranscriptionOptions struct {
	// Audio data to transcribe
	Audio []byte

	// AudioBase64 is an already base64-encoded audio payload. When set, providers
	// that send base64 request content use it directly, matching the TypeScript
	// SDK's string audio input path.
	AudioBase64 string

	// MIME type of the audio
	MimeType string

	// Language of the audio (optional)
	Language string

	// Whether to include timestamps
	Timestamps bool

	// TimestampGranularities is the shared timing detail to request:
	// TranscriptionTimestampGranularityWord and/or
	// TranscriptionTimestampGranularitySegment. Mirrors TS
	// TranscriptionModelV4CallOptions.timestampGranularities
	// (packages/provider/src/transcription-model/v4/
	// transcription-model-v4-call-options.ts).
	//
	// nil means unset. An empty, non-nil slice is an explicit request for no
	// additional timing detail; it does not suppress timings a provider
	// returns by default. Supporting adapters warn when they cannot provide
	// a requested granularity.
	//
	// Precedence in supporting adapters: the provider's own
	// timestampGranularities provider option wins; otherwise this field
	// when non-nil (even when empty); otherwise the Go-only Timestamps
	// flag; otherwise the provider default.
	TimestampGranularities []string

	// ProviderOptions contains provider-specific request options.
	ProviderOptions map[string]interface{}

	// Additional HTTP headers
	Headers map[string]string
}

// Timestamp granularities for TranscriptionOptions.TimestampGranularities,
// mirroring TS TranscriptionModelV4TimestampGranularity ('word' | 'segment').
// Word is for word highlighting; segment is for caption-sized phrases.
const (
	TranscriptionTimestampGranularityWord    = "word"
	TranscriptionTimestampGranularitySegment = "segment"
)

// TranscriptionURLModel is an optional TranscriptionModel capability for
// native URL transcription: the provider fetches the audio itself, so an
// HTTP(S) audio URL is sent without downloading it locally. Mirrors TS
// TranscriptionModelV4.doGenerateFromUrl?
// (packages/provider/src/transcription-model/v4/transcription-model-v4.ts).
//
// Return (nil, nil) to decline (for example when the provider cannot fetch
// this URL); the caller then downloads the audio through the validated
// downloader and calls DoTranscribe. Return an error for any other failure
// (authentication, invalid audio). Headers are for the provider API and are
// never forwarded to the audio host. Models that implement only
// DoTranscribe keep working unchanged.
type TranscriptionURLModel interface {
	DoTranscribeFromURL(ctx context.Context, opts *TranscriptionURLOptions) (*types.TranscriptionResult, error)
}

// TranscriptionURLOptions are the options for
// TranscriptionURLModel.DoTranscribeFromURL. They mirror TS
// Omit<TranscriptionModelV4CallOptions, 'audio' | 'mediaType'> & { audio: URL }:
// TranscriptionOptions without the audio bytes and media type.
type TranscriptionURLOptions struct {
	// AudioURL is the absolute http or https URL of the audio, passed as the
	// caller gave it (TS `audio: URL`).
	AudioURL string

	// Language of the audio (optional; Go extension, as on
	// TranscriptionOptions).
	Language string

	// Timestamps mirrors TranscriptionOptions.Timestamps (Go extension).
	Timestamps bool

	// TimestampGranularities mirrors
	// TranscriptionOptions.TimestampGranularities, with the same nil/empty
	// meaning and precedence.
	TimestampGranularities []string

	// ProviderOptions contains provider-specific request options.
	ProviderOptions map[string]interface{}

	// Additional HTTP headers for the provider API.
	Headers map[string]string
}
