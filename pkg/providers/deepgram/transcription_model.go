package deepgram

import (
	"context"
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TranscriptionModel implements the provider.TranscriptionModel interface for Deepgram
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// NewTranscriptionModel creates a new Deepgram transcription model
func NewTranscriptionModel(provider *Provider, modelID string) *TranscriptionModel {
	return &TranscriptionModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *TranscriptionModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *TranscriptionModel) Provider() string {
	return "deepgram.transcription"
}

// ModelID returns the model ID
func (m *TranscriptionModel) ModelID() string {
	return m.modelID
}

// extractTranscriptionOptions reads Deepgram-specific transcription options
// from the provider options map.
func extractTranscriptionOptions(providerOptions map[string]interface{}) *TranscriptionModelOptions {
	if providerOptions == nil {
		return nil
	}
	raw, ok := providerOptions["deepgram"]
	if !ok || raw == nil {
		return nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil
	}
	var opts TranscriptionModelOptions
	if err := json.Unmarshal(jsonexact.Filter(b, &opts), &opts); err != nil {
		return nil
	}
	return &opts
}

// buildQueryParams builds the /v1/listen query parameters, mirroring
// DeepgramTranscriptionModel.getArgs.
//
// A list option (redact) is several values of one key: Deepgram takes them as
// repeated parameters (redact=pci&redact=ssn), not comma-joined (TS 29dc37561d).
func (m *TranscriptionModel) buildQueryParams(opts *provider.TranscriptionOptions) map[string][]string {
	query := map[string][]string{"model": {m.modelID}}
	dgOpts := extractTranscriptionOptions(opts.ProviderOptions)
	rawOpts, _ := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["deepgram"].(map[string]interface{})

	// Shared Language/Timestamps options (Go's provider-agnostic surface).
	if opts.Language != "" {
		query["language"] = []string{opts.Language}
	}
	if opts.Timestamps {
		query["punctuate"] = []string{"true"}
		query["utterances"] = []string{"true"}
	}

	if dgOpts != nil {
		setQueryBool(query, "detect_entities", dgOpts.DetectEntities)
		// TS `value !== undefined` keeps an empty string ("language=").
		setQueryString(query, rawOpts, "language", "language", dgOpts.Language)
		setQueryBool(query, "detect_language", dgOpts.DetectLanguage)
		setQueryBool(query, "diarize", dgOpts.Diarize)
		setQueryBool(query, "filler_words", dgOpts.FillerWords)
		setQueryBool(query, "intents", dgOpts.Intents)
		setQueryString(query, rawOpts, "keyterm", "keyterm", dgOpts.Keyterm)
		setQueryBool(query, "mip_opt_out", dgOpts.MipOptOut)
		setQueryBool(query, "paragraphs", dgOpts.Paragraphs)
		setQueryBool(query, "punctuate", dgOpts.Punctuate)
		if dgOpts.Redact != nil {
			// TS: an array appends each entry as its own parameter (an empty
			// array sends none), anything else is String(value).
			query["redact"] = deepgramQueryValues(dgOpts.Redact)
		}
		setQueryString(query, rawOpts, "replace", "replace", dgOpts.Replace)
		setQueryString(query, rawOpts, "search", "search", dgOpts.Search)
		setQueryBool(query, "sentiment", dgOpts.Sentiment)
		setQueryBool(query, "smart_format", dgOpts.SmartFormat)
		if dgOpts.Summarize != nil {
			query["summarize"] = []string{deepgramQueryStringValue(dgOpts.Summarize)}
		}
		setQueryBool(query, "topics", dgOpts.Topics)
		setQueryBool(query, "utterances", dgOpts.Utterances)
		if dgOpts.UttSplit != nil {
			query["utt_split"] = []string{providerutils.JSNumberString(*dgOpts.UttSplit)}
		}
	}

	return query
}

// transcriptionQueryOrder is the TS getArgs body key order.
var transcriptionQueryOrder = []string{
	"model", "detect_entities", "detect_language", "diarize", "filler_words", "intents",
	"keyterm", "language", "mip_opt_out", "paragraphs", "punctuate", "redact", "replace", "search",
	"sentiment", "smart_format", "summarize", "topics", "utterances", "utt_split",
}

// transcriptionSearchParams orders the /v1/listen query like TS; a key
// outside the TS body (none today) follows in sorted order.
func transcriptionSearchParams(query map[string][]string) *internalhttp.SearchParams {
	p := internalhttp.NewSearchParams()
	seen := make(map[string]bool, len(query))
	for _, k := range transcriptionQueryOrder {
		if values, ok := query[k]; ok {
			for _, v := range values {
				p.Append(k, v)
			}
			seen[k] = true
		}
	}
	rest := make([]string, 0)
	for k := range query {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		for _, v := range query[k] {
			p.Append(k, v)
		}
	}
	return p
}

// setQueryString sets query[key] to the string option when it is present in
// the raw provider options, including "" (TS keeps any non-undefined value).
func setQueryString(query map[string][]string, raw map[string]interface{}, key, option, typed string) {
	if v, ok := raw[option].(string); ok {
		query[key] = []string{v}
	} else if typed != "" {
		query[key] = []string{typed} // typed options struct (no raw map): "" is indistinguishable from unset
	}
}

func setQueryBool(query map[string][]string, key string, value *bool) {
	if value != nil {
		query[key] = []string{strconv.FormatBool(*value)}
	}
}

// deepgramQueryValues is the TS `Array.isArray(value) ? value : [value]` loop
// over String(entry): an array gives one value per entry, anything else one.
func deepgramQueryValues(value interface{}) []string {
	switch items := value.(type) {
	case []interface{}:
		parts := make([]string, len(items))
		for i, item := range items {
			parts[i] = cycleguard.Sprint(item)
		}
		return parts
	case []string:
		return append([]string{}, items...)
	}
	return []string{cycleguard.Sprint(value)}
}

// deepgramQueryStringValue mirrors TS's `String(value)` coercion used when
// building /v1/listen query params (deepgram-transcription-model.ts:88-94):
// a JS array stringifies to its elements joined with commas (no brackets or
// spaces), unlike Go's fmt.Sprint("%v")-style formatting of a slice/
// []interface{}, which would otherwise produce "[a b]".
func deepgramQueryStringValue(value interface{}) string {
	if items, ok := value.([]interface{}); ok {
		parts := make([]string, len(items))
		for i, item := range items {
			parts[i] = cycleguard.Sprint(item)
		}
		return strings.Join(parts, ",")
	}
	if items, ok := value.([]string); ok {
		return strings.Join(items, ",")
	}
	return cycleguard.Sprint(value)
}

// DoTranscribe performs speech-to-text transcription
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	// TS 743e15b5f5: Flux models are streaming-only (/v2/listen); the check
	// comes before anything else, so no request is made.
	if isFluxTranscriptionModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "non-streaming transcription with " + m.modelID,
			Message:       "Deepgram " + m.modelID + " is a streaming-only model; use StreamTranscription instead.",
		}
	}
	if opts != nil {
		if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
			return nil, err
		}
	}
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	// TS: currentDate is taken before the request is sent.
	currentDate := time.Now()
	query := m.buildQueryParams(opts)
	// TS 0e37b9792e: the listen endpoint takes the raw file, so a base64
	// string audio is decoded (a malformed string fails before any request).
	audio, err := transcriptionContent(opts)
	if err != nil {
		return nil, err
	}

	req := internalhttp.Request{
		Method: http.MethodPost,
		Path:   "/v1/listen",
		Body:   audio,
		Headers: internalhttp.MergeHeaders(opts.Headers, map[string]string{
			"Content-Type": opts.MimeType,
		}),
		// TS URLSearchParams over Object.entries(body): the getArgs key
		// order, not Go's sorted map keys.
		SearchParams: transcriptionSearchParams(query),
		// TS createJsonResponseHandler(deepgramTranscriptionResponseSchema).
		ValidateResponse: validateTranscriptionResponse,
	}

	var response deepgramTranscriptionResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, req, &response)
	if err != nil {
		return nil, handleError("deepgram", err)
	}

	result, err := m.convertResponse(response, httpResp, currentDate)
	if err != nil {
		return nil, err
	}
	// TS 5b89b2560c: batch transcription ignores the streaming options.
	if streaming, present := rawTranscriptionOptions(opts.ProviderOptions)["streaming"]; present && streaming != nil {
		result.Warnings = append(result.Warnings, types.Warning{
			Type:    "unsupported",
			Feature: "providerOptions.deepgram.streaming",
			Details: "Deepgram batch transcription does not support streaming options.",
		})
	}
	return result, nil
}

