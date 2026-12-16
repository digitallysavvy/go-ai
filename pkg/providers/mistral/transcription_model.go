package mistral

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"math"
	"mime/multipart"
	"strconv"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TranscriptionModel implements the provider.TranscriptionModel interface for
// Mistral's Voxtral transcription models: batch transcription (POST
// /v1/audio/transcriptions, DoTranscribe) and realtime streaming over the
// /v1/audio/transcriptions/realtime WebSocket (DoStream, TS b26902ea1a).
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// NewTranscriptionModel creates a new Mistral transcription model.
func NewTranscriptionModel(provider *Provider, modelID string) *TranscriptionModel {
	return &TranscriptionModel{provider: provider, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *TranscriptionModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *TranscriptionModel) Provider() string { return "mistral.transcription" }

// ModelID returns the model ID.
func (m *TranscriptionModel) ModelID() string { return m.modelID }

// DoTranscribe performs batch speech-to-text transcription.
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	currentDate := time.Now()

	body, contentType, err := m.buildMultipartBody(opts)
	if err != nil {
		return nil, err
	}

	// TS getArgs: the realtime-only options warn on the REST endpoint.
	warnings := []types.Warning{}
	if mistralOpts, _ := parseMistralTranscriptionOptions(opts.ProviderOptions); mistralOpts != nil {
		for _, option := range []struct {
			name string
			set  bool
		}{
			{"targetStreamingDelayMs", mistralOpts.TargetStreamingDelayMs != nil},
			{"speakerReferences", mistralOpts.SpeakerReferences != nil},
			{"turnDetection", mistralOpts.TurnDetection != nil},
		} {
			if option.set {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "providerOptions.mistral." + option.name,
					Details: "This option is only supported for realtime transcription.",
				})
			}
		}
	}

	resp, err := m.provider.client.Do(ctx, internalhttp.Request{
		Method:  "POST",
		Path:    "/v1/audio/transcriptions",
		Body:    body,
		Headers: internalhttp.MergeHeaders(opts.Headers, map[string]string{"Content-Type": contentType}),
	})
	if err != nil {
		if providererrors.IsLoadAPIKeyError(err) {
			return nil, err // TS: loadApiKey throws LoadAPIKeyError unchanged
		}
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		return nil, providererrors.NewProviderError("mistral", 0, "", err.Error(), err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providererrors.NewSchemaProviderError("mistral", resp.StatusError(resp.Body), mistralErrorSchema)
	}

	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text() before JSON.parse
	if err := providerutils.MediaResponseValidator("mistral", providerutils.SchemaMistralTranscr)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}

	var response mistralTranscriptionResponse
	if err := jsonexact.Unmarshal(resp.Body, &response); err != nil {
		return nil, fmt.Errorf("mistral: failed to decode transcription response: %w", err)
	}

	segments := make([]types.TranscriptionTimestamp, 0, len(response.Segments))
	for _, seg := range response.Segments {
		segments = append(segments, types.TranscriptionTimestamp{
			Text:  seg.Text,
			Start: seg.Start,
			End:   seg.End,
		})
	}

	var durationInSeconds *float64
	if response.Usage != nil && response.Usage.PromptAudioSeconds != nil {
		durationInSeconds = response.Usage.PromptAudioSeconds
	} else if len(segments) > 0 {
		v := segments[len(segments)-1].End
		durationInSeconds = &v
	}
	var duration float64
	if durationInSeconds != nil {
		duration = *durationInSeconds
	}

	result := &types.TranscriptionResult{
		Warnings:          warnings,
		Text:              response.Text,
		Segments:          segments,
		Language:          response.Language,
		DurationInSeconds: durationInSeconds,
		Usage:             types.TranscriptionUsage{DurationSeconds: duration},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   response.Model,
			Headers:   providerutils.ExtractHeaders(resp.Headers),
			Body:      providerutils.RawJSONBody(resp.Body),
		},
	}

	if metadata := mistralTranscriptionProviderMetadata(response); metadata != nil {
		result.ProviderMetadata = map[string]interface{}{"mistral": metadata}
	}

	// TS: `...(response.usage != null && { usage: response.usage })` — the
	// raw wire-format usage object (snake_case keys), not the camelCased
	// providerMetadata.mistral.usage transform above.
	if response.Usage != nil {
		rawUsage := map[string]interface{}{}
		if response.Usage.PromptTokens != nil {
			rawUsage["prompt_tokens"] = mistralUsageCount(*response.Usage.PromptTokens)
		}
		if response.Usage.CompletionTokens != nil {
			rawUsage["completion_tokens"] = mistralUsageCount(*response.Usage.CompletionTokens)
		}
		if response.Usage.TotalTokens != nil {
			rawUsage["total_tokens"] = mistralUsageCount(*response.Usage.TotalTokens)
		}
		if response.Usage.PromptAudioSeconds != nil {
			rawUsage["prompt_audio_seconds"] = *response.Usage.PromptAudioSeconds
		}
		if response.Usage.RequestCount != nil {
			rawUsage["request_count"] = mistralUsageCount(*response.Usage.RequestCount)
		}
		// zod nullish keeps a present null: TS usage carries the key as null.
		var wire struct {
			Usage map[string]json.RawMessage `json:"usage"`
		}
		if jsonexact.UnmarshalPlain(resp.Body, &wire) == nil {
			for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "prompt_audio_seconds", "request_count"} {
				if raw, ok := wire.Usage[key]; ok && string(raw) == "null" {
					rawUsage[key] = nil
				}
			}
		}
		result.ProviderUsage = rawUsage
	}

	return result, nil
}

