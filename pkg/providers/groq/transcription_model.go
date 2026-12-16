package groq

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"reflect"
	"regexp"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// TranscriptionModel implements the provider.TranscriptionModel interface for
// Groq's Whisper-based batch transcription (POST /audio/transcriptions).
// Mirrors TS GroqTranscriptionModel; streaming transcription is out of scope.
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// NewTranscriptionModel creates a new Groq transcription model.
func NewTranscriptionModel(p *Provider, modelID string) *TranscriptionModel {
	return &TranscriptionModel{provider: p, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *TranscriptionModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *TranscriptionModel) Provider() string { return "groq.transcription" }

// ModelID returns the model ID.
func (m *TranscriptionModel) ModelID() string { return m.modelID }

// groqTranscriptionOptions mirrors groqTranscriptionModelOptions in TS.
type groqTranscriptionOptions struct {
	Language               *string
	Prompt                 *string
	ResponseFormat         *string
	Temperature            *float64
	TimestampGranularities []string
}

func resolveGroqTranscriptionOptions(providerOptions map[string]interface{}) groqTranscriptionOptions {
	raw, _ := providerOptions["groq"].(map[string]interface{})
	var opts groqTranscriptionOptions
	if raw == nil {
		return opts
	}
	if v, ok := raw["language"].(string); ok {
		opts.Language = &v
	}
	if v, ok := raw["prompt"].(string); ok {
		opts.Prompt = &v
	}
	if v, ok := raw["responseFormat"].(string); ok {
		opts.ResponseFormat = &v
	}
	if f, ok := groqNumber(raw["temperature"]); ok {
		opts.Temperature = &f
	}
	if arr, ok := raw["timestampGranularities"].([]interface{}); ok {
		for _, item := range arr {
			if s, ok := item.(string); ok {
				opts.TimestampGranularities = append(opts.TimestampGranularities, s)
			}
		}
	} else if arr, ok := raw["timestampGranularities"].([]string); ok {
		opts.TimestampGranularities = arr
	}
	return opts
}

// DoTranscribe performs batch speech-to-text transcription.
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("groq", opts.ProviderOptions["groq"]); err != nil {
			return nil, err
		}
	}
	return m.generate(ctx, groqTranscribeInput{
		bytesOpts:       opts,
		providerOptions: opts.ProviderOptions,
		headers:         opts.Headers,
	})
}

var _ provider.TranscriptionURLModel = (*TranscriptionModel)(nil)

// groqRedirectDeclineRe matches the Groq error for a URL it would have to
// follow a redirect for (TS doGenerateFromUrl).
var groqRedirectDeclineRe = regexp.MustCompile(`^failed to retrieve media: received status code: (301|302|303|307|308)\b`)

// DoTranscribeFromURL sends an HTTP(S) audio URL for Groq to fetch itself
// (TS 36802d48af doGenerateFromUrl): the form field `url` replaces `file`.
// Groq does not follow redirects for that URL, so a 400 "failed to retrieve
// media: received status code: 3xx" declines (nil, nil) and the caller falls
// back to the validated local download. A URL that is not http(s) or carries
// userinfo is an InvalidArgumentError; the fragment is not sent.
func (m *TranscriptionModel) DoTranscribeFromURL(ctx context.Context, opts *provider.TranscriptionURLOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionURLOptions{}
	}
	res, err := m.generate(ctx, groqTranscribeInput{
		audioURL:        opts.AudioURL,
		isURL:           true,
		providerOptions: opts.ProviderOptions,
		headers:         opts.Headers,
	})
	if err != nil {
		var perr *providererrors.ProviderError
		if errwalk.AsTarget(err, &perr) && perr.StatusCode == 400 && groqRedirectDeclineRe.MatchString(perr.Message) {
			return nil, nil
		}
		return nil, err
	}
	return res, nil
}

// groqTranscribeInput is the audio source and call settings of one request:
// bytes (DoTranscribe) or a URL (DoTranscribeFromURL).
type groqTranscribeInput struct {
	bytesOpts       *provider.TranscriptionOptions
	audioURL        string
	isURL           bool
	providerOptions map[string]interface{}
	headers         map[string]string
}

