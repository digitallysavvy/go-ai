package googlevertex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Gemini transcription model IDs on Vertex AI, mirroring
// pkg/providers/google's ModelGemini35Transcribe/ModelGemini35TranscribeLive
// (same model family, served through Vertex instead of the Developer API).
const (
	ModelGemini35Transcribe     = "gemini-3.5-transcribe"
	ModelGemini35TranscribeLive = "gemini-3.5-transcribe-live"
)

// isLiveGeminiTranscriptionModelID reports whether modelID names a live
// (streaming-only) Gemini transcription variant, mirroring TS
// isLiveTranscriptionModelId (google-vertex-gemini-transcription-model.ts).
func isLiveGeminiTranscriptionModelID(modelID string) bool {
	return strings.Contains(modelID, "-live")
}

// GeminiTranscriptionModel implements provider.TranscriptionModel (unary,
// this file) and provider.TranscriptionStreamer (live, see
// gemini_transcription_stream.go) for Gemini-family transcription models on
// Vertex AI. Unary variants transcribe via the same generateContent endpoint
// the chat models use; "-live" variants only support streaming over the
// Vertex Live API WebSocket. Mirrors TS GoogleVertexGeminiTranscriptionModel.
type GeminiTranscriptionModel struct {
	provider *Provider
	modelID  string

	// finishGrace overrides defaultGeminiFinishGraceDuration for tests
	// (mirrors TS config._internal.finishGraceMs). Zero means "use the
	// default".
	finishGrace time.Duration
}

// NewGeminiTranscriptionModel creates a Google Vertex AI Gemini transcription model.
func NewGeminiTranscriptionModel(p *Provider, modelID string) *GeminiTranscriptionModel {
	return &GeminiTranscriptionModel{provider: p, modelID: modelID}
}

func (m *GeminiTranscriptionModel) SpecificationVersion() string { return "v4" }
func (m *GeminiTranscriptionModel) Provider() string             { return "google.vertex.transcription" }
func (m *GeminiTranscriptionModel) ModelID() string              { return m.modelID }

// vertexGeminiTranscriptionOptions mirrors
// googleVertexGeminiTranscriptionModelOptions (AudioTranscriptionConfig),
// shared by the unary (this file) and live (gemini_transcription_stream.go)
// variants.
type vertexGeminiTranscriptionOptions struct {
	LanguageCodes    []string
	CustomVocabulary []string
	WordTimestamp    *bool
	Diarization      *bool
	Mode             string // "SMART" | "VERBATIM"
	// ManualActivityDetection is streaming.automaticActivityDetection.disabled
	// (live models): the audio stream is sent as one user turn (TS 378af05f85).
	ManualActivityDetection bool
}

// parseVertexGeminiTranscriptionOptionsChecked is the zod-validating form: a
// present value of the wrong type (or a mode outside SMART/VERBATIM) fails
// with an InvalidArgumentError. Empty arrays stay non-nil because TS forwards
// `languageCodes: []`.
func parseVertexGeminiTranscriptionOptionsChecked(providerOptions map[string]interface{}) (vertexGeminiTranscriptionOptions, error) {
	// Typed-option ruling: Go-typed literals are read in their JSON form.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(providerOptions)
	if optsErr1 != nil {
		return vertexGeminiTranscriptionOptions{}, optsErr1
	}
	providerOptions = optsChecked1
	invalid := func(key string, cause error) error {
		return providererrors.NewArgumentError("providerOptions", "invalid "+key+" provider options", cause)
	}
	for _, key := range []string{"googleVertex", "vertex", "google"} {
		rawAny, present := providerOptions[key]
		if !present || rawAny == nil {
			continue
		}
		raw, ok := rawAny.(map[string]interface{})
		if !ok {
			return vertexGeminiTranscriptionOptions{}, invalid(key, cycleguard.Errorf("%s: expected object, received %T", key, rawAny))
		}
		var out vertexGeminiTranscriptionOptions
		strList := func(name string) ([]string, error) {
			v, has := raw[name]
			if !has {
				return nil, nil
			}
			switch list := v.(type) {
			case []string:
				return append([]string{}, list...), nil
			case []interface{}:
				res := make([]string, 0, len(list))
				for i, item := range list {
					str, isStr := item.(string)
					if !isStr {
						return nil, invalid(key, cycleguard.Errorf("%s[%d]: expected string, received %T", name, i, item))
					}
					res = append(res, str)
				}
				return res, nil
			}
			return nil, invalid(key, cycleguard.Errorf("%s: expected array, received %T", name, v))
		}
		var err error
		if out.LanguageCodes, err = strList("languageCodes"); err != nil {
			return out, err
		}
		if out.CustomVocabulary, err = strList("customVocabulary"); err != nil {
			return out, err
		}
		for _, name := range []string{"wordTimestamp", "diarization"} {
			v, has := raw[name]
			if !has {
				continue
			}
			b, isBool := v.(bool)
			if !isBool {
				return out, invalid(key, cycleguard.Errorf("%s: expected boolean, received %T", name, v))
			}
			if name == "wordTimestamp" {
				out.WordTimestamp = &b
			} else {
				out.Diarization = &b
			}
		}
		if v, has := raw["mode"]; has {
			mode, isStr := v.(string)
			if !isStr || (mode != "SMART" && mode != "VERBATIM") {
				return out, invalid(key, fmt.Errorf("mode: invalid option %s, expected one of SMART, VERBATIM", cycleguard.Sprint(v)))
			}
			out.Mode = mode
		}
		if v, has := raw["streaming"]; has {
			streaming, isMap := v.(map[string]interface{})
			if !isMap {
				return out, invalid(key, cycleguard.Errorf("streaming: expected object, received %T", v))
			}
			if v, has := streaming["automaticActivityDetection"]; has {
				detection, isMap := v.(map[string]interface{})
				if !isMap {
					return out, invalid(key, cycleguard.Errorf("streaming.automaticActivityDetection: expected object, received %T", v))
				}
				if v, has := detection["disabled"]; has {
					disabled, isBool := v.(bool)
					if !isBool {
						return out, invalid(key, cycleguard.Errorf("streaming.automaticActivityDetection.disabled: expected boolean, received %T", v))
					}
					out.ManualActivityDetection = disabled
				}
			}
		}
		return out, nil
	}
	return vertexGeminiTranscriptionOptions{}, nil
}

