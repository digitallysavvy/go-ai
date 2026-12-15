package mistral

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"net/http"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// SpeechModel implements the provider.SpeechModel interface for Mistral's
// Voxtral text-to-speech models (POST /v1/audio/speech). Generation is
// non-streaming; both saved voice IDs (Voice) and one-off reference audio
// clips (providerOptions.mistral.refAudio, base64-encoded) are supported,
// mirroring ai/packages/mistral/src/mistral-speech-model.ts.
type SpeechModel struct {
	provider *Provider
	modelID  string
}

// NewSpeechModel creates a new Mistral speech synthesis model.
func NewSpeechModel(provider *Provider, modelID string) *SpeechModel {
	return &SpeechModel{provider: provider, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *SpeechModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *SpeechModel) Provider() string { return "mistral.speech" }

// ModelID returns the model ID.
func (m *SpeechModel) ModelID() string { return m.modelID }

// DoGenerate performs non-streaming speech synthesis.
func (m *SpeechModel) DoGenerate(ctx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	// Typed-option ruling: read Go-typed option literals in their JSON form.
	if opts != nil && opts.ProviderOptions != nil {
		normalized := *opts
		optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
		if optsErr1 != nil {
			return nil, optsErr1
		}
		normalized.ProviderOptions = optsChecked1
		opts = &normalized
	}
	currentDate := time.Now()
	// TS parseProviderOptions(mistralSpeechModelOptions): refAudio is a
	// non-empty string.
	if _, err := providerutils.ParseProviderOptions("mistral", opts.ProviderOptions, mistralSpeechOptionsSchema); err != nil {
		return nil, err
	}
	reqBody, warnings := m.buildRequestBody(opts)

	// TS postToApi content: JSON.stringify(requestBody), the body literal's
	// key order (mistral-speech-model.ts:158).
	orderedBody, err := providerutils.StringifyOrderedErr(reqBody, map[string][]string{"": mistralSpeechBodyKeys})
	if err != nil {
		return nil, err
	}
	resp, err := m.provider.client.Do(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/v1/audio/speech",
		Body:    []byte(orderedBody),
		Headers: opts.Headers,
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
	if err := providerutils.MediaResponseValidator("mistral", providerutils.SchemaMistralSpeech)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}
	var response mistralSpeechResponse
	if err := jsonexact.Unmarshal(resp.Body, &response); err != nil {
		return nil, fmt.Errorf("mistral: failed to decode speech response: %w", err)
	}
	// TS returns audio_data as the base64 string, which generateSpeech
	// decodes with convertBase64ToUint8Array (base64url and unpadded input
	// accepted).
	audio, err := fileutil.ConvertBase64ToBytes(response.AudioData)
	if err != nil {
		return nil, fmt.Errorf("mistral: failed to decode audio_data: %w", err)
	}

	// TS request.body is JSON.stringify(requestBodyValues): the literal's key
	// order, not Go's sorted map order, and HTML characters stay literal.
	redactedBody, err := providerutils.StringifyOrderedErr(redactedSpeechRequestBody(reqBody), map[string][]string{"": mistralSpeechBodyKeys})
	if err != nil {
		return nil, err
	}
	requestBytes := []byte(redactedBody)

	return &types.SpeechResult{
		Audio:    audio,
		Warnings: warnings,
		Request: &types.StepRequest{
			Body: string(requestBytes),
		},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(resp.Headers),
			Body:      providerutils.RawJSONBody(resp.Body),
		},
	}, nil
}

// mistralSpeechOptionsSchema is mistralSpeechModelOptions.
var mistralSpeechOptionsSchema = providerutils.OptionSchema{
	"refAudio": providerutils.OptStringLen(1, -1),
	// expressiveness: 1 to 5. Supported by Voxtral 3.
	"expressiveness": providerutils.OptRange(1, 5),
	// phonemeHints: words mapped to non-empty lists of IPA phonemes.
	// Supported by Voxtral 3.
	"phonemeHints": providerutils.OptRecord(func(key string) error {
		if key == "" {
			return fmt.Errorf("too small: expected string to have >=1 characters")
		}
		return nil
	}, providerutils.OptArray(providerutils.OptStringLen(1, -1), 1, -1)),
}

// mistralSpeechBodyKeys is the key order of the TS requestBody literal.
var mistralSpeechBodyKeys = []string{"model", "input", "voice_id", "ref_audio", "expressiveness", "phoneme_hints", "response_format", "stream"}

// redactedSpeechRequestBody returns a shallow copy of body with ref_audio
// replaced by a redaction marker, matching TS mistral-speech-model.ts's
// separate requestBodyValues (ref_audio: '[redacted]' when present). Voice
// cloning reference audio is arbitrary, potentially large base64 audio data
// that must not appear in exposed request-body telemetry.
func redactedSpeechRequestBody(body map[string]interface{}) map[string]interface{} {
	if _, ok := body["ref_audio"]; !ok {
		return body
	}
	redacted := make(map[string]interface{}, len(body))
	for k, v := range body {
		redacted[k] = v
	}
	redacted["ref_audio"] = "[redacted]"
	return redacted
}

// buildRequestBody builds the /v1/audio/speech request body. Mistral speech
// models do not support instructions/speed/language, so those options
// produce "unsupported" warnings rather than being forwarded (matching TS).
// refAudio, when present via providerOptions.mistral.refAudio, takes
// precedence over Voice for the voice_id field, matching TS exactly.
func (m *SpeechModel) buildRequestBody(opts *provider.SpeechGenerateOptions) (map[string]interface{}, []types.Warning) {
	var warnings []types.Warning

	responseFormat := "mp3"
	if opts.OutputFormat != "" {
		switch opts.OutputFormat {
		case "pcm", "wav", "mp3", "flac", "opus":
			responseFormat = opts.OutputFormat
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
			Details: "Mistral speech models do not support the `instructions` option. Use a reference audio clip to guide delivery.",
		})
	}
	if opts.Speed != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "speed",
			Details: "Mistral speech models do not support the `speed` option. It was ignored.",
		})
	}
	if opts.Language != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "language",
			Details: "Mistral speech models do not support the `language` option. Language is inferred from the input text and voice.",
		})
	}

	refAudio := ""
	var expressiveness interface{}
	var phonemeHints interface{}
	if opts.ProviderOptions != nil {
		if mistralOpts, ok := opts.ProviderOptions["mistral"].(map[string]interface{}); ok {
			if v, ok := mistralOpts["refAudio"].(string); ok {
				refAudio = v
			}
			expressiveness = mistralOpts["expressiveness"]
			phonemeHints = mistralOpts["phonemeHints"]
		}
	}

	body := map[string]interface{}{
		"model":           m.modelID,
		"input":           opts.Text,
		"response_format": responseFormat,
		"stream":          false,
	}
	if refAudio != "" {
		body["ref_audio"] = refAudio
	} else if opts.Voice != "" {
		body["voice_id"] = opts.Voice
	}
	if expressiveness != nil {
		body["expressiveness"] = expressiveness
	}
	if phonemeHints != nil {
		body["phoneme_hints"] = phonemeHints
	}

	return body, warnings
}

type mistralSpeechResponse struct {
	AudioData string `json:"audio_data"`
}
