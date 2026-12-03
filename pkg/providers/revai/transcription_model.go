package revai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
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
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// pollTimeout and pollInterval mirror RevaiTranscriptionModel.doGenerate's
// polling loop in the TypeScript SDK (variables so tests can shorten them).
var (
	pollTimeout  = 60 * time.Second
	pollInterval = 1 * time.Second
)

// TranscriptionModel implements provider.TranscriptionModel for Rev.ai's
// async job flow: submit a job, poll its status until it finishes, then
// fetch the transcript.
type TranscriptionModel struct {
	provider *Provider
	modelID  string
}

// SpecificationVersion returns the specification version.
func (m *TranscriptionModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *TranscriptionModel) Provider() string { return "revai.transcription" }

// ModelID returns the model ID.
func (m *TranscriptionModel) ModelID() string { return m.modelID }

type revaiJobResponse struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Language string `json:"language"`
}

type revaiTranscriptElement struct {
	Type string `json:"type"`
	// Value is the element text. TS (`z.string().nullish()`) lets it be
	// null or absent; `+=` on it then yields "null" / "undefined" in segment
	// text, while Array.join treats both as "" in the monologue text.
	Value revaiNullableString `json:"value"`
	TS    *float64            `json:"ts"`
	EndTS *float64            `json:"end_ts"`
}

// revaiNullableString records whether a JSON string was a string, null or
// absent.
type revaiNullableString struct {
	Str  string
	Null bool // explicit JSON null
	Set  bool // present as a string
}

// UnmarshalJSON implements json.Unmarshaler (only called when present).
func (s *revaiNullableString) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		s.Null = true
		return nil
	}
	s.Set = true
	return json.Unmarshal(b, &s.Str)
}

// concat is the JS `"" + value` rendering.
func (s revaiNullableString) concat() string {
	switch {
	case s.Set:
		return s.Str
	case s.Null:
		return "null"
	}
	return "undefined"
}

type revaiTranscriptMonologue struct {
	Elements []revaiTranscriptElement `json:"elements"`
}

type revaiTranscriptResponse struct {
	Monologues []revaiTranscriptMonologue `json:"monologues"`
}

// DoTranscribe submits a transcription job, polls it to completion, and
// fetches the resulting transcript.
func (m *TranscriptionModel) DoTranscribe(ctx context.Context, opts *provider.TranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	if err := validateOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "revai"); err != nil {
		return nil, err
	}
	currentDate := time.Now()

	body, contentType, err := m.buildMultipartBody(opts)
	if err != nil {
		return nil, err
	}

	var submission revaiJobResponse
	_, err = m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaRevAIJob),
		Method:           http.MethodPost,
		Path:             "/speechtotext/v1/jobs",
		Body:             body,
		Headers:          internalhttp.MergeHeaders(opts.Headers, map[string]string{"Content-Type": contentType}),
	}, &submission)
	if err != nil {
		return nil, handleError(err)
	}
	if submission.Status == "failed" {
		// TS AISDKError TranscriptionJobSubmissionFailed (cause: the response).
		failure := providererrors.NewProviderError("revai", 0, "TranscriptionJobSubmissionFailed", "Failed to submit transcription job to Rev.ai", nil)
		failure.Data = submission
		return nil, failure
	}

	// TS polls only while the job is not yet "transcribed".
	if submission.Status != "transcribed" {
		if _, err := m.pollJobStatus(ctx, submission, opts.Headers); err != nil {
			return nil, err
		}
	}

	var transcript revaiTranscriptResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaRevAITranscript),
		Method:           http.MethodGet,
		Path:             fmt.Sprintf("/speechtotext/v1/jobs/%s/transcript", providerutils.EncodePathSegment(submission.ID)),
		Headers:          opts.Headers,
	}, &transcript)
	if err != nil {
		return nil, handleError(err)
	}

	text, segments, durationInSeconds := convertRevaiTranscript(transcript)

	return &types.TranscriptionResult{
		Text:       text,
		Segments:   segments,
		Timestamps: segments,
		// TS reports the submission response's language, not the polled one.
		Language:          submission.Language,
		DurationInSeconds: &durationInSeconds,
		Warnings:          []types.Warning{},
		Usage:             types.TranscriptionUsage{DurationSeconds: durationInSeconds},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(httpResp.Headers),
			Body:      providerutils.RawJSONBody(httpResp.Body),
		},
	}, nil
}