// mistralTranscriptionProviderMetadata builds the providerMetadata.mistral
// object mirroring TS: a "usage" object (camelCase field names) when usage is
// present, and a "segments" array (only entries carrying type/score/speakerId)
// when any such segment exists.
func mistralTranscriptionProviderMetadata(response mistralTranscriptionResponse) map[string]interface{} {
	metadata := map[string]interface{}{}

	if response.Usage != nil {
		usage := map[string]interface{}{}
		if response.Usage.PromptTokens != nil {
			usage["promptTokens"] = mistralUsageCount(*response.Usage.PromptTokens)
		}
		if response.Usage.CompletionTokens != nil {
			usage["completionTokens"] = mistralUsageCount(*response.Usage.CompletionTokens)
		}
		if response.Usage.TotalTokens != nil {
			usage["totalTokens"] = mistralUsageCount(*response.Usage.TotalTokens)
		}
		if response.Usage.PromptAudioSeconds != nil {
			usage["promptAudioSeconds"] = *response.Usage.PromptAudioSeconds
		}
		if response.Usage.RequestCount != nil {
			usage["requestCount"] = mistralUsageCount(*response.Usage.RequestCount)
		}
		// TS assigns usage even when no field is present, so an empty usage
		// object still produces providerMetadata.mistral.usage.
		metadata["usage"] = usage
	}

	var providerSegments []map[string]interface{}
	for _, seg := range response.Segments {
		if seg.Type == nil && seg.Score == nil && seg.SpeakerID == nil {
			continue
		}
		ps := map[string]interface{}{
			"text":        seg.Text,
			"startSecond": seg.Start,
			"endSecond":   seg.End,
		}
		if seg.Type != nil {
			ps["type"] = *seg.Type
		}
		if seg.Score != nil {
			ps["score"] = *seg.Score
		}
		if seg.SpeakerID != nil {
			ps["speakerId"] = *seg.SpeakerID
		}
		providerSegments = append(providerSegments, ps)
	}
	if len(providerSegments) > 0 {
		metadata["segments"] = providerSegments
	}

	if len(metadata) == 0 {
		return nil
	}
	return metadata
}

// mistralTranscriptionOptions mirrors mistralTranscriptionModelOptions in
// ai/packages/mistral/src/mistral-transcription-model-options.ts.
type mistralTranscriptionOptions struct {
	Language               string
	ReturnLanguage         *bool
	Temperature            *float64
	TimestampGranularities []string
	Diarize                *bool
	ContextBias            []string

	// Realtime only (TS b26902ea1a).
	TargetStreamingDelayMs *float64
	SpeakerReferences      map[string]string
	TurnDetection          *mistralRealtimeTurnDetection
}

// mistralTargetStreamingDelayMs is z.union([z.number().int().min(80).max(1200),
// z.literal(2400)]).
func mistralTargetStreamingDelayMs(path string, v interface{}) error {
	lo, hi := 80, 1200
	if providerutils.OptInt(&lo, &hi)(path, v) == nil || providerutils.OptNumberLiterals(2400)(path, v) == nil {
		return nil
	}
	return fmt.Errorf("invalid input (at %s)", path)
}

var mistralZero = 0

// mistralLegacyTranscriptionModels are the known models that cannot combine a
// pinned language with timestamp granularities. Only these are restricted so
// future and custom models can combine them without an SDK update.
var mistralLegacyTranscriptionModels = map[string]bool{
	"voxtral-mini-2507":   true,
	"voxtral-mini-2602":   true,
	"voxtral-mini-latest": true,
}

