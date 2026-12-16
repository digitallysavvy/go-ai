package prodia

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	promptutil "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// ProdiaLanguageModel implements the provider.LanguageModel interface for the
// Prodia img2img inference model (inference.nano-banana.img2img.v2).
//
// It accepts a text prompt (and an optional input image) via multipart
// form-data and returns a generated image together with an optional text
// description.  Because Prodia does not expose SSE for this endpoint,
// DoStream wraps DoGenerate and emits the result as a synchronous chunk
// sequence.
type ProdiaLanguageModel struct {
	prov    *Provider
	modelID string
}

// NewLanguageModel creates a new ProdiaLanguageModel for the given model ID.
func NewLanguageModel(prov *Provider, modelID string) *ProdiaLanguageModel {
	return &ProdiaLanguageModel{prov: prov, modelID: modelID}
}

// SpecificationVersion returns "v4" to match the TypeScript AI SDK specification.
func (m *ProdiaLanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider identifier for this model type.
// Matches the TypeScript SDK's config.provider value: "prodia.language".
func (m *ProdiaLanguageModel) Provider() string { return "prodia.language" }

// ModelID returns the model identifier.
func (m *ProdiaLanguageModel) ModelID() string { return m.modelID }

// SupportsTools returns false — Prodia img2img does not support tool calling.
func (m *ProdiaLanguageModel) SupportsTools() bool { return false }

// SupportsStructuredOutput returns false — the model does not support JSON
// schema output.
func (m *ProdiaLanguageModel) SupportsStructuredOutput() bool { return false }

// SupportsImageInput returns true — the model accepts an image as input.
func (m *ProdiaLanguageModel) SupportsImageInput() bool { return true }

// ProdiaLanguageProviderOptions contains Prodia-specific options for the
// language (img2img) model.
type ProdiaLanguageProviderOptions struct {
	// AspectRatio for the output image.
	// Must be one of: 1:1, 2:3, 3:2, 4:5, 5:4, 4:7, 7:4, 9:16, 16:9, 9:21, 21:9.
	AspectRatio string `json:"aspectRatio,omitempty"`
}

// extractLanguageProviderOptions reads Prodia-specific options from the
// provider options map supplied in GenerateOptions.
func extractLanguageProviderOptions(opts *provider.GenerateOptions) *ProdiaLanguageProviderOptions {
	if opts.ProviderOptions == nil {
		return nil
	}
	raw, ok := opts.ProviderOptions["prodia"]
	if !ok || raw == nil {
		return nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil
	}
	var o ProdiaLanguageProviderOptions
	if err := json.Unmarshal(jsonexact.Filter(b, &o), &o); err != nil {
		return nil
	}
	return &o
}

// DoGenerate sends the prompt (and optional image) to the Prodia API using
// multipart form-data and returns the generated content.
func (m *ProdiaLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: this model sends no tools or response format, so the body is the same with or without the guard (kept so a later schema field cannot send a typed nil as null).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateLanguageOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	currentDate := time.Now()
	var warnings []types.Warning

	// Warn about features this provider does not support.
	if opts.Temperature != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Message: "temperature is not supported"})
	}
	if opts.TopP != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topP", Message: "topP is not supported"})
	}
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK", Message: "topK is not supported"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed", Message: "seed is not supported"})
	}
	if opts.MaxTokens != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "maxOutputTokens", Message: "maxOutputTokens is not supported"})
	}
	if opts.StopSequences != nil { // TS !== undefined: an empty array counts
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "stopSequences", Message: "stopSequences is not supported"})
	}
	if opts.PresencePenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "presencePenalty", Message: "presencePenalty is not supported"})
	}
	if opts.FrequencyPenalty != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "frequencyPenalty", Message: "frequencyPenalty is not supported"})
	}
	if len(opts.Tools) > 0 {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "tools", Message: "tools is not supported"})
	}
	if opts.ToolChoice.Type != "" {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "toolChoice", Message: "toolChoice is not supported"})
	}
	if opts.ResponseFormat != nil && opts.ResponseFormat.Type != "text" {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "responseFormat", Message: "responseFormat is not supported"})
	}
	if opts.Reasoning != nil && *opts.Reasoning != types.ReasoningDefault {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "reasoning", Details: "This provider does not support reasoning configuration.", Message: "reasoning is not supported"})
	}

	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "prodia"); err != nil {
		return nil, err
	}
	provOpts := extractLanguageProviderOptions(opts)

	// Validate aspect ratio if provided.
	if provOpts != nil && provOpts.AspectRatio != "" {
		if !validAspectRatios[provOpts.AspectRatio] {
			return nil, fmt.Errorf("prodia: unsupported aspectRatio %q; valid values: 1:1, 2:3, 3:2, 4:5, 5:4, 4:7, 7:4, 9:16, 16:9, 9:21, 21:9", provOpts.AspectRatio)
		}
	}

	// Extract text prompt and optional image from the message history.
	imageFile, err := lastUserImageFile(opts.Prompt)
	if err != nil {
		return nil, err
	}
	prompt, imageData, imageMIME := extractPromptAndImage(opts.Prompt)
	if imageFile != nil {
		switch imageFile.FileData.Type {
		case types.FileDataTypeData:
			imageData = imageFile.FileData.Data
			if imageData == nil {
				imageData = []byte{} // TS `if (imageBytes)`: an empty image is still sent
			}
			imageMIME = imageFile.MediaType
		case types.FileDataTypeURL:
			// TS fetches URL image parts and sends the bytes.
			imageData, err = fetchImageURL(ctx, imageFile.FileData.URL)
			if err != nil {
				return nil, err
			}
			imageMIME = imageFile.MediaType
		}
		if !fileutil.IsFullMediaType(imageMIME) { // TS isFullMediaType: "image", "image/" and "image/*" are not
			// TS detectMediaType({ data, topLevelType: 'image' }), else image/png.
			imageMIME = "image/png"
			if detected, ok := fileutil.DetectMediaTypeSignature(imageData, "image"); ok {
				imageMIME = detected
			}
		}
	}

	jobConfig := map[string]interface{}{
		"prompt":           prompt,
		"include_messages": true,
	}
	if provOpts != nil && provOpts.AspectRatio != "" {
		jobConfig["aspect_ratio"] = provOpts.AspectRatio
	}

	reqBody := map[string]interface{}{
		"type":   m.modelID,
		"config": jobConfig,
	}

	// Build the multipart request (img2img always uses multipart/form-data).
	buf, contentType, err := buildMultipartJobRequest(reqBody, imageData, imageMIME)
	if err != nil {
		return nil, fmt.Errorf("prodia: failed to build multipart request: %w", err)
	}

	respBody, respHeaders, err := postMultipartToProdia(ctx, m.prov.client, buf, contentType, "multipart/form-data", opts.Headers)
	if err != nil {
		return nil, internalhttp.UnwrapFetchRejection(err) // TS postFormDataToApi lets transport and API errors propagate unchanged
	}

	// TS response.headers.get('content-type') ?? '': without a boundary
	// in the header the response fails (the body is not sniffed).
	jobResp, outputs, err := parseMultipartOutputs(providerutils.FetchHeaderText(respHeaders, "Content-Type"), respBody)
	if err != nil {
		return nil, err
	}

	result := &types.GenerateResult{
		FinishReason: "stop",
		Warnings:     warnings,
		ProviderMetadata: map[string]interface{}{
			"prodia": buildProdiaProviderMetadata(jobResp),
		},
		ResponseMetadata: &types.ResponseMetadata{Timestamp: currentDate, ModelID: m.modelID, Headers: providerutils.ExtractHeaders(respHeaders)},
		ResponseHeaders:  providerutils.ExtractHeaders(respHeaders),
	}

	// TS content order: the text (the last text part) first, then every image.
	var files []types.ContentPart
	hasText := false
	for _, out := range outputs {
		if out.isText {
			// TS new TextDecoder().decode(part.body).
			result.Text = promptutil.DecodeUTF8Text(out.data)
			hasText = true
			continue
		}
		files = append(files, types.GeneratedFileContent{MediaType: out.mediaType, Data: out.data})
	}
	// TS `textContent !== undefined`: an empty text part is still a text part.
	if hasText {
		result.Content = append(result.Content, types.TextContent{Text: result.Text})
	}
	result.Content = append(result.Content, files...)

	return result, nil
}

