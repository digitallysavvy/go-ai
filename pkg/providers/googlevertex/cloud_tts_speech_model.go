package googlevertex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const (
	// defaultChirp3HDVoice/defaultChirp3HDLanguage mirror TS DEFAULT_VOICE /
	// DEFAULT_LANGUAGE.
	defaultChirp3HDVoice    = "Kore"
	defaultChirp3HDLanguage = "en-US"

	// chirp3HDVoiceInfix: Chirp 3: HD voice names are
	// "<locale>-Chirp3-HD-<voice>", e.g. "en-US-Chirp3-HD-Kore".
	// https://cloud.google.com/text-to-speech/docs/chirp3-hd
	chirp3HDVoiceInfix = "Chirp3-HD"
)

// CloudTTSSpeechModel implements Chirp 3: HD voices on the Google Cloud
// Text-to-Speech API (TS GoogleVertexCloudTTSSpeechModel). Unlike the Gemini
// TTS models (served through Vertex's generateContent endpoint), Chirp 3: HD
// voices are served by the dedicated Cloud Text-to-Speech text:synthesize
// endpoint, reusing the provider's Google Cloud (OAuth) credentials.
type CloudTTSSpeechModel struct {
	prov    *Provider
	modelID string
}

// NewCloudTTSSpeechModel creates a Chirp 3: HD speech model.
func NewCloudTTSSpeechModel(p *Provider, modelID string) *CloudTTSSpeechModel {
	return &CloudTTSSpeechModel{prov: p, modelID: modelID}
}

func (m *CloudTTSSpeechModel) SpecificationVersion() string { return "v4" }
func (m *CloudTTSSpeechModel) Provider() string             { return "google.vertex.speech" }
func (m *CloudTTSSpeechModel) ModelID() string              { return m.modelID }

// chirp3HDVoiceName composes the languageCode/name pair Cloud TTS expects,
// mirroring TS's inline composition logic exactly: a fully-qualified Chirp
// 3: HD voice name is passed through verbatim (with its locale prefix, if
// any, as the language code); otherwise the name is composed from the
// language (BCP-47 locale) and the plain voice name.
func chirp3HDVoiceName(voice, language string) (voiceName, languageCode string) {
	if strings.Contains(voice, chirp3HDVoiceInfix) {
		voiceName = voice
		// The locale prefix may be missing (e.g. "Chirp3-HD-Kore"), in which
		// case the extracted prefix is empty and the default language is used.
		localePrefix := strings.TrimSuffix(strings.SplitN(voice, chirp3HDVoiceInfix, 2)[0], "-")
		switch {
		case language != "":
			languageCode = language
		case localePrefix != "":
			languageCode = localePrefix
		default:
			languageCode = defaultChirp3HDLanguage
		}
		return voiceName, languageCode
	}

	if language != "" {
		languageCode = language
	} else {
		languageCode = defaultChirp3HDLanguage
	}
	voiceName = fmt.Sprintf("%s-%s-%s", languageCode, chirp3HDVoiceInfix, voice)
	return voiceName, languageCode
}

