package cartesia

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TranscriptionModel implements provider.TranscriptionModel for Cartesia's
// batch transcription flow (POST /stt), and provider.TranscriptionStreamer
// (see transcription_stream.go) for Ink 2's realtime WebSocket flow.
//
// Every model except ink-whisper (and "ink-whisper-*" snapshots) is a STREAMING-only realtime
// transcription model (WebSocket-based, over /stt/websocket and
// /stt/turns/websocket); DoTranscribe rejects it, matching the TypeScript
// SDK's UnsupportedFunctionalityError for non-streaming use of that model.
// Use DoStream for ink-2 instead.
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// SpecificationVersion returns the specification version.
func (m *TranscriptionModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *TranscriptionModel) Provider() string { return "cartesia.transcription" }

// ModelID returns the model ID.
func (m *TranscriptionModel) ModelID() string { return m.modelID }

// isStreamingTranscriptionModelID mirrors the TypeScript SDK's
// isStreamingTranscriptionModelId.
func isStreamingTranscriptionModelID(modelID string) bool {
	// Ink Whisper (including dated snapshots such as "ink-whisper-2025-06-04")
	// is the known batch-only model family. Future IDs inherit the current
	// streaming protocol regardless of their name.
	return modelID != ModelInkWhisper && !strings.HasPrefix(modelID, "ink-whisper-")
}

type cartesiaTranscriptionResponse struct {
	Text     string   `json:"text"`
	Language *string  `json:"language"`
	Duration *float64 `json:"duration"`
	Words    []struct {
		Word  string  `json:"word"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"words"`
}

// DoTranscribe performs batch speech-to-text transcription via POST /stt.
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if isStreamingTranscriptionModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "non-streaming transcription with " + m.modelID}
	}
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	currentDate := time.Now()

	body, contentType, warnings, err := m.buildMultipartBody(opts)
	if err != nil {
		return nil, err
	}

	var response cartesiaTranscriptionResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaCartesiaTranscription),
		Method:           http.MethodPost,
		Path:             "/stt",
		Body:             body,
		Headers:          internalhttp.MergeHeaders(opts.Headers, map[string]string{"Content-Type": contentType}),
	}, &response)
	if err != nil {
		return nil, handleError(err)
	}

	segments := make([]types.TranscriptionTimestamp, 0, len(response.Words))
	for _, word := range response.Words {
		segments = append(segments, types.TranscriptionTimestamp{
			Text:  word.Word,
			Start: word.Start,
			End:   word.End,
		})
	}

	result := &types.TranscriptionResult{
		Text:       response.Text,
		Segments:   segments,
		Timestamps: segments,
		Warnings:   warnings,
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(httpResp.Headers),
			Body:      providerutils.RawJSONBody(httpResp.Body),
		},
	}
	if response.Language != nil {
		result.Language = *response.Language
	}
	if response.Duration != nil {
		result.DurationInSeconds = response.Duration
		result.Usage = types.TranscriptionUsage{DurationSeconds: *response.Duration}
	}
	return result, nil
}

func (m *TranscriptionModel) buildMultipartBody(opts *provider.TranscriptionOptions) (*bytes.Buffer, string, []types.Warning, error) {
	warnings := []types.Warning{}
	if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
		return nil, "", nil, err
	}
	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "cartesia"); err != nil {
		return nil, "", nil, err
	}
	cartesiaOpts := extractTranscriptionModelOptions(opts.ProviderOptions)

	if cartesiaOpts != nil && cartesiaOpts.Streaming != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "providerOptions.cartesia.streaming",
			Details: "Cartesia batch transcription does not support streaming options.",
		})
	}

	audio := opts.Audio
	if len(audio) == 0 && opts.AudioBase64 != "" {
		decoded, err := fileutil.ConvertBase64ToBytes(opts.AudioBase64)
		if err != nil {
			return nil, "", nil, fmt.Errorf("cartesia: failed to decode base64 audio: %w", err)
		}
		audio = decoded
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	if err := providerutils.WriteFormDataField(writer, "model", m.modelID); err != nil {
		return nil, "", nil, err
	}

	part, err := providerutils.CreateTypedFormFile(writer, "file", "audio."+cartesiaAudioExtension(opts.MimeType), opts.MimeType)
	if err != nil {
		return nil, "", nil, err
	}
	if _, err := part.Write(audio); err != nil {
		return nil, "", nil, err
	}

	if cartesiaOpts != nil {
		// TS `language != null`: an empty string is sent too.
		if language, ok := transcriptionLanguageOption(opts.ProviderOptions, cartesiaOpts); ok {
			if err := providerutils.WriteFormDataField(writer, "language", language); err != nil {
				return nil, "", nil, err
			}
		}
		for _, granularity := range cartesiaOpts.TimestampGranularities {
			if err := providerutils.WriteFormDataField(writer, "timestamp_granularities[]", granularity); err != nil {
				return nil, "", nil, err
			}
		}
	}

	if err := writer.Close(); err != nil {
		return nil, "", nil, err
	}
	return &buf, writer.FormDataContentType(), warnings, nil
}

func cartesiaAudioExtension(mimeType string) string {
	return providerutils.MediaTypeToExtension(mimeType)
}
