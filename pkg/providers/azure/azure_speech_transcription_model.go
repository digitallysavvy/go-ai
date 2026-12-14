package azure

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	stdhttp "net/http"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// mediaTypeToExtension maps a media type to a file extension, mirroring TS
// provider-utils mediaTypeToExtension.
func mediaTypeToExtension(mediaType string) string {
	return providerutils.MediaTypeToExtension(mediaType)
}

// AzureSpeechTranscriptionModel is the Azure Speech "Fast Transcription" file
// backend for MAI-Transcribe-1.5 and MAI-Transcribe-2, mirroring TS
// AzureSpeechTranscriptionModel (azure-speech-transcription-model.ts): POST
// /speechtotext/transcriptions:transcribe?api-version=2025-10-15 with
// multipart form data.
type AzureSpeechTranscriptionModel struct {
	modelID    string
	url        func() (string, error)
	headers    func(ctx context.Context) (map[string]string, error)
	httpClient *stdhttp.Client
}

func newAzureSpeechTranscriptionModel(modelID string, url func() (string, error), headers func(ctx context.Context) (map[string]string, error), httpClient *stdhttp.Client) *AzureSpeechTranscriptionModel {
	return &AzureSpeechTranscriptionModel{modelID: modelID, url: url, headers: headers, httpClient: httpClient}
}

func (m *AzureSpeechTranscriptionModel) SpecificationVersion() string { return "v4" }
func (m *AzureSpeechTranscriptionModel) Provider() string             { return "azure.transcription" }
func (m *AzureSpeechTranscriptionModel) ModelID() string              { return m.modelID }

// azureSpeechTranscribeResponse mirrors TS azure-speech-transcription-model.ts's
// responseSchema.
type azureSpeechTranscribeResponse struct {
	CombinedPhrases []struct {
		Text string `json:"text"`
	} `json:"combinedPhrases"`
	DurationMilliseconds *float64            `json:"durationMilliseconds"`
	Phrases              []azureSpeechPhrase `json:"phrases"`
}

// AzureSpeechPhrase is one recognized phrase, exposed via
// providerMetadata["azure"]["phrases"] (TS AzureTranscriptionProviderMetadata).
type AzureSpeechPhrase struct {
	Text                 string            `json:"text"`
	OffsetMilliseconds   *float64          `json:"offsetMilliseconds,omitempty"`
	DurationMilliseconds *float64          `json:"durationMilliseconds,omitempty"`
	Locale               string            `json:"locale,omitempty"`
	Speaker              *int              `json:"speaker,omitempty"`
	Confidence           *float64          `json:"confidence,omitempty"`
	Words                []AzureSpeechWord `json:"words,omitempty"`
}

// AzureSpeechWord is one recognized word within an AzureSpeechPhrase.
type AzureSpeechWord struct {
	Text                 string   `json:"text"`
	OffsetMilliseconds   *float64 `json:"offsetMilliseconds,omitempty"`
	DurationMilliseconds *float64 `json:"durationMilliseconds,omitempty"`
}

type azureSpeechPhrase struct {
	Text                 string            `json:"text"`
	OffsetMilliseconds   *float64          `json:"offsetMilliseconds"`
	DurationMilliseconds *float64          `json:"durationMilliseconds"`
	Locale               *string           `json:"locale"`
	Speaker              *int              `json:"speaker"`
	Confidence           *float64          `json:"confidence"`
	Words                []azureSpeechWord `json:"words"`
}

type azureSpeechWord struct {
	Text                 string   `json:"text"`
	OffsetMilliseconds   *float64 `json:"offsetMilliseconds"`
	DurationMilliseconds *float64 `json:"durationMilliseconds"`
}

