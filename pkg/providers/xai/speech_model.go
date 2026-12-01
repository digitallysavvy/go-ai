package xai

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type SpeechModel struct {
	provider *Provider
	modelID  string
}

func NewSpeechModel(provider *Provider, modelID string) *SpeechModel {
	return &SpeechModel{provider: provider, modelID: modelID}
}

func (m *SpeechModel) SpecificationVersion() string { return "v4" }
func (m *SpeechModel) Provider() string             { return "xai.speech" }
func (m *SpeechModel) ModelID() string              { return m.modelID }

// XAISpeechProviderOptions holds xAI-specific text-to-speech options, sent
// under providerOptions.xai. Mirrors TS xaiSpeechModelOptionsSchema.
type XAISpeechProviderOptions struct {
	SampleRate               *int              `json:"sampleRate,omitempty"`
	BitRate                  *int              `json:"bitRate,omitempty"`
	OptimizeStreamingLatency *int              `json:"optimizeStreamingLatency,omitempty"`
	TextNormalization        *bool             `json:"textNormalization,omitempty"`
	WithTimestamps           *bool             `json:"withTimestamps,omitempty"`
	Replace                  map[string]string `json:"replace,omitempty"`
}

// xaiSpeechAudioTimestamps holds character-level timing metadata returned in
// the `with_timestamps` JSON envelope.
type xaiSpeechAudioTimestamps struct {
	GraphChars []string     `json:"graph_chars"`
	GraphTimes [][2]float64 `json:"graph_times"`
}

// xaiSpeechTimestampsResponse is the JSON envelope xAI returns instead of raw
// audio bytes when `with_timestamps` is requested: base64-encoded audio plus
// character-level timing metadata.
type xaiSpeechTimestampsResponse struct {
	Audio           *string                   `json:"audio,omitempty"`
	ContentType     *string                   `json:"content_type,omitempty"`
	Duration        *float64                  `json:"duration,omitempty"`
	AudioTimestamps *xaiSpeechAudioTimestamps `json:"audio_timestamps,omitempty"`
}

func (m *SpeechModel) DoGenerate(ctx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	xaiOpts, err := extractXAISpeechProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	body, warnings, err := m.buildRequestBody(opts)
	if err != nil {
		return nil, err
	}
	timestamp := time.Now()
	// TS sends and reports JSON.stringify(requestBody): the body literal's
	// key order, HTML characters literal.
	orderedBody, err := providerutils.StringifyOrderedErr(body, xaiSpeechBodyOrder)
	if err != nil {
		return nil, err
	}
	requestText := orderedBody

	resp, err := m.provider.client.Do(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/tts",
		Body:    []byte(requestText),
		Headers: opts.Headers,
	})
	if err != nil {
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		return nil, err // TS handleFetchError: abort as is, else "Cannot connect to API"
	}
	// xAI returns a trace id on every response, success and error.
	// TS `traceId != null`: a present empty header is reported too.
	traceID := providerutils.FetchHeaderText(http.Header(resp.Headers), "x-trace-id")
	_, hasTraceID := http.Header(resp.Headers)[http.CanonicalHeaderKey("x-trace-id")]
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { // TS !response.ok
		return nil, newXAIProviderErrorFrom(m.Provider(), resp.StatusError(resp.Body))
	}

	// TS createBinaryResponseHandler: a null body (fetch gives a 204 / 205
	// reply one) is "Response body is empty"; an empty 200 is empty audio.
	if (xaiOpts.WithTimestamps == nil || !*xaiOpts.WithTimestamps) && providerutils.NullBodyStatus(resp.StatusCode) {
		empty := providererrors.NewProviderError(m.Provider(), resp.StatusCode, "", "Response body is empty", nil)
		_, empty.ResponseHeaders, _ = (&internalhttp.HTTPStatusError{Headers: resp.Headers}).HTTPStatusDetails()
		return nil, empty
	}

	requestBytes := []byte(requestText)

	// With `with_timestamps` the API returns a JSON envelope carrying
	// base64-encoded audio plus character-level timings instead of raw audio
	// bytes.
	withTimestamps := xaiOpts.WithTimestamps != nil && *xaiOpts.WithTimestamps
	audio := resp.Body
	var envelope *xaiSpeechTimestampsResponse
	if withTimestamps {
		resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
		if err := providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaXAISpeechTimestamps)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
			return nil, err
		}
		var parsed xaiSpeechTimestampsResponse
		if err := jsonexact.Unmarshal(resp.Body, &parsed); err != nil {
			return nil, providererrors.NewProviderError(m.Provider(), 0, "",
				fmt.Sprintf("failed to decode speech timestamps envelope: %v", err), err)
		}
		envelope = &parsed
		if envelope.Audio != nil && *envelope.Audio != "" {
			decoded, decErr := fileutil.ConvertBase64ToBytes(*envelope.Audio)
			if decErr != nil {
				return nil, providererrors.NewProviderError(m.Provider(), 0, "",
					fmt.Sprintf("failed to decode base64 audio: %v", decErr), decErr)
			}
			audio = decoded
		} else {
			// Empty audio is returned as-is so the core layer can surface
			// NoSpeechGeneratedError the same way the TS SDK does.
			audio = []byte{}
		}
	}

	xaiMetadata := map[string]interface{}{}
	if hasTraceID {
		xaiMetadata["traceId"] = traceID
	}
	if envelope != nil {
		if envelope.Duration != nil {
			xaiMetadata["duration"] = *envelope.Duration
		}
		if envelope.ContentType != nil {
			xaiMetadata["contentType"] = *envelope.ContentType
		}
		if envelope.AudioTimestamps != nil {
			xaiMetadata["audioTimestamps"] = map[string]interface{}{
				"graphChars": envelope.AudioTimestamps.GraphChars,
				"graphTimes": envelope.AudioTimestamps.GraphTimes,
			}
		}
	}
	// TS always returns providerMetadata.xai, even when empty.
	providerMetadata := map[string]interface{}{"xai": xaiMetadata}
	// createBinaryResponseHandler yields no raw value: the response body is
	// only reported for the JSON envelope returned with `with_timestamps`.
	var responseBody interface{}
	if envelope != nil {
		responseBody = providerutils.RawJSONBody(resp.Body)
	}

	return &types.SpeechResult{
		Audio:            audio,
		Warnings:         warnings,
		ProviderMetadata: providerMetadata,
		Request: &types.StepRequest{
			Body: string(requestBytes),
		},
		Response: &types.ResponseMetadata{
			Timestamp: timestamp,
			ModelID:   m.modelID,
			Headers:   flattenHeaders(resp.Headers),
			Body:      responseBody,
		},
	}, nil
}