// DoStream wraps DoGenerate and emits its result as a synchronous stream.
// Prodia does not expose SSE for this model.
func (m *ProdiaLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	// No test can observe this guard today: this model sends no tools or response format, so the body is the same with or without the guard (kept so a later schema field cannot send a typed nil as null).
	opts = providerutils.WithoutTypedNilSchemas(opts)
	gr, err := m.DoGenerate(ctx, opts)
	if err != nil {
		return nil, err
	}

	var chunks []*provider.StreamChunk

	// stream-start carries any warnings.
	chunks = append(chunks, &provider.StreamChunk{
		Type:     provider.ChunkTypeStreamStart,
		Warnings: gr.Warnings,
	})

	// TS doStream emits response-metadata (modelId, timestamp) right after
	// stream-start.
	if gr.ResponseMetadata != nil {
		chunks = append(chunks, &provider.StreamChunk{
			Type: provider.ChunkTypeResponseMetadata,
			ResponseMetadata: &provider.ResponseMetadata{
				ModelID:   gr.ResponseMetadata.ModelID,
				Timestamp: gr.ResponseMetadata.Timestamp,
			},
		})
	}

	// TS doStream walks result.content in order: a text part (even an empty
	// one) becomes a text block, a file part a file chunk.
	for _, part := range gr.Content {
		switch p := part.(type) {
		case types.TextContent:
			const blockID = "text-0"
			chunks = append(chunks,
				&provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: blockID},
				&provider.StreamChunk{Type: provider.ChunkTypeText, ID: blockID, Text: p.Text},
				&provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: blockID},
			)
		case types.GeneratedFileContent:
			cp := p
			chunks = append(chunks, &provider.StreamChunk{
				Type:                 provider.ChunkTypeFile,
				GeneratedFileContent: &cp,
			})
		}
	}

	// Finish chunk — mirror TS: include providerMetadata on the finish event.
	var finishMeta json.RawMessage
	if gr.ProviderMetadata != nil {
		if b, err := jsonstr.Marshal(gr.ProviderMetadata); err == nil {
			finishMeta = b
		}
	}
	chunks = append(chunks, &provider.StreamChunk{
		Type:             provider.ChunkTypeFinish,
		FinishReason:     gr.FinishReason,
		Usage:            &gr.Usage,
		ProviderMetadata: finishMeta,
	})

	return &prodiaTextStream{chunks: chunks}, nil
}