// DoGenerate transcribes audio via the Azure Speech Fast Transcription API,
// mirroring TS AzureSpeechTranscriptionModel#doGenerate.
func (m *AzureSpeechTranscriptionModel) DoGenerate(ctx context.Context, opts *provider.TranscriptionOptions, azureOpts AzureSpeechTranscriptionOptions) (*types.TranscriptionResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionOptions{}
	}
	timestamp := time.Now()

	maiModel, isMAI := getMAITranscribeModel(m.modelID)
	modelName := m.modelID
	if isMAI {
		modelName = maiModel.Name
	}
	// TS 41465fd1b6: the shared timestamp granularities map to timestamps
	// when providerOptions.azure.timestamps is unset.
	warnings := []types.Warning{}
	timestamps := azureOpts.Timestamps
	if opts.TimestampGranularities != nil {
		wantsWord, wantsSegment := false, false
		for _, g := range opts.TimestampGranularities {
			wantsWord = wantsWord || g == provider.TranscriptionTimestampGranularityWord
			wantsSegment = wantsSegment || g == provider.TranscriptionTimestampGranularitySegment
		}
		switch {
		case isMAI && !maiModel.SupportsTimestamps && (wantsWord || wantsSegment):
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "timestampGranularities",
				Details: maiModel.Name + " cannot return word or segment timings."})
		case timestamps == "":
			if wantsWord {
				timestamps = "word"
			} else if wantsSegment {
				timestamps = "segment"
			}
		case (wantsWord && timestamps != "word") || (wantsSegment && timestamps == "none"):
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "timestampGranularities",
				Details: fmt.Sprintf("providerOptions.azure.timestamps is \"%s\" and overrides the requested timestamp granularities.", timestamps)})
		}
	}
	if timestamps == "" && (!isMAI || maiModel.SupportsTimestamps) {
		timestamps = "segment"
	}

	// TS JSON.stringify drops undefined members, so unset options are omitted
	// rather than sent as null.
	modelOptions := map[string]interface{}{}
	if timestamps != "" {
		modelOptions["timestamps"] = timestamps
	}
	if azureOpts.TranscribeStyle != "" {
		modelOptions["transcribeStyle"] = azureOpts.TranscribeStyle
	}
	// Struct field order is TS's JSON.stringify member order: enhancedMode,
	// locales, diarization, phraseList.
	definition := azureSpeechDefinition{
		EnhancedMode: map[string]interface{}{
			"enabled":      true,
			"model":        modelName,
			"modelOptions": modelOptions,
		},
	}
	if azureOpts.Locales != nil {
		definition.Locales = azureOpts.Locales
	}
	if azureOpts.Diarization != nil {
		definition.Diarization = map[string]interface{}{"enabled": azureOpts.Diarization.Enabled}
	}
	if azureOpts.PhraseList != nil {
		definition.PhraseList = map[string]interface{}{"phrases": azureOpts.PhraseList.Phrases}
	}

	audio := opts.Audio
	if len(audio) == 0 && opts.AudioBase64 != "" {
		decoded, err := types.DecodeFileDataString(opts.AudioBase64)
		if err != nil {
			return nil, &providererrors.InvalidArgumentError{Field: "audio", Message: "invalid base64 audio: " + err.Error()}
		}
		audio = decoded
	}

	body, contentType, err := buildAzureSpeechTranscribeMultipart(audio, opts.MimeType, definition)
	if err != nil {
		return nil, err
	}

	urlStr, err := m.url()
	if err != nil {
		return nil, err
	}
	headers, err := m.headers(ctx)
	if err != nil {
		return nil, err
	}

	req, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodPost, urlStr, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	// TS postFormDataToApi appends the runtime user-agent tag.
	for k, v := range providerutils.WithUserAgentSuffix(internalhttp.MergeHeaders(headers, opts.Headers), providerutils.RuntimeEnvironmentUserAgent()) {
		req.Header.Set(k, v)
	}

	resp, err := internalhttp.WithFetchRedirects(m.httpClient).Do(req)
	if err != nil {
		// TS handleFetchError: abort and timeout unchanged, a rejected fetch
		// wrapper unchanged, else the retryable "Cannot connect to API" error.
		return nil, internalhttp.TransportErrorCtx(req.Context(), err)
	}
	defer resp.Body.Close() //nolint:errcheck

	respBody, err := fileutil.ReadResponseWithSizeLimit(resp, urlStr, fileutil.DefaultMaxDownloadSize)
	if err != nil {
		return nil, err
	}

	// TS postFormDataToApi treats any 2xx (response.ok) as success.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, azureSpeechAPIErrorText(m.Provider(), resp.StatusCode, fileutil.ResponseStatusText(resp), resp.Header, respBody, false)
	}

	respBody = []byte(textdecode.UTF8(respBody)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaAzureSpeechTr)(resp.StatusCode, resp.Header, respBody); err != nil {
		return nil, err
	}
	var parsed azureSpeechTranscribeResponse
	if err := providerutils.UnmarshalChunk(respBody, &parsed); err != nil {
		invalid := providererrors.NewProviderError(m.Provider(), resp.StatusCode, "", "failed to parse Azure Speech transcription response: "+err.Error(), err)
		_, invalid.ResponseHeaders, _ = (&internalhttp.HTTPStatusError{Headers: resp.Header}).HTTPStatusDetails() // TS APICallError responseHeaders / responseBody
		invalid.ResponseBody = string(respBody)
		return nil, invalid
	}

	var textParts []string
	for _, phrase := range parsed.CombinedPhrases {
		textParts = append(textParts, phrase.Text)
	}

	var segments []types.TranscriptionTimestamp
	var resultWords []types.TranscriptionWord
	languages := map[string]bool{}
	phrases := make([]AzureSpeechPhrase, 0, len(parsed.Phrases))
	for _, phrase := range parsed.Phrases {
		if phrase.OffsetMilliseconds != nil && phrase.DurationMilliseconds != nil {
			segments = append(segments, types.TranscriptionTimestamp{
				Text:  phrase.Text,
				Start: *phrase.OffsetMilliseconds / 1000,
				End:   (*phrase.OffsetMilliseconds + *phrase.DurationMilliseconds) / 1000,
			})
		}
		locale := ""
		if phrase.Locale != nil {
			locale = *phrase.Locale
			// TS: `phrase.locale ? [...] : []` -- an empty locale adds no language.
			if locale != "" {
				base := providerutils.JSToLower(strings.SplitN(locale, "-", 2)[0])
				languages[base] = true
			}
		}
		words := make([]AzureSpeechWord, 0, len(phrase.Words))
		for _, w := range phrase.Words {
			words = append(words, AzureSpeechWord(w))
			// TS 41465fd1b6: word timings with an offset and a duration.
			if w.OffsetMilliseconds != nil && w.DurationMilliseconds != nil {
				resultWords = append(resultWords, types.TranscriptionWord{Text: w.Text,
					StartSecond: *w.OffsetMilliseconds / 1000, EndSecond: (*w.OffsetMilliseconds + *w.DurationMilliseconds) / 1000})
			}
		}
		phrases = append(phrases, AzureSpeechPhrase{
			Text:                 phrase.Text,
			OffsetMilliseconds:   phrase.OffsetMilliseconds,
			DurationMilliseconds: phrase.DurationMilliseconds,
			Locale:               locale,
			Speaker:              phrase.Speaker,
			Confidence:           phrase.Confidence,
			Words:                words,
		})
	}

	// Only report a language when every phrase's locale shares the same
	// ISO-639-1 code; mixed results (e.g. en + fil) are reported as
	// undefined, mirroring TS's reportedLanguage logic.
	reportedLanguage := ""
	if len(languages) == 1 {
		for lang := range languages {
			// TS: /^[a-z]{2}$/
			if len(lang) == 2 && lang[0] >= 'a' && lang[0] <= 'z' && lang[1] >= 'a' && lang[1] <= 'z' {
				reportedLanguage = lang
			}
		}
	}

	var durationInSeconds *float64
	if parsed.DurationMilliseconds != nil {
		d := *parsed.DurationMilliseconds / 1000
		durationInSeconds = &d
	}

	// TS exposes the parsed JSON body; a []byte would marshal as base64.
	var rawBody interface{}
	if jsonexact.Unmarshal(respBody, &rawBody) != nil {
		rawBody = string(respBody)
	}
	return &types.TranscriptionResult{
		Text:              strings.Join(textParts, " "),
		Segments:          segments,
		Words:             resultWords,
		Language:          reportedLanguage,
		DurationInSeconds: durationInSeconds,
		Warnings:          warnings,
		ProviderMetadata: map[string]interface{}{
			"azure": map[string]interface{}{"phrases": phrases},
		},
		Response: &types.ResponseMetadata{
			Timestamp: timestamp,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(resp.Header),
			Body:      rawBody,
		},
	}, nil
}