func (m *SpeechModel) buildRequestBody(opts *provider.SpeechGenerateOptions) (map[string]interface{}, []types.Warning, error) {
	xaiOpts, err := extractXAISpeechProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, nil, err
	}
	warnings := []types.Warning{}

	codec := "mp3"
	if opts.OutputFormat != "" {
		switch opts.OutputFormat {
		case "mp3", "wav", "pcm", "mulaw", "alaw":
			codec = opts.OutputFormat
		default:
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "outputFormat",
				Details: fmt.Sprintf("Unsupported output format: %s. Using mp3 instead.", opts.OutputFormat),
			})
		}
	}

	if opts.Instructions != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "instructions",
			Details: "xAI speech models do not support the `instructions` option. Use xAI speech tags in `text` to control delivery.",
		})
	}

	outputFormat := map[string]interface{}{"codec": codec}
	if xaiOpts.SampleRate != nil {
		outputFormat["sample_rate"] = *xaiOpts.SampleRate
	}
	if xaiOpts.BitRate != nil {
		if codec == "mp3" {
			outputFormat["bit_rate"] = *xaiOpts.BitRate
		} else {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions",
				Details: "xAI `bitRate` is supported only for mp3 output. It was ignored.",
			})
		}
	}

	voice := opts.Voice
	if voice == "" {
		voice = "eve"
	}
	language := opts.Language
	if language == "" {
		language = "auto"
	}

	body := map[string]interface{}{
		"text":          opts.Text,
		"voice_id":      voice,
		"language":      language,
		"output_format": outputFormat,
	}
	if opts.Speed != nil {
		body["speed"] = *opts.Speed
	}
	if xaiOpts.OptimizeStreamingLatency != nil {
		body["optimize_streaming_latency"] = *xaiOpts.OptimizeStreamingLatency
	}
	if xaiOpts.TextNormalization != nil {
		body["text_normalization"] = *xaiOpts.TextNormalization
	}
	if xaiOpts.WithTimestamps != nil {
		body["with_timestamps"] = *xaiOpts.WithTimestamps
	}
	// TS copies xaiOptions?.<key> (zod .nullish keeps null), so an explicit
	// null is sent as null and replace: {} is sent as {}
	// (xai-speech-model.ts:128-138).
	rawXAI, _ := providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["xai"])
	for optionKey, bodyKey := range map[string]string{
		"optimizeStreamingLatency": "optimize_streaming_latency",
		"textNormalization":        "text_normalization",
		"withTimestamps":           "with_timestamps",
		"replace":                  "replace",
	} {
		if v, present := rawXAI[optionKey]; present && v == nil {
			body[bodyKey] = nil
		}
	}
	if _, isObject := rawXAI["replace"].(map[string]interface{}); isObject || len(xaiOpts.Replace) > 0 {
		replace := xaiOpts.Replace
		if replace == nil {
			replace = map[string]string{}
		}
		body["replace"] = replace
	}
	return body, warnings, nil
}

func extractXAISpeechProviderOptions(providerOptions map[string]interface{}) (XAISpeechProviderOptions, error) {
	var opts XAISpeechProviderOptions
	raw, ok := providerOptions["xai"]
	if !ok || raw == nil {
		return opts, nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw) // caller options: a non-finite number is invalid (zod), not null
	if err != nil {
		return opts, invalidXAIProviderOptions(err)
	}
	if err := unmarshalExactKeys(b, &opts); err != nil {
		return opts, invalidXAIProviderOptions(err)
	}
	if opts.SampleRate != nil && !xaiIntIn(*opts.SampleRate, 8000, 16000, 22050, 24000, 44100, 48000) {
		return opts, invalidXAIProviderOptions(fmt.Errorf("sampleRate must be one of 8000, 16000, 22050, 24000, 44100, or 48000"))
	}
	if opts.BitRate != nil && !xaiIntIn(*opts.BitRate, 32000, 64000, 96000, 128000, 192000) {
		return opts, invalidXAIProviderOptions(fmt.Errorf("bitRate must be one of 32000, 64000, 96000, 128000, or 192000"))
	}
	if opts.OptimizeStreamingLatency != nil && !xaiIntIn(*opts.OptimizeStreamingLatency, 0, 1, 2) {
		return opts, invalidXAIProviderOptions(fmt.Errorf("optimizeStreamingLatency must be 0, 1, or 2"))
	}
	return opts, nil
}

// xaiSpeechBodyOrder is the key order of TS getArgs' requestBody and
// output_format literals (xai-speech-model.ts).
var xaiSpeechBodyOrder = map[string][]string{
	"":              {"text", "voice_id", "language", "output_format", "speed", "optimize_streaming_latency", "text_normalization", "with_timestamps", "replace"},
	"output_format": {"codec", "sample_rate", "bit_rate"},
}
