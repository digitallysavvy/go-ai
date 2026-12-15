package replicate

import (
	"context"
	"fmt"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"io"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// LanguageModel implements the provider.LanguageModel interface for Replicate
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Replicate language model
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	return &LanguageModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *LanguageModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *LanguageModel) Provider() string {
	return "replicate"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return false
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return false
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	return false
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("replicate", opts.ProviderOptions["replicate"]); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: this model sends no tools or response format, so the body is the same with or without the guard (kept so a later schema field cannot send a typed nil as null).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	reqBody := m.buildRequestBody(opts)

	// Create prediction
	resp, err := m.provider.client.Do(ctx, internalhttp.Request{Method: "POST", Path: "/predictions", Body: reqBody, Headers: opts.Headers})
	if err != nil {
		return nil, err // TS postJsonToApi lets a transport failure propagate unchanged
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, internalhttp.StatusProviderErrorFrom("replicate", resp.StatusError(resp.Body))
	}

	var prediction replicatePrediction
	if err := jsonexact.Unmarshal([]byte(textdecode.UTF8(resp.Body)), &prediction); err != nil {
		return nil, fmt.Errorf("failed to decode prediction response: %w", err)
	}

	// Poll for completion
	prediction, err = m.pollPrediction(ctx, prediction.ID, opts.Headers)
	if err != nil {
		return nil, err
	}

	result := m.convertResponse(prediction)
	result.Warnings = append(result.Warnings, unsupportedToolWarnings(opts)...)
	return result, nil
}

// unsupportedToolWarnings names what this model cannot do with the tools and the
// tool choice of the call (the same two warnings TS gives the completion models):
// a restriction the caller wrote is never dropped silently.
func unsupportedToolWarnings(opts *provider.GenerateOptions) []types.Warning {
	var warnings []types.Warning
	if len(opts.Tools) > 0 {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "tools"})
	}
	if opts.ToolChoice.Type != "" {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "toolChoice"})
	}
	return warnings
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("replicate", opts.ProviderOptions["replicate"]); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: this model sends no tools or response format, so the body is the same with or without the guard (kept so a later schema field cannot send a typed nil as null).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	// Replicate supports streaming, but for simplicity we simulate it
	result, err := m.DoGenerate(ctx, opts)
	if err != nil {
		return nil, err
	}

	stream := &replicateStream{
		result:   result,
		position: 0,
		done:     false,
	}

	return stream, nil
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions) map[string]interface{} {
	// Build prompt from messages
	var promptText string
	if opts.Prompt.System != "" {
		promptText += fmt.Sprintf("System: %s\n", opts.Prompt.System)
	}
	if opts.Prompt.IsMessages() {
		for _, msg := range opts.Prompt.Messages {
			content := ""
			for _, c := range msg.Content {
				if tc, ok := c.(types.TextContent); ok {
					content += tc.Text
				}
			}

			switch msg.Role {
			case "system":
				promptText += fmt.Sprintf("System: %s\n", content)
			case "user":
				promptText += fmt.Sprintf("User: %s\n", content)
			case "assistant":
				promptText += fmt.Sprintf("Assistant: %s\n", content)
			}
		}
		promptText += "Assistant: "
	} else if opts.Prompt.IsSimple() {
		promptText += opts.Prompt.Text
	}

	input := map[string]interface{}{
		"prompt": promptText,
	}

	if opts.Temperature != nil {
		input["temperature"] = *opts.Temperature
	}

	if opts.MaxTokens != nil {
		input["max_tokens"] = *opts.MaxTokens
	}

	if opts.TopP != nil {
		input["top_p"] = *opts.TopP
	}

	return map[string]interface{}{
		"version": m.modelID,
		"input":   input,
	}
}

