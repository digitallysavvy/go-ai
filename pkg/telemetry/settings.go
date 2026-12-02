// Package telemetry provides OpenTelemetry integration for the AI SDK.
// It allows tracking and monitoring of AI operations including generation,
// embedding, and streaming with customizable spans and attributes.
//
// # Credential redaction contract
//
// Every event leaves the Fire* dispatchers through FilterEvent, which ends in
// redactCredentials; the integrations (spans, custom integrations) and the
// diagnostic channel only ever see that telemetry-only copy. The provider
// request and the values returned to the application keep the real
// credentials. What is redacted (TS redact-telemetry-credentials.ts,
// redact-openai-tool-credentials.ts, redact-tool-definition.ts,
// redact-google-tool-credentials.ts, redact-gateway-request-credentials.ts at
// ai@7.0.187, where TS has a rule):
//
//   - Provider tool definitions (event Tools / StepTools; JSON tool
//     definitions with `id` and `args`; the typed OpenAI config kept in a
//     tool's ProviderOptions): openai.mcp `authorization` (any non-null
//     value) and every header value (names kept); openai.code_interpreter
//     `container` and openai.shell `environment`: the `value` of each
//     network policy domain secret; google.mcp_server: every header value.
//   - Request / response Body (event Request, Response, Responses,
//     FinalResponse, and the same in Steps / FinalStep): the OpenAI Responses
//     wire tools (`type` mcp, code_interpreter, shell, with `network_policy` /
//     `domain_secrets`), Google Interactions `mcp_server` headers, forwarded
//     provider tool definitions (`id` and `args`), all in the body's `tools`;
//     and every value (leaves) under `providerOptions.gateway.byok` and under
//     each `requests[].options.providerOptions.gateway.byok` (provider names
//     and the shape stay). TS applies these only to bodies a provider
//     annotated; Go has no annotation and applies them to every body (known
//     difference).
//   - Errors: a DownloadError's URL (signed query strings).
//   - Headers (event Headers, request / response metadata headers, a provider
//     error's ResponseHeaders, hence ai.request.headers.* spans): the value of
//     every credential header (IsCredentialHeader) becomes "[redacted]", the
//     name stays. TS records them as given; Go redacts (security over parity).
//   - Stricter than TS (security over parity): the call-level event
//     ProviderOptions field gets the same gateway.byok rule; header values and
//     domain secrets that are typed values the redactor cannot read are
//     replaced, and so is any body or tool value it cannot read.
//
// Not redacted, by contract (TS parity): prompts, messages and their provider
// options, tool call inputs and results, user context, the
// ResponseBody text of a provider error, and any credential in a body outside
// the positions above (other headers, form fields, query strings,
// `server_url`).
//
// A text body (string, []byte, json.RawMessage) is classified by structure,
// never by substring: after an optional byte order mark and JSON whitespace,
// (1) a text starting with `{`, `[` or `"` must be one or more JSON values
// (one value, JSON Lines, concatenated values); each is decoded, redacted on
// the decoded tree and re-encoded in place only when something changed, and
// a text that does not decode (truncated, trailing bytes, nested past the
// decoder's 10000 levels) is replaced whole by "[redacted]"; (2) a text of
// server-sent-event lines has each `data:` payload that starts with `{`, `[`
// or `"` handled the same way (`[DONE]` is kept); (3) anything else (binary,
// multipart, form, plain text) is returned unchanged. A repeated object key
// keeps its last value in the decoded view, so a value in which a credential
// position (`tools`, `providerOptions`, `requests` of an object, and
// everything below them) repeats a key is re-encoded from that view and the
// earlier values are dropped; a repeated key anywhere else is no credential
// position, and the text is kept as it is. A JSON
// string that holds JSON is opened up to three levels. Invalid UTF-8 in a
// re-encoded value becomes U+FFFD. Typed Go bodies (maps, structs) are read
// through their JSON form, one that cannot be read is replaced; text held in a
// named string / byte type or behind pointers is read as text; a list is a
// list of bodies, each element read on its own. Fields promoted from an
// embedded event (DecideEndEvent embeds DecideStartEvent) are redacted like
// the event's own. Cost is
// linear in the size of the text.
package telemetry

import (
	"context"
)

// SpanType identifies the OTel span being created for custom enrichment.
type SpanType string

const (
	SpanTypeOperation     SpanType = "operation"
	SpanTypeStep          SpanType = "step"
	SpanTypeLanguageModel SpanType = "languageModel"
	SpanTypeTool          SpanType = "tool"
	SpanTypeEmbedding     SpanType = "embedding"
	SpanTypeReranking     SpanType = "reranking"
	SpanTypeDecision      SpanType = "experimental_decision"
	SpanTypeExtraction    SpanType = "experimental_extraction"
)