// maxPromptImageBytes bounds a fetched URL image (untrusted remote input).
const maxPromptImageBytes = 50 << 20

// lastUserImageFile returns the first image file part (any file-data shape) of
// the last user message, normalized. Provider-reference and text image parts
// are unsupported (TS prodia-language-model.ts).
func lastUserImageFile(p types.Prompt) (*types.FileContent, error) {
	if p.IsSimple() {
		return nil, nil
	}
	for i := len(p.Messages) - 1; i >= 0; i-- {
		if p.Messages[i].Role != types.RoleUser {
			continue
		}
		for _, part := range p.Messages[i].Content {
			fc, ok := part.(types.FileContent)
			if !ok {
				continue
			}
			n, err := promptutil.NormalizeFileContent(fc)
			if err != nil {
				return nil, err
			}
			mt := n.MediaType
			if mt != "image" && !strings.HasPrefix(mt, "image/") {
				continue
			}
			switch n.FileData.Type {
			case types.FileDataTypeReference:
				return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "file parts with provider references"}
			case types.FileDataTypeText:
				return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "text file parts"}
			}
			return &n, nil
		}
		break
	}
	return nil, nil
}

// promptImageDownloadOptions returns the options for fetching a URL image
// part. The URL is caller-supplied, so it goes through the SSRF-validated
// download path (private/loopback targets are refused at connect time and on
// every redirect) with a size cap. A variable so tests can reach a loopback
// httptest server.
var promptImageDownloadOptions = func() fileutil.DownloadOptions {
	opts := fileutil.DefaultDownloadOptions()
	opts.MaxSize = maxPromptImageBytes
	opts.Timeout = fileutil.NoTimeout // TS download sets no timeout
	return opts
}

