package ai

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	retryutil "github.com/digitallysavvy/go-ai/pkg/internal/retry"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// GeneratedAudioFile mirrors the TypeScript SDK's GeneratedAudioFile export.
type GeneratedAudioFile struct {
	// Data is the raw generated audio bytes.
	Data []byte `json:"data,omitempty"`

	// URL is the URL to the audio file, when a provider returns one.
	URL string `json:"url,omitempty"`

	// MediaType is the IANA media type of the generated audio.
	MediaType string `json:"mediaType"`

	// Format is the audio format, derived from MediaType. audio/mpeg maps to mp3.
	Format string `json:"format"`
}

// Base64 returns the generated audio bytes as a base64 string, matching the
// TypeScript GeneratedAudioFile base64 accessor.
func (f GeneratedAudioFile) Base64() string {
	return base64.StdEncoding.EncodeToString(f.Data)
}

// Uint8Array returns the generated audio bytes, matching the TypeScript
// GeneratedAudioFile uint8Array accessor.
func (f GeneratedAudioFile) Uint8Array() []byte {
	return f.Data
}

// GenerateSpeechOptions contains options for speech generation.
type GenerateSpeechOptions struct {
	Model provider.SpeechModel
	Text  string
	Voice string
	Speed *float64

	OutputFormat    string
	Instructions    string
	Language        string
	ProviderOptions map[string]interface{}
	Headers         map[string]string
	MaxRetries      *int

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// ExperimentalTelemetry configures observability for this operation.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings
}

// GenerateSpeechResult contains generated speech audio.
type GenerateSpeechResult struct {
	Audio            GeneratedAudioFile            `json:"audio"`
	Warnings         []types.Warning               `json:"warnings"`
	Responses        []SpeechModelResponseMetadata `json:"responses"`
	ProviderMetadata map[string]interface{}        `json:"providerMetadata"`
}