// mistralTranscriptionOptionsSchema is mistralTranscriptionModelOptions.
var mistralTranscriptionOptionsSchema = providerutils.OptionSchema{
	"language":               providerutils.OptStringLen(1, -1),
	"returnLanguage":         providerutils.OptBool,
	"temperature":            providerutils.OptNumber,
	"timestampGranularities": providerutils.OptArray(providerutils.OptEnum("segment", "word"), 1, -1),
	"diarize":                providerutils.OptBool,
	// Voxtral 3 accepts phrases and descriptions of the recording, including
	// spaces and punctuation; entries only need to be non-empty.
	"contextBias": providerutils.OptArray(providerutils.OptStringLen(1, -1), 0, -1),
	// Realtime only (TS b26902ea1a).
	"targetStreamingDelayMs": mistralTargetStreamingDelayMs,
	"speakerReferences":      providerutils.OptRecord(nil, providerutils.OptStringLen(1, -1)),
	"turnDetection": providerutils.OptObject(providerutils.OptionSchema{
		"startThreshold":    providerutils.OptRange(0, 1),
		"eagerEndThreshold": providerutils.OptRange(0, 1),
		"endThreshold":      providerutils.OptRange(0, 1),
		"minSilenceMs":      providerutils.OptInt(&mistralZero, nil),
		"endTimeoutMs":      providerutils.OptInt(&mistralZero, nil),
	}),
}

// extractMistralTranscriptionOptions reads providerOptions.mistral and
// validates it like TS parseProviderOptions(mistralTranscriptionModelOptions).
// The value is normalized through its JSON form first, so Go ints, []string
// slices and typed structs are read like their JSON equivalents. Known legacy
// models cannot combine language with timestampGranularities; rejecting the
// combination locally provides a stable SDK error instead of an API 4xx,
// matching TS. Language and returnLanguage are always mutually exclusive.
func extractMistralTranscriptionOptions(modelID string, opts *provider.TranscriptionOptions) (*mistralTranscriptionOptions, error) {
	if opts == nil {
		return nil, nil
	}
	result, err := parseMistralTranscriptionOptions(opts.ProviderOptions)
	if err != nil || result == nil {
		return result, err
	}

	if mistralLegacyTranscriptionModels[modelID] && result.Language != "" && len(result.TimestampGranularities) > 0 {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions.mistral.language cannot be combined with providerOptions.mistral.timestampGranularities", nil)
	}

	if result.Language != "" && result.ReturnLanguage != nil && *result.ReturnLanguage {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions.mistral.language cannot be combined with providerOptions.mistral.returnLanguage", nil)
	}

	return result, nil
}

// parseMistralTranscriptionOptions is TS parseProviderOptions(
// mistralTranscriptionModelOptions) (shared by DoTranscribe and DoStream).
func parseMistralTranscriptionOptions(providerOptions map[string]interface{}) (*mistralTranscriptionOptions, error) {
	if providerOptions == nil {
		return nil, nil
	}
	raw, ok := providerOptions["mistral"]
	if !ok || raw == nil {
		return nil, nil
	}
	encoded, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid mistral provider options: %w", err)
	}
	var normalized interface{}
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return nil, fmt.Errorf("invalid mistral provider options: %w", err)
	}
	m, err := providerutils.ParseProviderOptions("mistral", map[string]interface{}{"mistral": normalized}, mistralTranscriptionOptionsSchema)
	if err != nil {
		return nil, err
	}

	result := &mistralTranscriptionOptions{}
	if v, ok := m["language"].(string); ok {
		result.Language = v
	}
	if v, ok := m["returnLanguage"].(bool); ok {
		result.ReturnLanguage = &v
	}
	if v, ok := m["temperature"].(float64); ok {
		result.Temperature = &v
	}
	if items, ok := m["timestampGranularities"].([]interface{}); ok {
		for _, item := range items {
			if s, ok := item.(string); ok {
				result.TimestampGranularities = append(result.TimestampGranularities, s)
			}
		}
	}
	if v, ok := m["diarize"].(bool); ok {
		result.Diarize = &v
	}
	if items, ok := m["contextBias"].([]interface{}); ok {
		result.ContextBias = []string{}
		for _, item := range items {
			if s, ok := item.(string); ok {
				result.ContextBias = append(result.ContextBias, s)
			}
		}
	}
	if v, ok := m["targetStreamingDelayMs"].(float64); ok {
		result.TargetStreamingDelayMs = &v
	}
	if refs, ok := m["speakerReferences"].(map[string]interface{}); ok {
		result.SpeakerReferences = map[string]string{}
		for k, v := range refs {
			result.SpeakerReferences[k], _ = v.(string)
		}
	}
	if td, ok := m["turnDetection"].(map[string]interface{}); ok {
		num := func(key string) *float64 {
			if v, ok := td[key].(float64); ok {
				return &v
			}
			return nil
		}
		result.TurnDetection = &mistralRealtimeTurnDetection{
			StartThreshold:    num("startThreshold"),
			EagerEndThreshold: num("eagerEndThreshold"),
			EndThreshold:      num("endThreshold"),
			MinSilenceMs:      num("minSilenceMs"),
			EndTimeoutMs:      num("endTimeoutMs"),
		}
	}

	return result, nil
}