// EnrichSpanOptions describes a span that is about to be created. The
// OpenTelemetry (GenAI) integration passes what TS enrichSpan receives: the
// call's operation (for example "ai.streamText"; a decision model call has its
// own operation id), the call ID, and the call's runtime context (none for
// object and audio calls).
type EnrichSpanOptions struct {
	SpanType       SpanType
	OperationType  string
	CallID         string
	RuntimeContext map[string]interface{}
}

// EnrichSpanFunc returns custom attributes for a span when it is created.
// SDK-managed attributes win if a custom key overlaps with an SDK key.
type EnrichSpanFunc func(context.Context, EnrichSpanOptions) map[string]interface{}

// Options configures telemetry for AI operations.
// Telemetry is active by default when integrations are registered. Set
// IsEnabled to Bool(false) on per-call options to opt out.
type Options struct {
	// IsEnabled controls whether telemetry is active.
	// nil means enabled, matching the TypeScript SDK's optional isEnabled field.
	IsEnabled *bool

	// RecordInputs controls whether input data (prompts, messages, tool
	// arguments, embedding values, rerank documents) is recorded in spans.
	// nil means record, as an omitted recordInputs in TS; set it to
	// Bool(false) to keep inputs out of spans, for example to avoid
	// recording sensitive information, to reduce data transfers, or to
	// increase performance. Read it with ShouldRecordInputs.
	RecordInputs *bool

	// RecordOutputs controls whether output data (generated text, objects,
	// tool results, embeddings) is recorded in spans. nil means record, as an
	// omitted recordOutputs in TS; set it to Bool(false) to keep outputs out
	// of spans. Read it with ShouldRecordOutputs.
	RecordOutputs *bool

	// FunctionID is an identifier for grouping telemetry data by function or operation.
	FunctionID string

	// EnrichSpan adds custom attributes to OTel spans as they are created.
	// SDK-managed attributes override custom attributes on key collisions.
	EnrichSpan EnrichSpanFunc

	// IncludeRuntimeContext lists top-level runtime context keys that should be
	// included in telemetry. Context is excluded by default.
	IncludeRuntimeContext map[string]bool

	// IncludeToolsContext lists top-level tool context keys that should be
	// included in telemetry per tool. Context is excluded by default.
	IncludeToolsContext map[string]map[string]bool

	// Integrations are per-call telemetry integrations. When non-nil, they
	// replace the globally registered integrations for this call, as TS
	// `integrations` does: an empty, non-nil slice means no integrations
	// (nothing is emitted for the call). nil uses the global integrations.
	// (v0.5.x treated an empty slice like nil.)
	Integrations []TelemetryIntegration
}

// Settings configures telemetry for AI operations.
//
// Deprecated: use Options.
type Settings = Options

// DefaultSettings returns Settings with sensible defaults.
func DefaultSettings() *Settings {
	return &Settings{
		IsEnabled:     Bool(true),
		RecordInputs:  Bool(true),
		RecordOutputs: Bool(true),
	}
}

// Bool returns a bool pointer for optional telemetry fields.
func Bool(v bool) *bool {
	return &v
}

// ShouldRecordInputs reports whether inputs are recorded: true unless
// RecordInputs is set to false. A nil *Options records inputs.
func (s *Options) ShouldRecordInputs() bool {
	return s == nil || s.RecordInputs == nil || *s.RecordInputs
}

// ShouldRecordOutputs reports whether outputs are recorded: true unless
// RecordOutputs is set to false. A nil *Options records outputs.
func (s *Options) ShouldRecordOutputs() bool {
	return s == nil || s.RecordOutputs == nil || *s.RecordOutputs
}

// Enabled reports whether telemetry should run for settings.
func Enabled(settings *Settings) bool {
	return settings == nil || settings.IsEnabled == nil || *settings.IsEnabled
}

// WithEnabled returns a copy of Settings with IsEnabled set to the given value.
func (s *Settings) WithEnabled(enabled bool) *Settings {
	copy := *s
	copy.IsEnabled = Bool(enabled)
	return &copy
}

// WithRecordInputs returns a copy of Settings with RecordInputs set to the given value.
func (s *Settings) WithRecordInputs(record bool) *Settings {
	copy := *s
	copy.RecordInputs = Bool(record)
	return &copy
}

// WithRecordOutputs returns a copy of Settings with RecordOutputs set to the given value.
func (s *Settings) WithRecordOutputs(record bool) *Settings {
	copy := *s
	copy.RecordOutputs = Bool(record)
	return &copy
}

// WithFunctionID returns a copy of Settings with FunctionID set to the given value.
func (s *Settings) WithFunctionID(id string) *Settings {
	copy := *s
	copy.FunctionID = id
	return &copy
}

// WithTracer no longer exists: Options.Tracer was removed (9b47dea) because a
// single process-wide field could not express "each registered integration
// gets its own tracer." Configure a tracer on the integration itself instead:
// telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: t})
// or telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: t}).
