package fal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"net/http"
	"reflect"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// falTranscriptionStillInProgress is the special "not an error" detail the
// fal.ai queue API returns while a transcription job is still processing,
// matching fal-transcription-model.ts's failedResponseHandler check.
const falTranscriptionStillInProgress = "Request is still in progress"

// falTranscriptionPollTimeout is a var so in-package tests can shorten it.
var falTranscriptionPollTimeout = 60 * time.Second

// falTranscriptionPollInterval is a var (not const) so in-package tests can
// speed it up; production code never reassigns it.
var falTranscriptionPollInterval = 1 * time.Second

// TranscriptionModel implements the provider.TranscriptionModel interface
// for Fal.ai.
//
// It ports @ai-sdk/fal's FalTranscriptionModel (fal-transcription-model.ts):
// submits to the async queue at https://queue.fal.run/fal-ai/{modelId} and
// polls https://queue.fal.run/fal-ai/{modelId}/requests/{requestId} until
// the result is ready (or a 60s timeout elapses), independent of the
// provider's configured BaseURL (which only applies to the image model).
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// NewTranscriptionModel creates a new Fal.ai transcription model.
func NewTranscriptionModel(p *Provider, modelID string) *TranscriptionModel {
	return &TranscriptionModel{provider: p, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *TranscriptionModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *TranscriptionModel) Provider() string { return "fal.transcription" }

// ModelID returns the model ID.
func (m *TranscriptionModel) ModelID() string { return m.modelID }

type falTranscriptionQueueResponse struct {
	RequestID string `json:"request_id,omitempty"`
}

// falTranscriptionResultResponse mirrors falTranscriptionResponseSchema in
// fal-transcription-model.ts.
type falTranscriptionResultResponse struct {
	Text   string `json:"text"`
	Chunks []struct {
		Text      string    `json:"text"`
		Timestamp []float64 `json:"timestamp,omitempty"`
	} `json:"chunks,omitempty"`
	InferredLanguages []string `json:"inferred_languages,omitempty"`
}

// falTranscriptionParsedOptions mirrors falTranscriptionModelOptionsSchema
// in fal-transcription-model-options.ts, including its defaults. The *Null
// flags record an explicit JSON null, which zod's .nullish().default(x) keeps
// (the default only replaces an absent value).
type falTranscriptionParsedOptions struct {
	Language       string
	LanguageNull   bool
	Diarize        bool
	ChunkLevel     string
	ChunkLevelNull bool
	Version        string
	VersionNull    bool
	BatchSize      float64
	BatchSizeNull  bool
	NumSpeakers    *float64
}

// parseFalTranscriptionOptions applies the schema defaults from
// fal-transcription-model-options.ts (language: 'en', diarize: true,
// chunkLevel: 'segment', version: '3', batchSize: 64, numSpeakers: null).
// Defaults are only applied when providerOptions.fal is present (even as an
// empty object) — matching parseProviderOptions, which returns undefined
// (skipping the whole block in TS) when the key is entirely absent.
func parseFalTranscriptionOptions(raw interface{}) (*falTranscriptionParsedOptions, error) {
	out := &falTranscriptionParsedOptions{
		Language:   "en",
		Diarize:    true,
		ChunkLevel: "segment",
		Version:    "3",
		BatchSize:  64,
	}
	if raw == nil {
		return out, nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid fal provider options: expected object")
	}
	if v, present := m["language"]; present && v == nil {
		out.LanguageNull = true
	} else if s, ok := v.(string); ok {
		out.Language = s
	}
	if v, ok := m["diarize"].(bool); ok {
		out.Diarize = v
	}
	if v, present := m["chunkLevel"]; present && v == nil {
		out.ChunkLevelNull = true
	} else if s, ok := v.(string); ok {
		out.ChunkLevel = s
	}
	if v, present := m["version"]; present && v == nil {
		out.VersionNull = true
	} else if s, ok := v.(string); ok {
		out.Version = s
	}
	if v, present := m["batchSize"]; present && v == nil {
		out.BatchSizeNull = true
	} else if f, ok := toFalFloat64(v); ok {
		out.BatchSize = f
	}
	if v, ok := toFalFloat64(m["numSpeakers"]); ok {
		out.NumSpeakers = &v
	}
	return out, nil
}

func toFalFloat64(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	// Every other Go integer and float kind (typed literals).
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}

// buildRequestBody mirrors FalTranscriptionModel.getArgs in
// fal-transcription-model.ts.
func (m *TranscriptionModel) buildRequestBody(opts *provider.TranscriptionOptions) (map[string]interface{}, error) {
	body := map[string]interface{}{
		"task":        "transcribe",
		"diarize":     true,
		"chunk_level": "word",
	}

	if opts.ProviderOptions != nil {
		// TS parseProviderOptions: a null providerOptions.fal is absent.
		// Go-typed option literals read through their JSON form (typed-option
		// ruling).
		if raw, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["fal"]; ok && raw != nil {
			parsed, err := parseFalTranscriptionOptions(raw)
			if err != nil {
				return nil, err
			}
			// TS: language is assigned as-is (an explicit null is sent as
			// null); version and batchSize use `?? undefined`, so an explicit
			// null omits them; a null chunkLevel is falsy and keeps 'word'.
			if parsed.LanguageNull {
				body["language"] = nil
			} else {
				body["language"] = parsed.Language
			}
			if !parsed.VersionNull {
				body["version"] = parsed.Version
			}
			if !parsed.BatchSizeNull {
				body["batch_size"] = parsed.BatchSize
			}
			body["diarize"] = parsed.Diarize
			if !parsed.ChunkLevelNull && parsed.ChunkLevel != "" {
				body["chunk_level"] = parsed.ChunkLevel
			}
			if parsed.NumSpeakers != nil {
				body["num_speakers"] = *parsed.NumSpeakers
			}
		}
	}

	return body, nil
}

// DoTranscribe submits an audio transcription job and polls until complete.
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	body, err := m.buildRequestBody(opts)
	if err != nil {
		return nil, err
	}

	base64Audio := opts.AudioBase64
	if base64Audio == "" {
		base64Audio = base64.StdEncoding.EncodeToString(opts.Audio)
	}
	body["audio_url"] = fmt.Sprintf("data:%s;base64,%s", opts.MimeType, base64Audio)
	// TS getArgs insertion order, then `{...body, audio_url}`.
	orderedBody := jsonorder.New()
	for _, k := range []string{"task", "diarize", "chunk_level", "language", "version", "batch_size", "num_speakers", "audio_url"} {
		if v, ok := body[k]; ok {
			orderedBody.Set(k, v)
		}
	}

	currentDate := time.Now()

	submitPath := fmt.Sprintf("%s/fal-ai/%s", m.provider.queueHost, m.modelID)

	var submitResp falTranscriptionQueueResponse
	_, err = m.provider.absClient.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaFalJob),
		Method:           http.MethodPost,
		Path:             submitPath,
		Body:             orderedBody,
		Headers:          opts.Headers,
	}, &submitResp)
	if err != nil {
		return nil, m.handleError(err)
	}

	// TS: encodePathSegment(queueResponse.request_id ?? '') — a missing
	// request_id is not an error; the result URL is polled with an empty
	// segment.
	resultPath := fmt.Sprintf("%s/fal-ai/%s/requests/%s", m.provider.queueHost, m.modelID, providerutils.EncodePathSegment(submitResp.RequestID))

	result, responseHeaders, rawBody, err := m.pollForResult(ctx, resultPath, opts.Headers)
	if err != nil {
		return nil, err
	}

	segments := make([]types.TranscriptionTimestamp, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		start := 0.0
		end := 0.0
		if len(chunk.Timestamp) > 0 {
			start = chunk.Timestamp[0]
		}
		if len(chunk.Timestamp) > 1 {
			end = chunk.Timestamp[1]
		}
		segments = append(segments, types.TranscriptionTimestamp{
			Text:  chunk.Text,
			Start: start,
			End:   end,
		})
	}

	// durationInSeconds: chunks.at(-1)?.timestamp?.at(1) — the LAST chunk's
	// end timestamp specifically, not the max across all chunks.
	var duration *float64
	if n := len(result.Chunks); n > 0 {
		last := result.Chunks[n-1]
		if len(last.Timestamp) > 1 {
			d := last.Timestamp[1]
			duration = &d
		}
	}

	language := ""
	if len(result.InferredLanguages) > 0 {
		language = result.InferredLanguages[0]
	}

	usage := types.TranscriptionUsage{}
	if duration != nil {
		usage.DurationSeconds = *duration
	}

	var rawValue interface{}
	_ = jsonexact.Unmarshal(rawBody, &rawValue)

	return &types.TranscriptionResult{
		Text:              result.Text,
		Segments:          segments,
		Timestamps:        segments,
		Language:          language,
		DurationInSeconds: duration,
		Usage:             usage,
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   responseHeaders,
			Body:      rawValue,
		},
	}, nil
}