// groqTranscriptionURL validates and serializes the URL Groq fetches (TS
// getArgs URL branch): http(s) only, no userinfo, fragment cleared.
func groqTranscriptionURL(raw string) (string, error) {
	invalid := providererrors.NewArgumentError("audio", "Groq URL transcription requires an HTTP(S) URL without userinfo.", nil)
	u, err := urlnorm.Parse(raw)
	if err != nil {
		return "", invalid
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Username != "" || u.Password != "" {
		return "", invalid
	}
	u.Fragment = nil
	return u.String(), nil
}

func (m *TranscriptionModel) generate(ctx context.Context, in groqTranscribeInput) (*types.TranscriptionResult, error) {
	// TS reads currentDate at the start of doGenerate, before the request.
	timestamp := time.Now()
	// Typed-option ruling: Go-typed option literals are read in their JSON
	// form. TS getArgs parses providerOptions.groq before the audio is read.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(in.providerOptions)
	if optsErr1 != nil {
		return nil, optsErr1
	}
	in.providerOptions = optsChecked1
	if err := validateGroqTranscriptionOptions(in.providerOptions); err != nil {
		return nil, err
	}
	var audio []byte
	var audioURL, mimeType string
	if in.isURL {
		var err error
		if audioURL, err = groqTranscriptionURL(in.audioURL); err != nil {
			return nil, err
		}
	} else {
		var err error
		if audio, err = groqAudioBytes(in.bytesOpts); err != nil {
			return nil, err
		}
		// TS: mediaType ?? 'audio/wav'.
		mimeType = in.bytesOpts.MimeType
		if mimeType == "" {
			mimeType = "audio/wav"
		}
	}
	groqOpts := resolveGroqTranscriptionOptions(in.providerOptions)

	body, contentType, err := m.buildMultipartBody(audio, audioURL, in.isURL, mimeType, groqOpts)
	if err != nil {
		return nil, err
	}

	resp, err := m.provider.client.Do(ctx, internalhttp.Request{
		Method:  "POST",
		Path:    "/v1/audio/transcriptions",
		Body:    body,
		Headers: internalhttp.MergeHeaders(in.headers, map[string]string{"Content-Type": contentType}),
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
		return nil, providererrors.NewProviderError("groq", 0, "", err.Error(), err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// TS groqFailedResponseHandler: error.message from the JSON envelope,
		// otherwise the status text; headers and body in both cases.
		statusErr := resp.StatusError(resp.Body)
		perr, _ := groqHTTPError(statusErr, statusErr)
		return nil, perr
	}

	responseHeaders := providerutils.ExtractHeaders(resp.Headers)

	// A plain-text response (responseFormat: "text") is not JSON; only try
	// the JSON path when the response doesn't look like bare text.
	if groqOpts.ResponseFormat != nil && *groqOpts.ResponseFormat == "text" {
		// TS groqTextTranscriptionResponseHandler: textDecoder.decode(value)
		// of createBinaryResponseHandler, which fails a null body (204 / 205)
		// with "Response body is empty".
		if err := fileutil.EmptyBinaryBodyError("groq", resp.StatusCode, http.Header(resp.Headers)); err != nil {
			return nil, err
		}
		text := prompt.DecodeUTF8Text(resp.Body)
		return &types.TranscriptionResult{
			Text:     text,
			Warnings: []types.Warning{}, // TS always returns warnings: []
			Response: &types.ResponseMetadata{
				Timestamp: timestamp,
				ModelID:   m.modelID,
				Headers:   responseHeaders,
				Body:      text,
			},
		}, nil
	}

	// TS createJsonResponseHandler reads response.text() before JSON.parse.
	resp.Body = []byte(textdecode.UTF8(resp.Body))
	if err := providerutils.MediaResponseValidator("groq", providerutils.SchemaGroqTranscr)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}

	var response groqTranscriptionResponse
	if err := jsonexact.Unmarshal(resp.Body, &response); err != nil {
		return nil, fmt.Errorf("groq: failed to decode transcription response: %w", err)
	}

	result := &types.TranscriptionResult{
		Text:     response.Text,
		Language: response.Language,
		Warnings: []types.Warning{}, // TS always returns warnings: []
	}
	if response.Duration != nil {
		result.DurationInSeconds = response.Duration
	}

	switch {
	// TS `segments?.map(...) ?? words?.map(...)`: an empty segments array wins.
	case response.Segments != nil:
		for _, seg := range response.Segments {
			result.Segments = append(result.Segments, types.TranscriptionTimestamp{
				Text:  seg.Text,
				Start: seg.Start,
				End:   seg.End,
			})
		}
	case response.Words != nil:
		// Fall back to word-level timestamps when segment timestamps aren't
		// available (TS: response.segments?.map(...) ?? response.words?.map(...)).
		for _, word := range response.Words {
			result.Segments = append(result.Segments, types.TranscriptionTimestamp{
				Text:  word.Word,
				Start: word.Start,
				End:   word.End,
			})
		}
	}

	result.Response = &types.ResponseMetadata{
		Timestamp: timestamp,
		ModelID:   m.modelID,
		Headers:   responseHeaders,
		Body:      providerutils.RawJSONBody(resp.Body),
	}
	return result, nil
}

func groqAudioBytes(opts *provider.TranscriptionOptions) ([]byte, error) {
	if len(opts.Audio) > 0 {
		return opts.Audio, nil
	}
	if opts.AudioBase64 != "" {
		decoded, err := types.DecodeFileDataString(opts.AudioBase64)
		if err != nil {
			return nil, fmt.Errorf("groq: failed to decode base64 audio: %w", err)
		}
		return decoded, nil
	}
	return nil, fmt.Errorf("groq: no audio data provided")
}

func (m *TranscriptionModel) buildMultipartBody(audio []byte, audioURL string, isURL bool, mediaType string, opts groqTranscriptionOptions) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	if err := providerutils.WriteFormDataField(writer, "model", m.modelID); err != nil {
		return nil, "", err
	}

	if isURL {
		if err := providerutils.WriteFormDataField(writer, "url", audioURL); err != nil {
			return nil, "", err
		}
	} else {
		part, err := providerutils.CreateTypedFormFile(writer, "file", "audio."+groqAudioExtension(mediaType), mediaType)
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(audio); err != nil {
			return nil, "", err
		}
	}

	// TS appends every defined option, including an empty string.
	if opts.Language != nil {
		if err := providerutils.WriteFormDataField(writer, "language", *opts.Language); err != nil {
			return nil, "", err
		}
	}
	// TS appends every defined option, including an empty string.
	if opts.Prompt != nil {
		if err := providerutils.WriteFormDataField(writer, "prompt", *opts.Prompt); err != nil {
			return nil, "", err
		}
	}
	if opts.ResponseFormat != nil {
		if err := providerutils.WriteFormDataField(writer, "response_format", *opts.ResponseFormat); err != nil {
			return nil, "", err
		}
	}
	if opts.Temperature != nil {
		if err := providerutils.WriteFormDataField(writer, "temperature", providerutils.JSNumberString(*opts.Temperature)); err != nil {
			return nil, "", err
		}
	}
	for _, granularity := range opts.TimestampGranularities {
		if err := providerutils.WriteFormDataField(writer, "timestamp_granularities[]", granularity); err != nil {
			return nil, "", err
		}
	}

	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}

func groqAudioExtension(mediaType string) string {
	return providerutils.MediaTypeToExtension(mediaType)
}

// groqTranscriptionResponse mirrors groqTranscriptionResponseSchema in TS.
// Additional fields (task, language, duration, segments, words) are only
// present when response_format is verbose_json.
type groqTranscriptionResponse struct {
	Text     string   `json:"text"`
	Task     string   `json:"task,omitempty"`
	Language string   `json:"language,omitempty"`
	Duration *float64 `json:"duration,omitempty"`
	Segments []struct {
		Text  string  `json:"text"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"segments,omitempty"`
	Words []struct {
		Word  string  `json:"word"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"words,omitempty"`
	XGroq struct {
		ID string `json:"id"`
	} `json:"x_groq,omitempty"`
}

// validateGroqTranscriptionOptions mirrors TS parseProviderOptions with
// groqTranscriptionModelOptions: language/prompt/responseFormat are nullish
// strings, temperature a nullish number in [0, 1], timestampGranularities a
// nullish array of strings. A violation is an InvalidArgumentError.
func validateGroqTranscriptionOptions(providerOptions map[string]interface{}) error {
	raw, ok := providerOptions["groq"]
	if !ok || raw == nil {
		return nil
	}
	fail := func(msg string) error {
		return providererrors.NewArgumentError("providerOptions", "invalid groq provider options", errors.New(msg))
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return fail("Invalid input: expected object")
	}
	for _, key := range []string{"language", "prompt", "responseFormat"} {
		if v, ok := m[key]; ok && v != nil {
			if _, isString := v.(string); !isString {
				return fail("Invalid input: expected string at " + key)
			}
		}
	}
	if v, ok := m["temperature"]; ok && v != nil {
		f, isNumber := groqNumber(v)
		if !isNumber {
			return fail("Invalid input: expected number at temperature")
		}
		if f < 0 || f > 1 {
			return fail("Invalid input: expected number between 0 and 1 at temperature")
		}
	}
	if v, ok := m["timestampGranularities"]; ok && v != nil {
		switch list := v.(type) {
		case []string:
		case []interface{}:
			for _, item := range list {
				if _, isString := item.(string); !isString {
					return fail("Invalid input: expected string at timestampGranularities")
				}
			}
		default:
			return fail("Invalid input: expected array at timestampGranularities")
		}
	}
	return nil
}

// groqNumber is a z.number() value as float64: any Go integer kind or a
// finite float (zod 4 rejects NaN and +/-Infinity).
func groqNumber(v interface{}) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}
