package cerebras

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// LanguageModel applies Cerebras-specific parity fixes on top of the
// OpenAI-compatible chat model.
type LanguageModel struct {
	base provider.LanguageModel
}

func (m *LanguageModel) SpecificationVersion() string { return m.base.SpecificationVersion() }
func (m *LanguageModel) Provider() string             { return "cerebras.chat" }
func (m *LanguageModel) ModelID() string              { return m.base.ModelID() }
func (m *LanguageModel) SupportsTools() bool          { return m.base.SupportsTools() }
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}
func (m *LanguageModel) SupportsImageInput() bool { return m.base.SupportsImageInput() }

func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	opts, err := applyQueueThresholdHeader(opts)
	if err != nil {
		return nil, err
	}
	// The option warnings (the deprecated openai-compatible key) are the
	// base model's own; TS reports them once.
	ctx, _, err = m.withCerebrasOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	result, err := m.base.DoGenerate(ctx, opts)
	if err != nil || result == nil {
		return result, parseCerebrasProviderError(err)
	}
	// TS request.body is the transformed body (transformRequestBody), so
	// the per-call extras cerebrasTransformTransport merged on the wire are
	// in the reported request too.
	if extras, ok := ctx.Value(cerebrasOptionsContextKey{}).(cerebrasRequestExtras); ok {
		applyCerebrasRequestExtras(result.RawRequest, extras)
	}
	// TS isStructuredOutputWithToolCallsFinishReason compares the raw
	// reason: a legacy `function_call` finish keeps its tool calls.
	if cerebrasJSONMode(opts) && result.Text != "" && result.RawFinishReason == "tool_calls" {
		result.ToolCalls = nil
		result.FinishReason = types.FinishReasonStop
	}
	return result, nil
}

func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	opts, err := applyQueueThresholdHeader(opts)
	if err != nil {
		return nil, err
	}
	ctx, _, err = m.withCerebrasOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	stream, err := m.base.DoStream(ctx, opts)
	if err != nil {
		return nil, parseCerebrasProviderError(err)
	}
	if extras, ok := ctx.Value(cerebrasOptionsContextKey{}).(cerebrasRequestExtras); ok {
		if rb, ok := stream.(provider.StreamRequestBody); ok {
			applyCerebrasRequestExtras(rb.RequestBody(), extras)
		}
	}
	if !cerebrasJSONMode(opts) {
		return stream, nil
	}
	return &cerebrasStream{inner: stream}, nil
}

// withCerebrasOptions resolves providerOptions.cerebras and, when present,
// attaches it to ctx so cerebrasTransformTransport can merge the
// corresponding wire fields into the serialized request body. See
// cerebrasOptionsContextKey for why this goes through context rather than a
// hook on the base model.
func (m *LanguageModel) withCerebrasOptions(ctx context.Context, opts *provider.GenerateOptions) (context.Context, []types.Warning, error) {
	extras, warnings := resolveCerebrasOptions(opts)
	if len(extras) == 0 {
		return ctx, warnings, nil
	}
	// An extra that cannot be encoded fails the call before any request: the
	// transport used to send the body without the extras when it could not
	// merge them (round 116, class "dropped"). A func or chan member is
	// omitted, as JSON.stringify omits it, and the other extras still apply.
	if err := cerebrasEncodableExtras(extras); err != nil {
		return ctx, warnings, err
	}
	if len(extras) == 0 {
		return ctx, warnings, nil
	}
	return context.WithValue(ctx, cerebrasOptionsContextKey{}, extras), warnings, nil
}

// cerebrasJSONMode is TS `responseFormat?.type === 'json'` (a text response
// format, or none, never triggers the structured-output normalization).
func cerebrasJSONMode(opts *provider.GenerateOptions) bool {
	return opts != nil && providerutils.IsJSONResponseFormat(opts.ResponseFormat)
}

type cerebrasStream struct {
	inner    provider.TextStream
	seenText bool
}

func (s *cerebrasStream) Next() (*provider.StreamChunk, error) {
	for {
		chunk, err := s.inner.Next()
		if err != nil || chunk == nil {
			return chunk, err
		}
		switch chunk.Type {
		case provider.ChunkTypeText:
			if chunk.Text != "" {
				s.seenText = true
			}
			return chunk, nil
		case provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputDelta, provider.ChunkTypeToolInputEnd, provider.ChunkTypeToolCall:
			if s.seenText {
				continue
			}
			return chunk, nil
		case provider.ChunkTypeFinish:
			// TS: a `tool_calls` finish after structured-output text is the
			// final answer, so the unified reason becomes `stop` (the raw
			// reason is kept).
			if s.seenText && chunk.RawFinishReason == "tool_calls" {
				fixed := *chunk
				fixed.FinishReason = types.FinishReasonStop
				return &fixed, nil
			}
			return chunk, nil
		default:
			return chunk, nil
		}
	}
}

func (s *cerebrasStream) Close() error { return s.inner.Close() }
func (s *cerebrasStream) Err() error   { return s.inner.Err() }

// RequestBody implements provider.StreamRequestBody by delegating to inner
// when inner implements it, so wrapping the base OpenAI-compatible stream
// doesn't hide the capability (hand-off: "stream request body field").
func (s *cerebrasStream) RequestBody() interface{} {
	if rb, ok := s.inner.(provider.StreamRequestBody); ok {
		return rb.RequestBody()
	}
	return nil
}

// RequestURL implements provider.StreamRequestURL by delegating to the
// wrapped stream.
func (s *cerebrasStream) RequestURL() string {
	if ru, ok := s.inner.(provider.StreamRequestURL); ok {
		return ru.RequestURL()
	}
	return ""
}

// ResponseHeaders implements provider.StreamResponseHeaders by delegating to
// the wrapped stream (TS doStream response.headers, review round 87e).
func (s *cerebrasStream) ResponseHeaders() map[string]string {
	if rh, ok := s.inner.(provider.StreamResponseHeaders); ok {
		return rh.ResponseHeaders()
	}
	return nil
}