func (m *TranscriptionModel) buildMultipartBody(opts *provider.TranscriptionOptions) (io.Reader, string, error) {
	mistralOpts, err := extractMistralTranscriptionOptions(m.modelID, opts)
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	if err := providerutils.WriteFormDataField(writer, "model", m.modelID); err != nil {
		return nil, "", err
	}

	audioBytes := opts.Audio
	if len(audioBytes) == 0 && opts.AudioBase64 != "" {
		decoded, err := types.DecodeFileDataString(opts.AudioBase64)
		if err != nil {
			return nil, "", fmt.Errorf("mistral: failed to decode base64 audio: %w", err)
		}
		audioBytes = decoded
	}

	part, err := providerutils.CreateTypedFormFile(writer, "file", "audio."+mistralAudioExtension(opts.MimeType), opts.MimeType)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create form file: %w", err)
	}
	if _, err := part.Write(audioBytes); err != nil {
		return nil, "", fmt.Errorf("failed to write audio data: %w", err)
	}

	language := ""
	if mistralOpts != nil && mistralOpts.Language != "" {
		language = mistralOpts.Language
	} else if opts.Language != "" {
		language = opts.Language
	}
	if language != "" {
		if err := providerutils.WriteFormDataField(writer, "language", language); err != nil {
			return nil, "", err
		}
	}

	if mistralOpts != nil {
		if mistralOpts.ReturnLanguage != nil {
			if err := providerutils.WriteFormDataField(writer, "return_language", strconv.FormatBool(*mistralOpts.ReturnLanguage)); err != nil {
				return nil, "", err
			}
		}
		if mistralOpts.Temperature != nil {
			if err := providerutils.WriteFormDataField(writer, "temperature", providerutils.JSNumberString(*mistralOpts.Temperature)); err != nil {
				return nil, "", err
			}
		}
		for _, g := range mistralOpts.TimestampGranularities {
			if err := providerutils.WriteFormDataField(writer, "timestamp_granularities", g); err != nil {
				return nil, "", err
			}
		}
		if mistralOpts.Diarize != nil {
			if err := providerutils.WriteFormDataField(writer, "diarize", strconv.FormatBool(*mistralOpts.Diarize)); err != nil {
				return nil, "", err
			}
		}
		for _, cb := range mistralOpts.ContextBias {
			if err := providerutils.WriteFormDataField(writer, "context_bias", cb); err != nil {
				return nil, "", err
			}
		}
	}

	if err := writer.Close(); err != nil {
		return nil, "", fmt.Errorf("failed to close multipart writer: %w", err)
	}

	return &buf, writer.FormDataContentType(), nil
}

func mistralAudioExtension(mimeType string) string {
	return providerutils.MediaTypeToExtension(mimeType)
}

type mistralTranscriptionResponse struct {
	Model    string `json:"model"`
	Text     string `json:"text"`
	Language string `json:"language,omitempty"`
	Segments []struct {
		// Type / SpeakerID are nil when absent or null (TS `!= null`).
		Type      *string  `json:"type,omitempty"`
		Text      string   `json:"text"`
		Start     float64  `json:"start"`
		End       float64  `json:"end"`
		Score     *float64 `json:"score,omitempty"`
		SpeakerID *string  `json:"speaker_id,omitempty"`
	} `json:"segments,omitempty"`
	Usage *struct {
		// TS z.number(): fractional counts are accepted.
		PromptTokens       *float64 `json:"prompt_tokens,omitempty"`
		CompletionTokens   *float64 `json:"completion_tokens,omitempty"`
		TotalTokens        *float64 `json:"total_tokens,omitempty"`
		PromptAudioSeconds *float64 `json:"prompt_audio_seconds,omitempty"`
		RequestCount       *float64 `json:"request_count,omitempty"`
	} `json:"usage,omitempty"`
}

// mistralUsageCount is a usage count for the usage maps: an int for a whole
// number (the v0.5.2 value type), the number itself for a fraction (TS
// z.number() keeps it).
func mistralUsageCount(v float64) interface{} {
	if v == math.Trunc(v) && math.Abs(v) < 1<<62 {
		// The round trip rejects a value a 32-bit int cannot hold.
		if i := int(v); float64(i) == v {
			return i
		}
	}
	return v
}
