package types

import (
	"encoding/base64"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// StepModel identifies the model that produced a generation step.
type StepModel struct {
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

// StepRequest contains metadata about the HTTP request sent to the provider.
type StepRequest struct {
	// Body is the raw request body sent to the provider (for debugging).
	Body interface{} `json:"body,omitempty"`

	// Messages are the model messages sent in this step when explicitly included.
	Messages []Message `json:"messages,omitempty"`

	// URL is the HTTP origin ("https://host[:port]") of the endpoint the
	// provider reported for this request (GenerateResult.RequestURL or a
	// stream's RequestURL), without credentials, path, query or fragment.
	// Empty when the provider reported none or the URL is not http(s).
	// Mirrors TS LanguageModelRequestMetadata.url (934100cad4).
	URL string `json:"url,omitempty"`
}

// StepResponse contains metadata about the response received from the provider.
type StepResponse struct {
	// ID is the provider-assigned response identifier.
	ID string `json:"id,omitempty"`

	// Timestamp is when the provider started generating the response.
	Timestamp time.Time `json:"timestamp,omitempty"`

	// ModelID is the model that handled the request.
	ModelID string `json:"modelId,omitempty"`

	// Headers are the raw HTTP response headers from the provider.
	Headers map[string]string `json:"headers,omitempty"`

	// Messages are the response messages generated in this step (assistant + tool messages).
	Messages []Message `json:"messages,omitempty"`

	// Body is the raw response body from the provider (for debugging).
	Body interface{} `json:"body,omitempty"`
}

// OutputChunkTimingStats contains timing statistics for gaps between generated
// output chunks in milliseconds.
type OutputChunkTimingStats struct {
	Min    int64   `json:"min"`
	P10    int64   `json:"p10"`
	Median int64   `json:"median"`
	Avg    float64 `json:"avg"`
	P90    int64   `json:"p90"`
	Max    int64   `json:"max"`
}

// StepPerformance contains deterministic performance statistics for a model step.
// It mirrors the TypeScript AI SDK StepResult.performance shape.
type StepPerformance struct {
	// StepTimeMs is total wall-clock time spent on the step, including client-side tool execution.
	StepTimeMs int64 `json:"stepTimeMs"`

	// ResponseTimeMs is the wall-clock duration of the model response in milliseconds.
	ResponseTimeMs int64 `json:"responseTimeMs"`

	// ToolExecutionMs contains client-side tool execution durations keyed by tool call ID.
	ToolExecutionMs map[string]int64 `json:"toolExecutionMs"`

	// EffectiveOutputTokensPerSecond is outputTokens / requestSeconds. It is 0
	// when the value cannot be represented as a finite number.
	EffectiveOutputTokensPerSecond float64 `json:"effectiveOutputTokensPerSecond"`

	// OutputTokensPerSecond is outputTokens / outputStreamSeconds for streaming
	// responses. It is nil for non-streaming responses.
	OutputTokensPerSecond *float64 `json:"outputTokensPerSecond,omitempty"`

	// InputTokensPerSecond is inputTokens / ttftSeconds for streaming responses.
	// It is nil for non-streaming responses.
	InputTokensPerSecond *float64 `json:"inputTokensPerSecond,omitempty"`

	// EffectiveTotalTokensPerSecond is (inputTokens + outputTokens) / requestSeconds.
	EffectiveTotalTokensPerSecond float64 `json:"effectiveTotalTokensPerSecond"`

	// TimeToFirstOutputMs is populated for streaming steps when the first
	// generated output chunk timing is known.
	TimeToFirstOutputMs *int64 `json:"timeToFirstOutputMs,omitempty"`

	// TimeBetweenOutputChunksMs contains timing statistics for gaps between
	// generated output chunks.
	TimeBetweenOutputChunksMs *OutputChunkTimingStats `json:"timeBetweenOutputChunksMs,omitempty"`
}

// GenerateResult contains the result of a text generation operation
type GenerateResult struct {
	// Generated text content
	Text string `json:"text"`

	// Content parts from the response beyond the primary text (e.g. ReasoningContent
	// blocks from Anthropic extended thinking). Callers can include these parts in
	// subsequent message history to round-trip thinking blocks through the API.
	Content []ContentPart `json:"content,omitempty"`

	// StructuredOutputText is the text to parse for structured JSON output when
	// it differs from the concatenation of all text parts (for example drafts
	// followed by a final answer). It does not replace or remove any generated
	// content. nil means consumers use Text; a pointer to an empty string is an
	// explicit selection and must not fall back to Text. Mirrors TS
	// LanguageModelV4GenerateResult.structuredOutputText.
	StructuredOutputText *string `json:"structuredOutputText,omitempty"`

	// Tool calls made by the model (if any)
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`

	// Reason why generation finished
	FinishReason FinishReason `json:"finishReason"`

	// RawFinishReason is the raw, provider-specific finish/incomplete reason
	// string returned by the provider before normalization to FinishReason.
	// Mirrors TS LanguageModelV4's `finishReason.raw`. Empty when the
	// provider gave no raw reason (TS `raw: undefined`).
	RawFinishReason string `json:"rawFinishReason,omitempty"`

	// Token usage information
	Usage Usage `json:"usage"`

	// Context management information (Anthropic-specific)
	// Contains statistics about automatic conversation history cleanup
	ContextManagement interface{} `json:"contextManagement,omitempty"`

	// Raw request sent to the provider (for debugging)
	RawRequest interface{} `json:"rawRequest,omitempty"`

	// RequestURL is the HTTP endpoint the provider posted this request to,
	// when known (TS LanguageModelV4GenerateResult.request.url, 934100cad4).
	// pkg/ai reduces it to its origin before it reaches step results,
	// callbacks or telemetry (types.StepRequest.URL); it never forwards the
	// path, query, fragment or credentials.
	RequestURL string `json:"requestUrl,omitempty"`

	// Raw response from the provider (for debugging)
	RawResponse interface{} `json:"rawResponse,omitempty"`

	// Warnings from the provider
	Warnings []Warning `json:"warnings,omitempty"`

	// ProviderMetadata holds provider-specific metadata keyed by provider name.
	// Example: map[string]interface{}{"googleVertex": map[string]interface{}{"finishMessage": "..."}}
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// ResponseHeaders are the raw HTTP response headers from the provider.
	// Populated for HTTP-based providers; nil for others.
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`

	// ResponseMetadata contains normalized response metadata when the provider
	// exposes it on non-streaming calls.
	ResponseMetadata *ResponseMetadata `json:"response,omitempty"`
}

// EmbeddingResponse contains metadata about the HTTP response from the embedding provider.
type EmbeddingResponse struct {
	// Headers are the raw response headers from the provider.
	Headers map[string]string `json:"headers,omitempty"`

	// Body is the raw response body from the provider (for debugging).
	Body interface{} `json:"body,omitempty"`
}

// EmbeddingResult contains the result of an embedding operation
type EmbeddingResult struct {
	// Embedding vector
	Embedding []float64 `json:"embedding"`

	// Usage information
	Usage EmbeddingUsage `json:"usage"`

	// Warnings are any non-fatal warnings emitted by the provider (e.g. unsupported settings).
	Warnings []Warning `json:"warnings,omitempty"`

	// Response holds provider HTTP response metadata (headers, body).
	Response EmbeddingResponse `json:"response,omitempty"`

	// ProviderMetadata holds provider-specific metadata keyed by provider name.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

// EmbeddingsResult contains the results of a batch embedding operation
type EmbeddingsResult struct {
	// Embeddings for each input text
	Embeddings [][]float64 `json:"embeddings"`

	// Usage information
	Usage EmbeddingUsage `json:"usage"`

	// Warnings are any non-fatal warnings emitted by the provider.
	Warnings []Warning `json:"warnings,omitempty"`

	// Responses holds per-request HTTP response metadata. One entry per batch call
	// (most providers make a single call for the whole batch).
	Responses []EmbeddingResponse `json:"responses,omitempty"`

	// ProviderMetadata holds provider-specific metadata keyed by provider name.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

// ImageResult contains the result of an image generation operation
type ImageResult struct {
	// Generated image data
	Image []byte `json:"image"`

	// Generated images. Providers that support multiple images should return
	// all images here while keeping Image populated with the first image for
	// compatibility.
	Images [][]byte `json:"images,omitempty"`

	// Base64Image is the first generated image as a provider-returned base64
	// string, when the provider returns base64 directly.
	Base64Image string `json:"base64Image,omitempty"`

	// Base64Images contains all provider-returned base64 image strings, when
	// the provider returns base64 directly.
	Base64Images []string `json:"base64Images,omitempty"`

	// MIME type of the image
	MimeType string `json:"mimeType"`

	// Optional URL if image is hosted
	URL string `json:"url,omitempty"`

	// Usage information
	Usage ImageUsage `json:"usage"`

	// Warnings from the provider
	Warnings []Warning `json:"warnings,omitempty"`

	// ProviderMetadata holds provider-specific metadata (e.g. cost tracking).
	// Keyed by provider name (e.g. "xai").
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// Response contains provider response metadata such as model ID and headers.
	Response *ResponseMetadata `json:"response,omitempty"`

	// IsRetryable classifies whether an empty result (no images) may be
	// retried. Nil means "unclassified" (the caller decides, e.g. by
	// retrying up to MaxRetries); false means the provider knows the empty
	// result is terminal (e.g. a content-filter block) and it must not be
	// retried. Mirrors TS ImageModelV4Result.isRetryable (audit row
	// 45099daf24 / WG10).
	IsRetryable *bool `json:"-"`
}

// SpeechResult contains the result of a speech synthesis operation
type SpeechResult struct {
	// Audio data
	Audio []byte `json:"audio"`

	// Warnings from the provider
	Warnings []Warning `json:"warnings"`

	// Usage is provider-reported usage information in the provider's native
	// JSON-compatible shape (TS SpeechModelV4Result.usage, added in TS
	// 8c659885c5 / #21427). Unlike other result types' structured Usage
	// fields, this is a raw passthrough consumed generically by telemetry's
	// getProviderUsageAttributes.
	Usage map[string]interface{} `json:"usage,omitempty"`

	// ProviderMetadata holds provider-specific metadata.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// Request contains metadata about the provider request.
	Request *StepRequest `json:"request,omitempty"`

	// Response contains metadata about the provider response.
	Response *ResponseMetadata `json:"response,omitempty"`
}

// MarshalJSON preserves the TypeScript SpeechModelV4Result shape where
// warnings is always present as an array.
func (r SpeechResult) MarshalJSON() ([]byte, error) {
	type alias SpeechResult
	out := alias(r)
	if out.Warnings == nil {
		out.Warnings = []Warning{}
	}
	return jsonstr.Marshal(out)
}

// TranscriptionResult contains the result of a speech-to-text operation
type TranscriptionResult struct {
	// Transcribed text
	Text string `json:"text"`

	// Segments are timestamped transcript segments.
	Segments []TranscriptionTimestamp `json:"segments,omitempty"`

	// Detected or requested language.
	Language string `json:"language,omitempty"`

	// DurationInSeconds is the audio duration when provided by the model.
	DurationInSeconds *float64 `json:"durationInSeconds,omitempty"`

	// Optional timestamps for words or segments
	Timestamps []TranscriptionTimestamp `json:"timestamps,omitempty"`

	// Words are word-level timings reported by the provider, whether
	// requested or returned by default. Segments keep their existing
	// behavior; some providers also put word timings there. nil when word
	// timings are unavailable. Mirrors TS TranscriptionModelV4Result.words
	// (packages/provider/src/transcription-model/v4/
	// transcription-model-v4-result.ts).
	Words []TranscriptionWord `json:"words,omitempty"`

	// Usage information
	Usage TranscriptionUsage `json:"usage"`

	// ProviderUsage is provider-reported usage information in the provider's
	// native JSON-compatible shape (TS TranscriptionModelV4Result.usage,
	// added in TS 8c659885c5 / #21427). Unlike the structured Usage field
	// above (a Go-specific DurationSeconds accounting helper), this is a raw
	// passthrough consumed generically by telemetry's
	// getProviderUsageAttributes. Named distinctly from TS's `usage` field to
	// avoid colliding with the existing Usage field's "usage" JSON key.
	ProviderUsage map[string]interface{} `json:"providerUsage,omitempty"`

	// Warnings from the provider
	Warnings []Warning `json:"warnings,omitempty"`

	// ProviderMetadata holds provider-specific metadata.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// Response contains provider response metadata such as model ID and headers.
	Response *ResponseMetadata `json:"response,omitempty"`
}

// TranscriptionTimestamp represents a timestamp in a transcription
type TranscriptionTimestamp struct {
	// Text for this segment
	Text string `json:"text"`

	// Start time in seconds
	Start float64 `json:"start"`

	// End time in seconds
	End float64 `json:"end"`
}

// TranscriptionWord is one word-level timing in TranscriptionResult.Words,
// mirroring an element of TS TranscriptionModelV4Result.words
// ({ text, startSecond, endSecond }).
type TranscriptionWord struct {
	// Text of this word.
	Text string `json:"text"`

	// StartSecond is the start time of this word in seconds.
	StartSecond float64 `json:"startSecond"`

	// EndSecond is the end time of this word in seconds.
	EndSecond float64 `json:"endSecond"`
}

// VideoResult contains the result of a video generation operation
type VideoResult struct {
	// Generated video data
	Video []byte `json:"video"`

	// MIME type of the video
	MimeType string `json:"mimeType"`

	// Optional URL if video is hosted
	URL string `json:"url,omitempty"`

	// Usage information
	Usage VideoUsage `json:"usage"`

	// Warnings from the provider
	Warnings []Warning `json:"warnings,omitempty"`
}

// GeneratedFile represents a generated file (video, audio, image, etc.)
type GeneratedFile struct {
	// Data is the raw file data
	Data []byte `json:"data,omitempty"`

	// URL is the URL to the file (if available)
	URL string `json:"url,omitempty"`

	// MediaType is the MIME type of the file (e.g., "video/mp4", "image/png")
	MediaType string `json:"mediaType"`

	// ProviderMetadata holds per-file provider metadata keyed by provider name
	// (TS GeneratedFile.providerMetadata). GenerateImage fills it from the
	// model's providerMetadata.<provider>.images[index].
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`
}

// Base64 returns the generated file bytes as a base64 string, matching the
// TypeScript GeneratedFile base64 accessor.
func (f GeneratedFile) Base64() string {
	return base64.StdEncoding.EncodeToString(f.Data)
}

// Uint8Array returns the generated file bytes, matching the TypeScript
// GeneratedFile uint8Array accessor.
func (f GeneratedFile) Uint8Array() []byte {
	return f.Data
}

// StepResult represents the result of a single step in multi-step generation.
type StepResult struct {
	// CallID uniquely identifies the generateText/streamText call this step belongs to.
	CallID string `json:"callId,omitempty"`

	// Step number (0-indexed), matching the TypeScript SDK.
	StepNumber int `json:"stepNumber"`

	// AttemptID identifies the execution of this model step that wrote its
	// parts to a WorkflowAgent stream Writable (TS DoStreamStepResult
	// attemptId): every part that execution wrote carries it. Empty when
	// the step wrote to no Writable.
	AttemptID string `json:"attemptId,omitempty"`

	// ExperimentalSteeringMessages are the user messages sent with
	// ExperimentalSteering that were added to the input of this step. Empty
	// when the step received no steering messages. They are not part of the
	// step's response messages (TS experimental_steeringMessages).
	ExperimentalSteeringMessages []Message `json:"experimentalSteeringMessages,omitempty"`

	// Model identifies the provider and model ID that produced this step.
	Model StepModel `json:"model"`

	// Text generated in this step
	Text string `json:"text"`

	// Content contains all standardized content parts generated in this step.
	Content []ContentPart `json:"content,omitempty"`

	// Reasoning holds the reasoning/thinking content parts produced in this step.
	Reasoning []ReasoningContent `json:"reasoning,omitempty"`

	// ReasoningText is the concatenated text of all reasoning parts in this step.
	ReasoningText string `json:"reasoningText,omitempty"`

	// Files contains model-generated output files from this step.
	Files []GeneratedFileContent `json:"files,omitempty"`

	// Tool calls made in this step
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`

	// StaticToolCalls are tool calls from non-dynamic (typed) tools.
	StaticToolCalls []ToolCall `json:"staticToolCalls,omitempty"`

	// DynamicToolCalls are tool calls from dynamically registered tools.
	DynamicToolCalls []ToolCall `json:"dynamicToolCalls,omitempty"`

	// Tool results from this step: the results of successful calls only. A
	// failed call (execution error, invalid call, provider error result) is a
	// ToolErrorContent part in Content, as TS toolResults holds only
	// tool-result parts.
	ToolResults []ToolResult `json:"toolResults,omitempty"`

	// StaticToolResults are results from non-dynamic (typed) tools.
	StaticToolResults []ToolResult `json:"staticToolResults,omitempty"`

	// DynamicToolResults are results from dynamically registered tools.
	DynamicToolResults []ToolResult `json:"dynamicToolResults,omitempty"`

	// Finish reason for this step
	FinishReason FinishReason `json:"finishReason"`

	// Raw finish reason from the provider
	RawFinishReason string `json:"rawFinishReason,omitempty"`

	// Usage for this step
	Usage Usage `json:"usage"`

	// Performance contains deterministic timing and token-rate statistics for this step.
	Performance StepPerformance `json:"performance"`

	// Context management information (Anthropic-specific)
	ContextManagement interface{} `json:"contextManagement,omitempty"`

	// Warnings from this step
	Warnings []Warning `json:"warnings,omitempty"`

	// Sources contains citation or grounding references for this step.
	Sources []SourceContent `json:"sources,omitempty"`

	// Request contains metadata about the request sent to the provider.
	Request StepRequest `json:"request,omitempty"`

	// Response contains metadata about the response from the provider.
	Response StepResponse `json:"response,omitempty"`

	// ResponseMessages contains the assistant and tool messages generated in this step.
	// Deprecated: use Response.Messages instead.
	ResponseMessages []Message `json:"responseMessages,omitempty"`

	// ProviderMetadata holds provider-specific metadata for this step.
	ProviderMetadata map[string]interface{} `json:"providerMetadata,omitempty"`

	// ToolsContext is the per-tool context map in effect for this step.
	ToolsContext map[string]interface{} `json:"toolsContext,omitempty"`

	// RuntimeContext is the user-defined context in effect for this step.
	RuntimeContext interface{} `json:"runtimeContext,omitempty"`
}

// ReasoningFiles returns the reasoning file parts of the step's Content in
// order. TS StepResult.reasoning is Array<ReasoningPart | ReasoningFilePart>;
// Go's Reasoning field holds the reasoning parts and this method the
// reasoning file parts.
func (s StepResult) ReasoningFiles() []ReasoningFileContent {
	var out []ReasoningFileContent
	for _, p := range s.Content {
		switch v := p.(type) {
		case ReasoningFileContent:
			out = append(out, v)
		case *ReasoningFileContent:
			if v != nil {
				out = append(out, *v)
			}
		}
	}
	return out
}

// InsertLeadText returns parts with a TextContent{Text: text} inserted after the
// leading run of reasoning parts, or at the front when there are none.
//
// Providers report a response's primary text in GenerateResult.Text and only
// the remaining parts (reasoning, sources, files, tool calls) in
// GenerateResult.Content. TS exposes every part, text included, in `content`,
// in model order. Core uses this to rebuild that list: reasoning is emitted
// before the answer text by every provider, while sources, files and tool
// calls follow it.
func InsertLeadText(parts []ContentPart, text string) []ContentPart {
	i := 0
	for i < len(parts) {
		switch parts[i].(type) {
		case ReasoningContent, *ReasoningContent:
			i++
			continue
		}
		break
	}
	out := make([]ContentPart, 0, len(parts)+1)
	out = append(out, parts[:i]...)
	out = append(out, TextContent{Text: text})
	return append(out, parts[i:]...)
}