// SpeechModelResponseMetadata contains metadata for a speech model call.
type SpeechModelResponseMetadata struct {
	Timestamp time.Time         `json:"timestamp"`
	ModelID   string            `json:"modelId"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      interface{}       `json:"body,omitempty"`
}

// Experimental_SpeechResult mirrors the TypeScript SDK's deprecated
// Experimental_SpeechResult alias.
//
// Deprecated: use GenerateSpeechResult.
type Experimental_SpeechResult = GenerateSpeechResult

// NoSpeechGeneratedError is returned when a speech model returns no audio.
type NoSpeechGeneratedError struct {
	Responses []SpeechModelResponseMetadata

	// Cause is the provider error that preceded the failure, when a speech
	// stream reported one before ending without audio.
	Cause error
}

// Unwrap returns the underlying cause, if any.
func (e *NoSpeechGeneratedError) Unwrap() error { return e.Cause }

func (e *NoSpeechGeneratedError) Error() string {
	return "No speech audio generated."
}

// IsNoSpeechGeneratedError reports whether err is a NoSpeechGeneratedError.
func IsNoSpeechGeneratedError(err error) bool {
	var target *NoSpeechGeneratedError
	return errwalk.AsTarget(err, &target)
}

// GenerateSpeech converts text to speech audio.
func GenerateSpeech(ctx context.Context, opts GenerateSpeechOptions) (*GenerateSpeechResult, error) {
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	callID := newCallID()
	providerOptions := opts.ProviderOptions
	if providerOptions == nil {
		providerOptions = map[string]interface{}{}
	}
	// TS GenerateSpeechStartEvent: voice, outputFormat, instructions, speed,
	// language, maxRetries (the prepared value) and providerOptions
	// (speech-events.ts, r91 core1-05 speech site).
	telemetryMaxRetries := preparedMaxRetries(opts.MaxRetries)
	ctx = telemetry.FireOnStart(ctx, telemetry.TelemetryStartEvent{
		CallID:          callID,
		OperationType:   "ai.generateSpeech",
		ModelProvider:   opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		Settings:        opts.ExperimentalTelemetry,
		Text:            telemetryInputValue(opts.ExperimentalTelemetry, opts.Text),
		Headers:         opts.Headers,
		Voice:           opts.Voice,
		OutputFormat:    opts.OutputFormat,
		Instructions:    opts.Instructions,
		Speed:           opts.Speed,
		Language:        opts.Language,
		MaxRetries:      &telemetryMaxRetries,
		ProviderOptions: providerOptions,
	})

	callOptions := &provider.SpeechGenerateOptions{
		Text:            opts.Text,
		Voice:           opts.Voice,
		Speed:           opts.Speed,
		OutputFormat:    opts.OutputFormat,
		Instructions:    opts.Instructions,
		Language:        opts.Language,
		ProviderOptions: providerOptions,
		Headers:         speechHeadersWithUserAgent(opts.Headers),
	}
	maxRetries := preparedMaxRetries(opts.MaxRetries)
	var raw *types.SpeechResult
	var err error
	if maxRetries == 0 {
		raw, err = opts.Model.DoGenerate(ctx, callOptions)
	} else {
		err = retryutil.Do(ctx, retryutil.Config{
			MaxRetries:   maxRetries,
			InitialDelay: 2 * time.Second,
			Multiplier:   2,
			Jitter:       false,
			ShouldRetry:  isGatewayCallRetryable,
		}, func(retryCtx context.Context) error {
			var genErr error
			raw, genErr = opts.Model.DoGenerate(retryCtx, callOptions)
			return genErr
		})
	}
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: err})
		return nil, err
	}
	var responses []SpeechModelResponseMetadata
	if raw != nil {
		responses = []SpeechModelResponseMetadata{speechResponseMetadata(raw.Response, opts.Model)}
	}
	if raw == nil || len(raw.Audio) == 0 {
		noSpeechErr := &NoSpeechGeneratedError{Responses: responses}
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: noSpeechErr})
		return nil, noSpeechErr
	}
	providerMetadata := raw.ProviderMetadata
	if providerMetadata == nil {
		providerMetadata = map[string]interface{}{}
	}
	warnings := raw.Warnings
	if warnings == nil {
		warnings = []types.Warning{}
	}
	var responseHeaders map[string]string
	if raw.Response != nil {
		responseHeaders = raw.Response.Headers
	}
	mediaType := resolveGeneratedSpeechMediaType(raw.Audio, responseHeaders, opts.OutputFormat)
	logModelWarnings(warnings, opts.Model.Provider(), opts.Model.ModelID())
	audioByteLength := int64(len(raw.Audio))
	format, formatErr := generatedAudioFormat(mediaType)
	if formatErr != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: opts.ExperimentalTelemetry, CallID: callID, Error: formatErr})
		return nil, formatErr
	}
	telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
		CallID:          callID,
		OperationType:   "ai.generateSpeech",
		ModelProvider:   opts.Model.Provider(),
		ModelID:         opts.Model.ModelID(),
		Settings:        opts.ExperimentalTelemetry,
		Text:            telemetryInputValue(opts.ExperimentalTelemetry, opts.Text), // TS GenerateSpeechEndEvent.text (an input)
		AudioByteLength: &audioByteLength,
		AudioMediaType:  mediaType,
		AudioFormat:     format,
		// TS GenerateSpeechEndEvent `providerMetadata: result.providerMetadata`:
		// the model's own value, undefined when it reported none, so no
		// ai.response.providerMetadata attribute is recorded for it (the
		// result's `{}` default is DefaultSpeechResult's).
		ProviderMetadata: raw.ProviderMetadata,
		ProviderUsage:    raw.Usage,
		Warnings:         warnings,
		// TS getTelemetryResponseMetadata: timestamp, modelId and headers;
		// the response body stays out of the end event.
		Response: &telemetry.TelemetryAudioResponse{
			Timestamp: responses[0].Timestamp,
			ModelID:   responses[0].ModelID,
			Headers:   responses[0].Headers,
		},
	})
	return &GenerateSpeechResult{
		Audio: GeneratedAudioFile{
			Data:      raw.Audio,
			MediaType: mediaType,
			Format:    format,
		},
		Warnings:         warnings,
		Responses:        responses,
		ProviderMetadata: providerMetadata,
	}, nil
}

func speechResponseMetadata(response *types.ResponseMetadata, model provider.SpeechModel) SpeechModelResponseMetadata {
	if response == nil {
		metadata := SpeechModelResponseMetadata{Timestamp: time.Now()}
		if model != nil {
			metadata.ModelID = model.ModelID()
		}
		return metadata
	}
	return SpeechModelResponseMetadata{
		Timestamp: response.Timestamp,
		ModelID:   response.ModelID,
		Headers:   response.Headers,
		Body:      response.Body,
	}
}

// ExperimentalGenerateSpeech mirrors the TypeScript SDK's deprecated
// experimental_generateSpeech export.
//
// Deprecated: use GenerateSpeech.
func ExperimentalGenerateSpeech(ctx context.Context, opts GenerateSpeechOptions) (*GenerateSpeechResult, error) {
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
		Type:    "deprecated",
		Setting: "experimental_generateSpeech",
		Message: "Use generateSpeech instead.",
	}}})
	return GenerateSpeech(ctx, opts)
}

func speechHeadersWithUserAgent(headers map[string]string) map[string]string {
	return version.WithUserAgentSuffix(headers, version.UserAgent())
}

// resolveGeneratedSpeechMediaType resolves the generated audio's media type
// in priority order: sniffed from the bytes (audio-scoped signature
// detection, TS `detectMediaType({data, topLevelType: 'audio'})`), then the
// provider response's Content-Type header, then the requested outputFormat,
// then an audio/mp3 fallback. Mirrors TS generate-speech.ts (audit row
// e61cbd8 / WG11).
func resolveGeneratedSpeechMediaType(data []byte, responseHeaders map[string]string, outputFormat string) string {
	if mediaType, ok := fileutil.DetectMediaTypeSignature(data, "audio"); ok {
		return mediaType
	}
	if fromHeader := responseAudioMediaType(responseHeaders); fromHeader != "" {
		return fromHeader
	}
	if fromFormat := outputFormatMediaType(outputFormat); fromFormat != "" {
		return fromFormat
	}
	return "audio/mp3"
}

// responseAudioMediaType extracts an audio/* media type from a
// case-insensitive Content-Type response header, ignoring parameters (e.g.
// "audio/wav; codecs=1" -> "audio/wav"). Returns "" when absent, empty, or
// not an audio/* type.
func responseAudioMediaType(headers map[string]string) string {
	for name, value := range headers {
		if !strings.EqualFold(name, "content-type") {
			continue
		}
		normalized := providerutils.JSToLower(providerutils.JSTrim(strings.SplitN(value, ";", 2)[0]))
		if normalized == "" {
			return ""
		}
		if strings.HasPrefix(normalized, "audio/") {
			return normalized
		}
		return ""
	}
	return ""
}

// outputFormatMediaType maps the caller's requested outputFormat to a media
// type for headerless raw formats that can't be sniffed from the bytes.
func outputFormatMediaType(outputFormat string) string {
	switch providerutils.JSToLower(providerutils.JSTrim(outputFormat)) {
	case "pcm", "audio/pcm":
		return "audio/pcm"
	case "audio/l16":
		return "audio/l16"
	case "mulaw", "audio/mulaw":
		return "audio/mulaw"
	case "alaw", "audio/alaw":
		return "audio/alaw"
	default:
		return ""
	}
}

// generatedAudioFormat derives the audio format from a media type. Mirrors TS
// DefaultGeneratedAudioFile: "audio/mpeg" and unparseable media types map to
// mp3, and an empty subtype ("audio/") is an InvalidResponseDataError.
func generatedAudioFormat(mediaType string) (string, error) {
	format := "mp3"
	if mediaType != "" {
		parts := strings.Split(mediaType, "/")
		if len(parts) == 2 && mediaType != "audio/mpeg" {
			format = parts[1]
		}
	}
	if format == "" {
		return "", providererrors.NewInvalidResponseDataError(mediaType, "Could not determine audio format from media type: "+mediaType)
	}
	return format, nil
}