// buildVertexAudioTranscriptionConfig builds Google's AudioTranscriptionConfig
// (camelCase wire shape, used by both the unary generateContent request and
// the Live API `inputAudioTranscription` setup) from provider options;
// returns nil when no options are set. Mirrors TS
// buildAudioTranscriptionConfig exactly.
func buildVertexAudioTranscriptionConfig(opts vertexGeminiTranscriptionOptions) map[string]interface{} {
	config := map[string]interface{}{}
	if opts.LanguageCodes != nil {
		config["languageCodes"] = opts.LanguageCodes
	}
	if opts.CustomVocabulary != nil {
		config["customVocabulary"] = opts.CustomVocabulary
	}
	if opts.WordTimestamp != nil {
		config["wordTimestamp"] = *opts.WordTimestamp
	}
	if opts.Diarization != nil {
		config["diarization"] = *opts.Diarization
	}
	if opts.Mode != "" {
		config["mode"] = opts.Mode
	}
	if len(config) == 0 {
		return nil
	}
	return config
}

type vertexGeminiTranscriptionWord struct {
	Word        *string `json:"word,omitempty"`
	StartOffset string  `json:"startOffset,omitempty"`
	EndOffset   string  `json:"endOffset,omitempty"`
}

type vertexGeminiAudioTranscription struct {
	Text         string                          `json:"text,omitempty"`
	LanguageCode *string                         `json:"languageCode,omitempty"`
	SpeakerLabel string                          `json:"speakerLabel,omitempty"`
	Words        []vertexGeminiTranscriptionWord `json:"words,omitempty"`
}

type vertexGeminiTranscriptionResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text               string                          `json:"text,omitempty"`
				AudioTranscription *vertexGeminiAudioTranscription `json:"audioTranscription,omitempty"`
			} `json:"parts,omitempty"`
		} `json:"content,omitempty"`
	} `json:"candidates,omitempty"`
	UsageMetadata map[string]interface{} `json:"usageMetadata,omitempty"`
}