func (m *TranscriptionModel) convertResponse(response deepgramTranscriptionResponse, httpResp *internalhttp.Response, currentDate time.Time) (*types.TranscriptionResult, error) {
	var (
		text     string
		segments []types.TranscriptionTimestamp
		language string
	)
	if len(response.Results.Channels) > 0 {
		channel := response.Results.Channels[0]
		language = channel.DetectedLanguage
		if len(channel.Alternatives) > 0 {
			alt := channel.Alternatives[0]
			text = alt.Transcript
			for _, word := range alt.Words {
				segments = append(segments, types.TranscriptionTimestamp{
					Text:  word.Word,
					Start: word.Start,
					End:   word.End,
				})
			}
		}
	}
	if segments == nil {
		segments = []types.TranscriptionTimestamp{}
	}

	var durationInSeconds *float64
	if response.Metadata != nil {
		d := response.Metadata.Duration
		durationInSeconds = &d
	}

	result := &types.TranscriptionResult{
		Text:              text,
		Segments:          segments,
		Timestamps:        segments,
		Language:          language,
		DurationInSeconds: durationInSeconds,
		Warnings:          []types.Warning{},
		Usage: types.TranscriptionUsage{
			DurationSeconds: durationValue(durationInSeconds),
		},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(httpResp.Headers),
			Body:      providerutils.RawJSONBody(httpResp.Body),
		},
	}
	// TS: `...(durationInSeconds != null ? { usage: { seconds: durationInSeconds } } : {})`.
	if durationInSeconds != nil {
		result.ProviderUsage = map[string]interface{}{"seconds": *durationInSeconds}
	}
	return result, nil
}

func durationValue(duration *float64) float64 {
	if duration == nil {
		return 0
	}
	return *duration
}

// deepgramTranscriptionResponse holds only the fields
// deepgramTranscriptionResponseSchema declares (zod strips the rest).
type deepgramTranscriptionResponse struct {
	Metadata *struct {
		Duration float64 `json:"duration"`
	} `json:"metadata"`
	Results struct {
		Channels []struct {
			DetectedLanguage string `json:"detected_language"`
			Alternatives     []struct {
				Transcript string `json:"transcript"`
				Words      []struct {
					Word  string  `json:"word"`
					Start float64 `json:"start"`
					End   float64 `json:"end"`
				} `json:"words"`
			} `json:"alternatives"`
		} `json:"channels"`
	} `json:"results"`
}

// transcriptionContent is the request content: the audio bytes, or the decoded
// bytes of a base64 string audio (convertBase64ToUint8Array, so base64url and
// unpadded input decode and a malformed string is the atob error).
func transcriptionContent(opts *provider.TranscriptionOptions) ([]byte, error) {
	if len(opts.Audio) == 0 && opts.AudioBase64 != "" {
		return fileutil.ConvertBase64ToBytes(opts.AudioBase64)
	}
	return opts.Audio, nil
}