// pollForResult polls the fal.ai queue result endpoint every 1s (up to a
// 60s timeout), treating a `{"detail":"Request is still in progress"}` body
// as "keep polling" rather than a failure, matching
// FalTranscriptionModel.doGenerate's polling loop.
func (m *TranscriptionModel) pollForResult(ctx context.Context, resultPath string, headers map[string]string) (*falTranscriptionResultResponse, map[string]string, []byte, error) {
	deadline := time.Now().Add(falTranscriptionPollTimeout)

	for {
		resp, err := m.provider.absClient.Do(ctx, internalhttp.Request{
			Method:  http.MethodGet,
			Path:    resultPath,
			Headers: headers,
		})
		if err != nil {
			return nil, nil, nil, m.handleError(err)
		}
		// TS getFromApi handlers read the body as text (TextDecoder).
		resp.Body = []byte(textdecode.UTF8(resp.Body))

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			// TS failedResponseHandler reads `(await clone.json()).detail`: a
			// body that is not JSON (or is JSON null) throws, and getFromApi
			// wraps that in the APICallError 'Failed to process error
			// response' with the status code and headers
			// (get-from-api.ts:104-122).
			if trimmed := strings.TrimSpace(string(resp.Body)); !json.Valid(resp.Body) || trimmed == "null" {
				perr := providererrors.NewProviderErrorFromResponse(m.Provider(), 0, "", "Failed to process error response", resp.StatusError(resp.Body))
				// That APICallError carries the status code and headers but
				// no responseBody or data.
				perr.ResponseBody, perr.Data = "", nil
				return nil, nil, nil, perr
			}
			var detail struct {
				Detail string `json:"detail"`
			}
			_ = jsonexact.UnmarshalPlain(resp.Body, &detail) // TS clone.json(): plain JSON.parse
			if detail.Detail == falTranscriptionStillInProgress {
				if time.Now().After(deadline) {
					return nil, nil, nil, providererrors.NewProviderError(
						m.Provider(), 0, "TranscriptionRequestTimedOut", "Transcription request timed out after 60 seconds", nil,
					)
				}
				select {
				case <-ctx.Done():
					// TS delay(pollIntervalMs) has no signal: the next
					// getFromApi rejects with the abort reason.
					return nil, nil, nil, context.Cause(ctx)
				case <-time.After(falTranscriptionPollInterval):
				}
				continue
			}
			return nil, nil, nil, m.handleError(resp.StatusError(resp.Body))
		}

		if err := providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaFalTranscr)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
			return nil, nil, nil, err
		}
		var result falTranscriptionResultResponse
		if err := jsonexact.Unmarshal(resp.Body, &result); err != nil {
			return nil, nil, nil, fmt.Errorf("failed to decode fal transcription response: %w", err)
		}
		return &result, providerutils.ExtractHeaders(resp.Headers), resp.Body, nil
	}
}

func (m *TranscriptionModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return falAPIError(m.Provider(), statusErr, err)
	}
	// TS postJsonToApi / getFromApi let a transport failure (an abort, "Cannot
	// connect to API") propagate unchanged.
	return err
}