// DoGenerate synthesizes speech via the Cloud Text-to-Speech
// text:synthesize endpoint.
func (m *CloudTTSSpeechModel) DoGenerate(ctx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("googleVertex", opts.ProviderOptions["googleVertex"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("vertex", opts.ProviderOptions["vertex"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("google", opts.ProviderOptions["google"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("googlevertex", opts.ProviderOptions["googlevertex"]); err != nil {
			return nil, err
		}
	}
	currentDate := time.Now()
	var warnings []types.Warning

	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}

	voice := opts.Voice
	if voice == "" {
		voice = defaultChirp3HDVoice
	}
	voiceName, languageCode := chirp3HDVoiceName(voice, opts.Language)

	if opts.Instructions != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "instructions",
			Details: "Google Cloud Text-to-Speech Chirp 3: HD voices do not support the `instructions` option. It was ignored.",
		})
	}
	// LINEAR16 responses are WAV (RIFF) files, so only "wav" is supported.
	if opts.OutputFormat != "" && opts.OutputFormat != "wav" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "outputFormat",
			Details: fmt.Sprintf("Unsupported output format: %s. Using wav instead.", opts.OutputFormat),
		})
	}

	audioConfig := map[string]interface{}{"audioEncoding": "LINEAR16"}
	if opts.Speed != nil {
		audioConfig["speakingRate"] = *opts.Speed
	}
	// TS JSON.stringify(requestBody) keeps the literal's key order
	// (input, voice, audioConfig) in request.body.
	reqBody := providerutils.OrderedMap{
		Keys: []string{"input", "voice", "audioConfig"},
		Vals: map[string]interface{}{
			"input":       map[string]interface{}{"text": opts.Text},
			"voice":       map[string]interface{}{"languageCode": languageCode, "name": voiceName},
			"audioConfig": audioConfig,
		},
	}

	var ttsClient *internalhttp.Client
	if c, err := m.prov.clients(); err != nil {
		return nil, err
	} else {
		ttsClient = c.cloudTTSClient
	}
	if ttsClient == nil {
		return nil, providererrors.NewProviderError("google-vertex", 0, "",
			"google Vertex Chirp speech models require standard Google Cloud credentials (Express Mode API keys are not supported)", nil)
	}

	resp, err := ttsClient.Do(ctx, internalhttp.Request{
		Method:  "POST",
		Headers: opts.Headers,
		Body:    reqBody,
	})
	if err != nil {
		if cause, ok := internalhttp.FetchRejectionCause(err); ok {
			return nil, cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
		}
		if noResp, ok := internalhttp.NoResponseError(err); ok {
			return nil, noResp // TS handleFetchError: an abort or timeout is returned unchanged
		}
		// TS postJsonToApi: the client's error (the "Cannot connect to API"
		// APICallError, or an abort) unchanged, with no prefix.
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, cloudTTSStatusError(resp)
	}

	// TS createJsonResponseHandler(googleVertexCloudTTSResponseSchema).
	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text() before JSON.parse
	if err := vertexValidator(m.Provider(), zVertexCloudTTS)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}
	var parsed struct {
		AudioContent string `json:"audioContent"`
	}
	if err := jsonexact.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, providererrors.NewProviderError("google-vertex", 0, "", "failed to parse response: "+err.Error(), err)
	}

	// Empty audio is returned as-is so the core layer throws
	// NoSpeechGeneratedError.
	audio := []byte{}
	if parsed.AudioContent != "" {
		decoded, err := fileutil.ConvertBase64ToBytes(parsed.AudioContent)
		if err != nil {
			return nil, providererrors.NewProviderError("google-vertex", 0, "", "failed to decode audio: "+err.Error(), err)
		}
		audio = decoded
	}

	// TS JSON.stringify(requestBody): literal key order, HTML characters
	// left unescaped.
	orderedBody, err := providerutils.StringifyOrderedErr(map[string]interface{}{
		"input":       reqBody.Vals["input"],
		"voice":       reqBody.Vals["voice"],
		"audioConfig": reqBody.Vals["audioConfig"],
	}, map[string][]string{
		"":            {"input", "voice", "audioConfig"},
		"voice":       {"languageCode", "name"},
		"audioConfig": {"audioEncoding", "speakingRate"},
	})
	if err != nil {
		return nil, err
	}
	reqBodyJSON := orderedBody

	return &types.SpeechResult{
		Audio:    audio,
		Warnings: warnings,
		ProviderMetadata: map[string]interface{}{
			"google": map[string]interface{}{"mimeType": "audio/wav"},
		},
		Request: &types.StepRequest{Body: reqBodyJSON},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(resp.Headers),
			Body:      json.RawMessage(resp.Body),
		},
	}, nil
}

// cloudTTSError builds a ProviderError from a failed Cloud Text-to-Speech
// response, mirroring TS googleVertexFailedResponseHandler: error.message of a
// Google error body, else the HTTP status text.
func cloudTTSError(statusCode int, body []byte, headers http.Header) error {
	return vertexHTTPError("google-vertex", statusCode, headers, body, nil)
}

// cloudTTSStatusError is cloudTTSError for the failed response, with its
// reason phrase (TS response.statusText) as the off-schema message.
func cloudTTSStatusError(resp *internalhttp.Response) error {
	return vertexHTTPErrorText("google-vertex", resp.StatusCode, resp.HTTPStatusText(), resp.Headers, resp.Body, nil)
}