func fetchImageURL(ctx context.Context, rawURL string) ([]byte, error) {
	opts := promptImageDownloadOptions()
	// TS `await fetchFn(part.data.url.toString())` then arrayBuffer(): no SDK
	// user-agent tag, and the body is read whatever the status. The URL is
	// still validated (security is not traded for parity).
	opts.RawFetch = true
	return fileutil.Download(ctx, rawURL, opts)
}

// extractPromptAndImage walks the message prompt and returns:
//   - the combined text prompt (system message prepended to last user text)
//   - the raw bytes of the first image found in the last user message (nil if none)
//   - the MIME type of that image (empty if none)
func extractPromptAndImage(prompt types.Prompt) (string, []byte, string) {
	// Prompt.System is the system message of a prompt that carries one outside
	// Messages (TS has it as a system-role message); a system message in
	// Messages comes later and wins, like TS's last-system-message loop.
	if prompt.IsSimple() {
		if prompt.System != "" {
			return prompt.System + "\n" + prompt.Text, nil, ""
		}
		return prompt.Text, nil, ""
	}

	systemMsg := prompt.System
	var userText string
	var imageData []byte
	var imageMIME string

	// Collect the system message.
	for _, msg := range prompt.Messages {
		if msg.Role == types.RoleSystem {
			for _, part := range msg.Content {
				if tc, ok := part.(types.TextContent); ok {
					systemMsg = tc.Text
				}
			}
		}
	}

	// Find the last user message and extract text + image.
	for i := len(prompt.Messages) - 1; i >= 0; i-- {
		msg := prompt.Messages[i]
		if msg.Role != types.RoleUser {
			continue
		}
		for _, part := range msg.Content {
			switch p := part.(type) {
			case types.TextContent:
				if userText != "" {
					userText += "\n"
				}
				userText += p.Text
			case types.FileContent:
				if imageData == nil && strings.HasPrefix(p.MimeType, "image/") {
					imageData = p.Data
					imageMIME = p.MimeType
				}
			case types.ImageContent:
				if imageData == nil {
					imageData = p.Image
					imageMIME = p.MimeType
					if imageMIME == "" {
						imageMIME = "image/png"
					}
				}
			}
		}
		break
	}

	combined := userText
	if systemMsg != "" {
		combined = systemMsg + "\n" + userText
	}
	return combined, imageData, imageMIME
}

// prodiaTextStream is a synchronous provider.TextStream backed by a pre-built
// slice of StreamChunks.  Used by ProdiaLanguageModel.DoStream.
type prodiaTextStream struct {
	chunks []*provider.StreamChunk
	pos    int
	// closed is set by Close, which may run on another goroutine while
	// Next is consuming the stream (StreamTextResult.Close).
	closed atomic.Bool
}

func (s *prodiaTextStream) Next() (*provider.StreamChunk, error) {
	if s.closed.Load() || s.pos >= len(s.chunks) {
		return nil, io.EOF
	}
	chunk := s.chunks[s.pos]
	s.pos++
	return chunk, nil
}

func (s *prodiaTextStream) Err() error   { return nil }
func (s *prodiaTextStream) Close() error { s.closed.Store(true); return nil }
