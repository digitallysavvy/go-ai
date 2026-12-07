package openai

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// SpeechTranslationModel implements provider.SpeechTranslationModel over the
// OpenAI realtime translations WebSocket, TS OpenAISpeechTranslationModel.
type SpeechTranslationModel struct {
	provider *Provider
	modelID  string
}

// NewSpeechTranslationModel creates an OpenAI realtime speech translation
// model.
func NewSpeechTranslationModel(p *Provider, modelID string) *SpeechTranslationModel {
	return &SpeechTranslationModel{provider: p, modelID: modelID}
}

// SpeechTranslationModel returns an experimental streaming speech
// translation model by ID (TS provider.speechTranslationModel).
func (p *Provider) SpeechTranslationModel(modelID string) (provider.SpeechTranslationModel, error) {
	if modelID == "" {
		modelID = "gpt-realtime-translate"
	}
	return NewSpeechTranslationModel(p, modelID), nil
}

// SpeechTranslation is the shortcut for SpeechTranslationModel (TS
// provider.speechTranslation).
func (p *Provider) SpeechTranslation(modelID string) (provider.SpeechTranslationModel, error) {
	return p.SpeechTranslationModel(modelID)
}

// Translation is the former name of SpeechTranslation (TS provider.translation,
// deprecated).
//
// Deprecated: use SpeechTranslation.
func (p *Provider) Translation(modelID string) (provider.SpeechTranslationModel, error) {
	return p.SpeechTranslationModel(modelID)
}

func (m *SpeechTranslationModel) SpecificationVersion() string { return "v4" }

func (m *SpeechTranslationModel) Provider() string {
	return m.provider.Name() + ".speech-translation"
}

func (m *SpeechTranslationModel) ModelID() string { return m.modelID }

// validateOpenAISpeechTranslationInputAudioFormat mirrors TS
// validateOpenAISpeechTranslationInputAudioFormat: the OpenAI Realtime
// translation API only accepts 24kHz 16-bit PCM input audio.
func validateOpenAISpeechTranslationInputAudioFormat(format provider.AudioFormat) error {
	if format.Type != "audio/pcm" || (format.Rate != nil && *format.Rate != 24000) {
		return providererrors.NewArgumentError("inputAudioFormat", "The OpenAI Realtime translation API only supports 24kHz 16-bit PCM input audio.", nil)
	}
	return nil
}

// buildOpenAISpeechTranslationSession mirrors TS
// buildOpenAIRealtimeSpeechTranslationSession.
func buildOpenAISpeechTranslationSession(targetLanguage string) map[string]interface{} {
	return map[string]interface{}{
		"type": "session.update",
		"session": map[string]interface{}{
			"audio": map[string]interface{}{
				"input": map[string]interface{}{
					"transcription":   map[string]interface{}{"model": "gpt-realtime-whisper"},
					"noise_reduction": nil,
				},
				"output": map[string]interface{}{"language": targetLanguage},
			},
		},
	}
}

// realtimeSpeechTranslationWebSocketURL builds the wss:// realtime
// translations URL, mirroring TS `this.config.url({ path:
// '/realtime/translations?model=...' })`.
func realtimeSpeechTranslationWebSocketURL(baseURL, modelID string) (string, error) {
	return openAIToWebSocketURL(baseURL + "/realtime/translations?model=" + encodeURIComponent(modelID))
}

// encodeURIComponent is ECMAScript encodeURIComponent (TS encodes the model
// id with it).
func encodeURIComponent(s string) string { return providerutils.EncodeURIComponent(s) }

// baseSpeechTranslationWSHeaders rebuilds the provider's default headers
// (Authorization, organization, project, custom config headers) for the
// WebSocket handshake, mirroring baseWSHeaders in transcription_stream.go.
// baseSpeechTranslationWSHeaders returns the provider's default headers
// (Authorization, organization, project, custom config headers, and the
// `ai-sdk-openai/VERSION` User-Agent tag) for the WebSocket handshake,
// mirroring TS openai-speech-translation-model.ts's doStream, which reuses
// `this.config.headers()` -- the same tagged getHeaders() closure used for
// REST calls -- rather than rebuilding an untagged header set.
func (m *SpeechTranslationModel) baseSpeechTranslationWSHeaders(ctx context.Context) (map[string]string, error) {
	return m.provider.client.RequestHeadersCtx(ctx)
}

// DoStream streams a speech-to-speech translation over the OpenAI realtime
// translations WebSocket. Mirrors TS OpenAISpeechTranslationModel#doStream.
func (m *SpeechTranslationModel) DoStream(ctx context.Context, opts *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
	if opts == nil {
		opts = &provider.SpeechTranslationStreamOptions{}
	}
	if opts.TargetLanguage == "" {
		return nil, providererrors.NewArgumentError("targetLanguage", fmt.Sprintf("targetLanguage is required for translation model '%s'.", m.modelID), nil)
	}

	// TS parseProviderOptions({provider: 'openai', schema: z.object({})}):
	// no member is declared, but a non-object value is invalid.
	if _, err := providerutils.ParseProviderOptions("openai", opts.ProviderOptions, providerutils.OptionSchema{}); err != nil {
		return nil, err
	}

	if err := validateOpenAISpeechTranslationInputAudioFormat(opts.InputAudioFormat); err != nil {
		return nil, err
	}

	warnings := []types.Warning{}
	if opts.SourceLanguage != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "sourceLanguage",
			Details: "The OpenAI Realtime translation API auto-detects the source language and does not accept a source language.",
		})
	}
	if opts.OutputAudioFormat != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "outputAudioFormat",
			Details: "The OpenAI Realtime translation API always outputs 24kHz 16-bit PCM audio and does not accept an output audio format.",
		})
	}

	baseHeaders, err := m.baseSpeechTranslationWSHeaders(ctx)
	if err != nil {
		return nil, err
	}
	headers := internalhttp.MergeHeaders(baseHeaders, opts.Headers)
	sessionUpdate := buildOpenAISpeechTranslationSession(opts.TargetLanguage)
	wsURL, err := realtimeSpeechTranslationWebSocketURL(m.provider.config.BaseURL, m.modelID)
	if err != nil {
		return nil, err
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newOpenAIRealtimeSpeechTranslationStream(abortCtx, openAIRealtimeSpeechTranslationStreamConfig{
		url:              wsURL,
		headers:          headers,
		sessionUpdate:    sessionUpdate,
		warnings:         warnings,
		audio:            wsguard.Audio(opts.Audio),
		includeRawChunks: opts.IncludeRawChunks,
	})

	return &provider.SpeechTranslationStreamResult{
		Stream:      stream,
		RequestBody: sessionUpdate,
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: time.Now(), ModelID: m.modelID},
	}, nil
}

var _ provider.SpeechTranslationModel = (*SpeechTranslationModel)(nil)