// azureSpeechDefinition is the multipart `definition` JSON of a transcription
// request.
type azureSpeechDefinition struct {
	EnhancedMode map[string]interface{} `json:"enhancedMode"`
	Locales      []string               `json:"locales,omitempty"`
	Diarization  map[string]interface{} `json:"diarization,omitempty"`
	PhraseList   map[string]interface{} `json:"phraseList,omitempty"`
}

func buildAzureSpeechTranscribeMultipart(audio []byte, mimeType string, definition azureSpeechDefinition) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	extension := mediaTypeToExtension(mimeType)
	// TS: new Blob([...], {type: mediaType}) named `audio.${ext}`; the part
	// carries the media type and an empty extension is kept as-is.
	part, err := providerutils.CreateTypedFormFile(writer, "audio", "audio."+extension, mimeType)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(audio); err != nil {
		return nil, "", err
	}

	definitionJSON, err := jsonstr.StdMarshal(definition)
	if err != nil {
		return nil, "", err
	}
	if err := providerutils.WriteFormDataField(writer, "definition", string(definitionJSON)); err != nil {
		return nil, "", err
	}

	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}

// azureSpeechErrorMessages reads the two Azure Speech error shapes the way
// the TS zod schemas check them, each member on its own:
// {"error":{"message": string}} and {"message": string}. A present "" is a
// message; a member of another type fails only its own shape.
func azureSpeechErrorMessages(body []byte) (nested, top *string) {
	var parsed map[string]interface{}
	if securejson.Unmarshal(body, &parsed) != nil {
		return nil, nil
	}
	if errObj, ok := parsed["error"].(map[string]interface{}); ok {
		if m, ok := errObj["message"].(string); ok {
			nested = &m
		}
	}
	if m, ok := parsed["message"].(string); ok {
		top = &m
	}
	return nested, top
}