// DoTranscribe transcribes audio via Vertex generateContent, matching TS
// GoogleVertexGeminiTranscriptionModel.doGenerate. Live model IDs are
// rejected here (they only support streaming transcription, via DoStream in
// gemini_transcription_stream.go), matching TS's cross-rejection between
// doGenerate and doStream.
func (m *GeminiTranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if isLiveGeminiTranscriptionModelID(m.modelID) {
		return nil, providererrors.NewArgumentError("modelId", fmt.Sprintf(
			"Model '%s' only supports streaming transcription. Use ai.StreamTranscription, or a unary model such as '%s'.",
			m.modelID, ModelGemini35Transcribe,
		), nil)
	}
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	// TS reads currentDate before the request.
	currentDate := time.Now()

	audioBase64 := opts.AudioBase64
	if audioBase64 == "" {
		audioBase64 = base64.StdEncoding.EncodeToString(opts.Audio)
	}

	transcriptionOpts, err := parseVertexGeminiTranscriptionOptionsChecked(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	// TS 41465fd1b6: the shared word granularity turns on wordTimestamp when
	// the provider option leaves it unset; a disabling option wins with a
	// warning, and caption segments are not available.
	warnings := []types.Warning{}
	wantsWord, wantsSegment := false, false
	for _, g := range opts.TimestampGranularities {
		switch g {
		case provider.TranscriptionTimestampGranularityWord:
			wantsWord = true
		case provider.TranscriptionTimestampGranularitySegment:
			wantsSegment = true
		}
	}
	wordTimestampDisabled := transcriptionOpts.WordTimestamp != nil && !*transcriptionOpts.WordTimestamp
	if wantsWord && wordTimestampDisabled {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "timestampGranularities",
			Details: "The provider wordTimestamp option is false and overrides the requested word timings.",
		})
	}
	if wantsSegment {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "timestampGranularities",
			Details: "Vertex Gemini transcription returns word timings and does not provide separate caption segments.",
		})
	}
	resolvedOpts := transcriptionOpts
	if transcriptionOpts.WordTimestamp == nil && wantsWord {
		enabled := true
		resolvedOpts.WordTimestamp = &enabled
	}
	audioConfig := buildVertexAudioTranscriptionConfig(resolvedOpts)

	reqBody := map[string]interface{}{
		"contents": []map[string]interface{}{
			{
				"role": "user",
				"parts": []map[string]interface{}{
					{
						"inlineData": map[string]interface{}{
							"mimeType": opts.MimeType,
							"data":     audioBase64,
						},
					},
				},
			},
		},
	}
	if audioConfig != nil {
		reqBody["generationConfig"] = map[string]interface{}{
			"audioTranscriptionConfig": audioConfig,
		}
	}

	var response vertexGeminiTranscriptionResponse
	resp, err := m.provider.mainClient().DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: vertexValidator(m.Provider(), zVertexGeminiTranscription),
		Method:           http.MethodPost,
		// TS `${baseURL}/models/${modelId}:generateContent` (no getModelPath).
		Path:    "/models/" + m.modelID + ":generateContent",
		Body:    reqBody,
		Headers: opts.Headers,
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, vertexHTTPErrorText(m.Provider(), resp.StatusCode, resp.HTTPStatusText(), resp.Headers, resp.Body, nil)
	}

	var plainText, transcriptionText strings.Builder
	var segments []types.TranscriptionTimestamp
	var words []types.TranscriptionWord
	var language string
	languageSet := false
	if len(response.Candidates) > 0 {
		for _, part := range response.Candidates[0].Content.Parts {
			plainText.WriteString(part.Text)
			if part.AudioTranscription != nil {
				transcriptionText.WriteString(part.AudioTranscription.Text)
				// TS `language ??= transcription.languageCode`: the first
				// non-null code wins, even an empty string.
				if !languageSet && part.AudioTranscription.LanguageCode != nil {
					language = *part.AudioTranscription.LanguageCode
					languageSet = true
				}
				for _, word := range part.AudioTranscription.Words {
					startSecond, ok1 := parseGoogleDuration(word.StartOffset)
					endSecond, ok2 := parseGoogleDuration(word.EndOffset)
					// TS skips only a null word; an empty string is kept.
					if word.Word == nil || !ok1 || !ok2 {
						continue
					}
					words = append(words, types.TranscriptionWord{Text: *word.Word, StartSecond: startSecond, EndSecond: endSecond})
					segments = append(segments, types.TranscriptionTimestamp{
						Text:  *word.Word,
						Start: startSecond,
						End:   endSecond,
					})
				}
			}
		}
	}

	// Prefer the plain generated-text parts; fall back to the
	// audioTranscription text when the model only returned transcription
	// parts -- matches TS `plainText !== '' ? plainText : transcriptionText`.
	text := plainText.String()
	if text == "" {
		text = transcriptionText.String()
	}

	if wantsWord && !wordTimestampDisabled && len(words) == 0 && providerutils.JSTrim(text) != "" {
		const msg = "The Vertex Gemini transcription response omitted the requested word timings."
		warnings = append(warnings, types.Warning{Type: "other", Message: msg})
	}

	var providerMetadata map[string]interface{}
	if response.UsageMetadata != nil {
		providerMetadata = map[string]interface{}{
			"google": map[string]interface{}{"usageMetadata": response.UsageMetadata},
		}
	}

	var providerUsage map[string]interface{}
	if response.UsageMetadata != nil {
		providerUsage = response.UsageMetadata
	}

	return &types.TranscriptionResult{
		Text:             text,
		Segments:         segments,
		Words:            words,
		Timestamps:       segments,
		Language:         language,
		Warnings:         warnings,
		ProviderMetadata: providerMetadata,
		ProviderUsage:    providerUsage,
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(resp.Headers),
			Body:      json.RawMessage(resp.Body),
		},
	}, nil
}

// handleError maps transport errors like TS googleVertexFailedResponseHandler:
// a missing key/credential error passes through and HTTP failures keep
// status, headers and body for retry decisions.
func (m *GeminiTranscriptionModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure is an APICallError as is
	}
	var loadKeyErr *providererrors.LoadAPIKeyError
	if errwalk.AsTarget(err, &loadKeyErr) {
		return err
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return vertexHTTPError(m.Provider(), statusErr.StatusCode, statusErr.Headers, statusErr.Body, err)
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}