// pollJobStatus polls the job status endpoint until it reaches "transcribed"
// or "failed", or pollTimeout elapses. The URL is built from this provider's
// own configured base URL with a job ID substituted into a fixed path
// template (not taken verbatim from a provider response), but polling
// through fileutil.PollJSON with a trusted-origin validator still guards
// against a compromised or misbehaving redirect hop.
func (m *TranscriptionModel) pollJobStatus(ctx context.Context, submission revaiJobResponse, headers map[string]string) (*revaiJobResponse, error) {
	jobID := submission.ID
	pollOpts := fileutil.TrustedOriginDownloadOptions(m.provider.config.BaseURL, m.provider.client.HTTPClient().Transport)
	pollOpts.Headers = version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{"Authorization": "Bearer " + providerutils.APIKeyOrEnv(m.provider.config.APIKey, "REVAI_API_KEY")}, m.provider.config.Headers, headers), version.ProviderUserAgent("revai"))

	pollURL := m.provider.config.BaseURL + "/speechtotext/v1/jobs/" + providerutils.EncodePathSegment(jobID)
	start := time.Now()
	for {
		// TS checks the timeout first; getFromApi then rejects with the abort
		// reason.
		if time.Since(start) > pollTimeout {
			// TS AISDKError TranscriptionJobPollingTimedOut (cause: the
			// submission response).
			timedOut := providererrors.NewProviderError("revai", 0, "TranscriptionJobPollingTimedOut", "Transcription job polling timed out", nil)
			timedOut.Data = submission
			return nil, timedOut
		}
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		default:
		}

		download, err := fileutil.DownloadWithMetadata(ctx, pollURL, pollOpts)
		if err != nil {
			// TS getFromApi handleFetchError: a network failure is the
			// retryable "Cannot connect to API" error, an abort stays as is.
			if cause, ok := fileutil.TransportFailure(err); ok {
				err = internalhttp.TransportErrorCtx(ctx, cause)
			}
			return nil, handleError(err)
		}
		// TS createJsonResponseHandler(revaiTranscriptionJobResponseSchema),
		// over response.text() (TextDecoder).
		download.Data = []byte(textdecode.UTF8(download.Data))
		if err := providerutils.MediaResponseValidator("revai.transcription", providerutils.SchemaRevAIJob)(http.StatusOK, http.Header(download.Headers), download.Data); err != nil {
			return nil, err
		}
		var status revaiJobResponse
		if err := jsonexact.Unmarshal(download.Data, &status); err != nil {
			return nil, fmt.Errorf("revai: failed to decode job status: %w", err)
		}

		switch status.Status {
		case "transcribed":
			return &status, nil
		case "failed":
			// TS AISDKError TranscriptionJobFailed (cause: the job response).
			failure := providererrors.NewProviderError("revai", 0, "TranscriptionJobFailed", "Transcription job failed", nil)
			failure.Data = status
			return nil, failure
		}

		select {
		case <-ctx.Done():
			// TS delay(pollingInterval) has no signal: the next getFromApi
			// rejects with the abort reason.
			return nil, context.Cause(ctx)
		case <-time.After(pollInterval):
		}
	}
}

func (m *TranscriptionModel) buildMultipartBody(opts *provider.TranscriptionOptions) (*bytes.Buffer, string, error) {
	revaiOpts := extractOptions(opts.ProviderOptions)

	audio := opts.Audio
	if len(audio) == 0 && opts.AudioBase64 != "" {
		decoded, err := fileutil.ConvertBase64ToBytes(opts.AudioBase64)
		if err != nil {
			return nil, "", fmt.Errorf("revai: failed to decode base64 audio: %w", err)
		}
		audio = decoded
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	part, err := providerutils.CreateTypedFormFile(writer, "media", "audio."+revaiAudioExtension(opts.MimeType), opts.MimeType)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(audio); err != nil {
		return nil, "", err
	}

	config := map[string]interface{}{"transcriber": m.modelID}
	for k, v := range revaiOpts {
		config[k] = v
	}
	// TS JSON.stringify(transcriptionModelOptions): transcriber, then the
	// options in formDataConfig order (r91 provc-07).
	configJSON, err := providerutils.StringifyOrderedErr(config, map[string][]string{"": append([]string{"transcriber"}, revaiConfigKeys...)})
	if err != nil {
		return nil, "", err
	}
	if err := providerutils.WriteFormDataField(writer, "config", configJSON); err != nil {
		return nil, "", err
	}

	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}

func revaiAudioExtension(mimeType string) string {
	return providerutils.MediaTypeToExtension(mimeType)
}

// convertRevaiTranscript mirrors RevaiTranscriptionModel.doGenerate's
// monologue -> text/segments/duration conversion.
func convertRevaiTranscript(transcript revaiTranscriptResponse) (string, []types.TranscriptionTimestamp, float64) {
	var durationInSeconds float64
	segments := make([]types.TranscriptionTimestamp, 0)
	textParts := make([]string, 0, len(transcript.Monologues))

	for _, monologue := range transcript.Monologues {
		var monologueText string
		for _, el := range monologue.Elements {
			monologueText += el.Value.Str
		}
		textParts = append(textParts, monologueText)

		var currentSegmentText string
		var segmentStart float64
		hasStartedSegment := false

		for _, el := range monologue.Elements {
			currentSegmentText += el.Value.concat()

			if el.Type != "text" {
				continue
			}
			if el.EndTS != nil && *el.EndTS > durationInSeconds {
				durationInSeconds = *el.EndTS
			}
			if !hasStartedSegment && el.TS != nil {
				segmentStart = *el.TS
				hasStartedSegment = true
			}
			if el.EndTS != nil && hasStartedSegment {
				if trimmed := providerutils.JSTrim(currentSegmentText); trimmed != "" {
					segments = append(segments, types.TranscriptionTimestamp{
						Text:  trimmed,
						Start: segmentStart,
						End:   *el.EndTS,
					})
				}
				currentSegmentText = ""
				hasStartedSegment = false
			}
		}

		if hasStartedSegment {
			if trimmed := providerutils.JSTrim(currentSegmentText); trimmed != "" {
				end := segmentStart + 1
				if durationInSeconds > segmentStart {
					end = durationInSeconds
				}
				segments = append(segments, types.TranscriptionTimestamp{
					Text:  trimmed,
					Start: segmentStart,
					End:   end,
				})
			}
		}
	}

	return strings.Join(textParts, " "), segments, durationInSeconds
}