func (m *LanguageModel) pollPrediction(ctx context.Context, predictionID string, headers map[string]string) (replicatePrediction, error) {
	maxAttempts := 60
	pollInterval := 2 * time.Second

	for i := 0; i < maxAttempts; i++ {
		select {
		case <-ctx.Done():
			return replicatePrediction{}, ctx.Err()
		default:
		}

		resp, err := m.provider.client.Do(ctx, internalhttp.Request{Method: "GET", Path: "/predictions/" + providerutils.EncodePathSegment(predictionID), Headers: headers}) // the ID is response data: one path segment, as the image model's cancel URL
		if err != nil {
			return replicatePrediction{}, err
		}
		// A non-2xx poll response is an API error, not a prediction still in
		// progress (its body would otherwise decode to an empty status and the
		// loop would spin until the attempt limit).
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return replicatePrediction{}, internalhttp.StatusProviderErrorFrom("replicate", resp.StatusError(resp.Body))
		}

		var prediction replicatePrediction
		if err := jsonexact.Unmarshal([]byte(textdecode.UTF8(resp.Body)), &prediction); err != nil {
			return replicatePrediction{}, fmt.Errorf("failed to decode prediction: %w", err)
		}

		if prediction.Status == "succeeded" {
			return prediction, nil
		}

		if prediction.Status == "failed" || prediction.Status == "canceled" {
			return replicatePrediction{}, providererrors.NewInvalidResponseDataError(
				prediction,
				fmt.Sprintf("Replicate generation %s: %s", prediction.Status, replicateErrorOrUnknown(optionalString(prediction.Error))),
			)
		}

		// select on ctx.Done() during the wait (not a plain time.Sleep), so
		// cancellation/timeout is honored promptly instead of being delayed
		// by up to a full poll interval (mirrors revai's pollJobStatus).
		if err := m.provider.pollWait(ctx, pollInterval); err != nil {
			return replicatePrediction{}, err
		}
	}

	return replicatePrediction{}, fmt.Errorf("prediction timed out after %d attempts", maxAttempts)
}

// optionalString is nil for "" (this Go-only model has no nullish distinction).
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (m *LanguageModel) convertResponse(prediction replicatePrediction) *types.GenerateResult {
	var text string

	// Output can be a string or array of strings
	switch v := prediction.Output.(type) {
	case string:
		text = v
	case []interface{}:
		for _, item := range v {
			if str, ok := item.(string); ok {
				text += str
			}
		}
	}

	return &types.GenerateResult{
		Text:         text,
		FinishReason: types.FinishReasonStop,
		Usage:        types.Usage{}, // Replicate doesn't provide token counts
	}
}

type replicatePrediction struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Output interface{} `json:"output"`
	Error  string      `json:"error"`
}

type replicateStream struct {
	result   *types.GenerateResult
	position int
	done     bool
	// closed is set by Close, which may run on another goroutine while
	// Next is consuming the stream (StreamTextResult.Close).
	closed atomic.Bool
}

func (s *replicateStream) Next() (*provider.StreamChunk, error) {
	if s.done || s.closed.Load() {
		// TextStream contract: io.EOF once complete or closed.
		return nil, io.EOF
	}

	// Emit text in chunks
	chunkSize := 10
	text := s.result.Text

	if s.position >= len(text) {
		s.done = true
		return &provider.StreamChunk{
			Type:         provider.ChunkTypeFinish,
			Text:         "",
			FinishReason: s.result.FinishReason,
			Usage:        &s.result.Usage,
		}, nil
	}

	end := s.position + chunkSize
	if end > len(text) {
		end = len(text)
	}
	// Never split a multi-byte rune: an invalid-UTF-8 delta would be
	// corrupted (U+FFFD) when the chunk is JSON-encoded downstream.
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}

	chunk := text[s.position:end]
	s.position = end

	return &provider.StreamChunk{
		Type: provider.ChunkTypeText,
		Text: chunk,
	}, nil
}

func (s *replicateStream) Err() error {
	return nil
}

func (s *replicateStream) Close() error {
	s.closed.Store(true)
	return nil
}