// azureSpeechAPIError builds a *providererrors.ProviderError for a non-200
// Azure Speech response, mirroring the TS failedResponseHandler of each
// backend.
//
// Speech synthesis (speechSynthesis, TS azure-speech-speech-model.ts) only
// accepts {"error":{"message"}}; anything else gets a status-specific
// message. Every status, a 502 included, keeps its code and default
// retryability (TS c3b6fef1ff removed the "reset reason: protocol error" 502
// to non-retryable 400 special case of #21944: Azure now answers an unknown
// voice or unsupported style with a 400).
//
// Transcription uses TS createJsonErrorResponseHandler with a union of
// {"error":{"message"}} and {"message"}; an empty or unparseable body gets the
// HTTP status text as its message.
func azureSpeechAPIError(providerName string, statusCode int, headers stdhttp.Header, body []byte, speechSynthesis bool) error {
	return azureSpeechAPIErrorText(providerName, statusCode, stdhttp.StatusText(statusCode), headers, body, speechSynthesis)
}

// azureSpeechAPIErrorText is azureSpeechAPIError with the response's reason
// phrase (TS response.statusText), the transcription fallback message.
func azureSpeechAPIErrorText(providerName string, statusCode int, statusText string, headers stdhttp.Header, body []byte, speechSynthesis bool) error {
	body = []byte(textdecode.UTF8(body)) // TS response.text()
	nested, top := azureSpeechErrorMessages(body)
	var message string
	var data interface{}
	if speechSynthesis {
		switch {
		case nested != nil:
			message = *nested
		case statusCode == stdhttp.StatusBadRequest:
			message = "Azure Speech request failed with status 400. Check the voice name, style, and output format."
		default:
			message = "Azure Speech request failed with status " + strconv.Itoa(statusCode) + "."
		}
	} else {
		switch {
		// TS APICallError.data: the matching union member's output.
		case nested != nil:
			message = *nested
			data = map[string]interface{}{"error": map[string]interface{}{"message": message}}
		case top != nil:
			message = *top
			data = map[string]interface{}{"message": message}
		default:
			message = statusText
		}
	}
	return &providererrors.ProviderError{
		Provider:        providerName,
		StatusCode:      statusCode,
		Message:         message,
		ResponseHeaders: providerutils.ExtractHeaders(headers),
		ResponseBody:    string(body),
		Data:            data,
	}
}
