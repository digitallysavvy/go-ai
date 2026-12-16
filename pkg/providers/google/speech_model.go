package google

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

const (
	defaultGeminiTTSVoice      = "Kore"
	defaultGeminiTTSSampleRate = 24000
)

// SpeechModelConfig contains provider-specific settings for Gemini TTS.
type SpeechModelConfig struct {
	ProviderName        string
	MetadataKey         string
	ProviderOptionsKeys []string
	// OptionCycleKeys are further providerOptions keys that fail a call when
	// their value holds a reference cycle (the keys are not otherwise read).
	OptionCycleKeys []string
	GeneratePath    func(modelID string) string
	Client          *internalhttp.Client

	// Kind is an optional discriminator embedded in the serialized model's
	// Config["kind"] field, distinguishing this Gemini TTS model from a
	// sibling model type that shares the same Provider() tag. Google Vertex
	// tags both Chirp 3: HD voices (googlevertex.CloudTTSSpeechModel) and
	// Gemini TTS (this shared type) "google.vertex.speech" -- unlike TS,
	// where Vertex builds Gemini TTS by importing @ai-sdk/google's
	// GoogleSpeechModel class directly (so both classes still carry
	// distinct constructors that a workflow runtime -- external to this
	// SDK -- could distinguish at the object level). Go's registry
	// dispatches purely on the Provider() string, so the "kind" field lets
	// the Vertex deserializer rebuild the right Go type. Left empty for
	// Google's own "google.speech" tag, which is unambiguous (Google has
	// no Chirp speech model).
	Kind string

	// SerializableConfig returns a JSON-friendly copy of the constructing
	// provider's Config struct (credentials such as APIKey/AccessToken
	// stripped, matching provider.SerializableConfig everywhere else in
	// this SDK), used for workflow serialization. Set by the constructing
	// provider (NewSpeechModel here, or googlevertex.Provider.SpeechModel);
	// nil when a SpeechModel is built directly via
	// NewSpeechModelWithConfig without a provider back-reference, in which
	// case Serialize() returns a config containing only "kind" (if set).
	SerializableConfig func() map[string]interface{}
}

// SpeechModel implements Gemini text-to-speech for Google and Vertex.
type SpeechModel struct {
	modelID string
	cfg     SpeechModelConfig
}

// NewSpeechModel creates a Google Generative AI Gemini TTS model.
func NewSpeechModel(p *Provider, modelID string) *SpeechModel {
	return NewSpeechModelWithConfig(modelID, SpeechModelConfig{
		ProviderName:        p.Name() + ".speech",
		MetadataKey:         "google",
		ProviderOptionsKeys: []string{"google"},
		GeneratePath: func(id string) string {
			return fmt.Sprintf("/models/%s:generateContent", id)
		},
		Client: p.client,
		SerializableConfig: func() map[string]interface{} {
			return provider.SerializableConfig(p.config)
		},
	})
}

// NewSpeechModelWithConfig creates a Gemini TTS model with provider-specific
// routing/auth configuration.
func NewSpeechModelWithConfig(modelID string, cfg SpeechModelConfig) *SpeechModel {
	return &SpeechModel{modelID: modelID, cfg: cfg}
}

func (m *SpeechModel) SpecificationVersion() string { return "v4" }
func (m *SpeechModel) Provider() string             { return m.cfg.ProviderName }
func (m *SpeechModel) ModelID() string              { return m.modelID }

// DoGenerate synthesizes speech using Gemini :generateContent with AUDIO output.
func (m *SpeechModel) DoGenerate(ctx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	if opts != nil {
		for _, keys := range [][]string{m.cfg.ProviderOptionsKeys, m.cfg.OptionCycleKeys} {
			for _, key := range keys {
				if err := providerutils.CheckOptionCycle(key, opts.ProviderOptions[key]); err != nil {
					return nil, err
				}
			}
		}
	}
	if opts == nil {
		opts = &provider.SpeechGenerateOptions{}
	}
	requestBody, outputFormat, usesStructured, warnings, err := m.buildRequestBody(opts)
	if err != nil {
		return nil, err
	}
	currentDate := time.Now()

	var response googleSpeechResponse
	httpResp, err := m.cfg.Client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: providerutils.NodeResponseValidator(m.Provider(), zGoogleSpeech),
		Method:           http.MethodPost,
		Path:             m.cfg.GeneratePath(m.modelID),
		Body:             requestBody,
		Headers:          opts.Headers,
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	base64Audio, mimeType, hasMimeType := firstGoogleSpeechAudioPresence(response)
	pcm := []byte{}
	if base64Audio != "" {
		pcm, err = fileutil.ConvertBase64ToBytes(base64Audio)
		if err != nil {
			return nil, fmt.Errorf("failed to decode Gemini TTS audio: %w", err)
		}
	}
	// TS parseSampleRate(mimeType) ?? DEFAULT_SAMPLE_RATE: a parsed rate=0
	// is kept.
	sampleRate, hasRate := parseGeminiSampleRateOK(mimeType)
	if !hasRate {
		sampleRate = defaultGeminiTTSSampleRate
	}
	// Older models return raw PCM, which needs a container for the default WAV
	// output. Gemini 3.8 returns WAV itself; another header would corrupt it.
	// TS `mimeType == null`: a present empty mimeType is not absent.
	isPCM := geminiPCMMimeRE.MatchString(mimeType) || (!hasMimeType && !usesStructured)
	audio := pcm
	if outputFormat == "AUDIO_WAV" && isPCM && len(pcm) > 0 {
		audio = addGeminiWAVHeader(pcm, sampleRate)
	}
	if outputFormat == "AUDIO_L16" && len(pcm) > 0 && !usesStructured {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "outputFormat",
			Details: fmt.Sprintf("Returning raw PCM audio (signed 16-bit little-endian, mono, %d Hz). These bytes have no container header and are not directly playable; see providerMetadata.%s for the sample rate and mime type.", sampleRate, m.cfg.MetadataKey),
		})
	}

	// TS request.body is JSON.stringify(requestBody): literal key order,
	// HTML characters left unescaped.
	requestBytes, err := jsonstr.Marshal(googleSpeechOrderedBody(requestBody))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal Gemini TTS request metadata: %w", err)
	}
	responseBody, err := parseGoogleSpeechRawBody(httpResp.Body)
	if err != nil {
		return nil, err
	}

	return &types.SpeechResult{
		Audio:    audio,
		Warnings: warnings,
		Usage:    response.UsageMetadata,
		ProviderMetadata: map[string]interface{}{
			m.cfg.MetadataKey: map[string]interface{}{
				"sampleRate": sampleRate,
				"mimeType":   googleSpeechMimeType(mimeType, hasMimeType),
			},
		},
		Request: &types.StepRequest{
			Body: string(requestBytes),
		},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   providerutils.ExtractHeaders(httpResp.Headers),
			Body:      responseBody,
		},
	}, nil
}

func parseGoogleSpeechRawBody(body []byte) (interface{}, error) {
	var raw interface{}
	if err := jsonexact.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse Gemini TTS response metadata: %w", err)
	}
	return raw, nil
}

func (m *SpeechModel) handleError(err error) error {
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure is an APICallError as is
	}
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	var loadKeyErr *providererrors.LoadAPIKeyError
	if errwalk.AsTarget(err, &loadKeyErr) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		return gemini.GoogleHTTPError(m.Provider(), statusErr.StatusCode, statusErr.Headers, statusErr.Body, err)
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

var geminiPCMMimeRE = regexp.MustCompile(`(?i)^audio/(?:l16|pcm)(?:;|$)`)

// buildRequestBody ports TS GoogleSpeechModel.getArgs: structured speech
// (turns, speechMetadata, response formats) for Gemini 3.8 and later, prompt
// based directions for the 2.5 / 3.1 families. It returns the request body,
// the API output format enum (AUDIO_WAV, AUDIO_L16, ...), whether the model
// uses structured speech, and any warnings.
func (m *SpeechModel) buildRequestBody(opts *provider.SpeechGenerateOptions) (map[string]interface{}, string, bool, []types.Warning, error) {
	warnings := []types.Warning{}
	googleOpts, err := m.extractProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, "", false, nil, err
	}

	voice := opts.Voice
	if voice == "" {
		voice = defaultGeminiTTSVoice
	}
	// Older Gemini families require prompt-based directions. Newer and custom
	// model IDs default to structured speech.
	usesStructured := !strings.HasPrefix(m.modelID, "gemini-2.5-") && !strings.HasPrefix(m.modelID, "gemini-3.1-")

	if strings.HasPrefix(voice, "voice_") || strings.HasPrefix(voice, "voicekey_") {
		return nil, "", false, nil, providererrors.NewArgumentError("voice", "Custom voices are not supported. Use a prebuilt voice instead.", nil)
	}

	// TS 3c6fb4322c: the speech language is forwarded as
	// speechConfig.languageCode ("auto" leaves it unset), after the voice
	// configuration.
	var speechConfig map[string]interface{}
	languageCode := opts.Language
	if languageCode == "auto" {
		languageCode = ""
	}
	if googleOpts.MultiSpeakerVoiceConfig != nil {
		speechConfig = map[string]interface{}{"multiSpeakerVoiceConfig": googleOpts.MultiSpeakerVoiceConfig}
	} else {
		speechConfig = map[string]interface{}{
			"voiceConfig": map[string]interface{}{
				"prebuiltVoiceConfig": map[string]interface{}{"voiceName": voice},
			},
		}
	}
	if languageCode != "" {
		speechConfig["languageCode"] = languageCode
	}

	promptText := opts.Text
	if opts.Instructions != "" && !usesStructured {
		if googleOpts.MultiSpeakerVoiceConfig != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "instructions",
				Details: "Google Gemini TTS ignores `instructions` when `multiSpeakerVoiceConfig` is set, because prepending them would break multi-speaker transcript parsing.",
			})
		} else {
			promptText = opts.Instructions + ": " + opts.Text
		}
	}

	parts := []interface{}{map[string]interface{}{"text": promptText}}
	if usesStructured {
		if len(googleOpts.Turns) > 0 && googleOpts.SpeechMetadata != nil {
			return nil, "", false, nil, providererrors.NewArgumentError("providerOptions", "Set speechMetadata on each turn when using turns.", nil)
		}
		if len(googleOpts.Turns) > 0 && opts.Text != "" {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "text",
				Details: "Google TTS turns replace the top-level text.",
			})
		}
		turns := googleOpts.Turns
		if len(turns) == 0 {
			turns = []GoogleSpeechTurn{{Text: opts.Text, SpeechMetadata: googleOpts.SpeechMetadata}}
		}
		parts = parts[:0]
		for _, turn := range turns {
			var style *string
			speaker := ""
			if turn.SpeechMetadata != nil {
				style = turn.SpeechMetadata.Style
				speaker = turn.SpeechMetadata.Speaker
			}
			if style == nil && opts.Instructions != "" {
				instructions := opts.Instructions
				style = &instructions
			}
			if googleOpts.MultiSpeakerVoiceConfig != nil && !googleSpeechHasSpeaker(googleOpts.MultiSpeakerVoiceConfig, speaker) {
				return nil, "", false, nil, providererrors.NewArgumentError("speechMetadata.speaker", "Every multi-speaker turn must specify a speechMetadata.speaker matching a configured speaker.", nil)
			}
			part := map[string]interface{}{"text": turn.Text}
			if style != nil || speaker != "" {
				meta := map[string]interface{}{}
				if style != nil {
					meta["style"] = *style
				}
				if speaker != "" {
					meta["speaker"] = speaker
				}
				part["speechMetadata"] = meta
			}
			parts = append(parts, part)
		}
	} else if len(googleOpts.Turns) > 0 || googleOpts.SpeechMetadata != nil {
		return nil, "", false, nil, providererrors.NewArgumentError("providerOptions", "Structured speech metadata and turns require Gemini 3.8 TTS.", nil)
	}

	transcript := opts.Text
	if len(googleOpts.Turns) > 0 {
		var sb strings.Builder
		for _, turn := range googleOpts.Turns {
			sb.WriteString(turn.Text)
		}
		transcript = sb.String()
	}
	if transcript == "" {
		return nil, "", false, nil, providererrors.NewArgumentError("text", "Speech input must contain a non-empty transcript.", nil)
	}

	if opts.Speed != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "speed",
			Details: "Google Gemini TTS models do not support the `speed` option. It was ignored.",
		})
	}

	formats := map[string]string{"wav": "AUDIO_WAV", "pcm": "AUDIO_L16"}
	if usesStructured {
		formats = map[string]string{
			"wav": "AUDIO_WAV", "audio/wav": "AUDIO_WAV",
			"pcm": "AUDIO_L16", "audio/l16": "AUDIO_L16",
			"mulaw": "AUDIO_MULAW", "audio/mulaw": "AUDIO_MULAW",
			"alaw": "AUDIO_ALAW", "audio/alaw": "AUDIO_ALAW",
		}
	}
	resolved := "wav"
	if _, ok := formats[opts.OutputFormat]; ok && opts.OutputFormat != "" {
		resolved = opts.OutputFormat
	} else if opts.OutputFormat != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "outputFormat",
			Details: fmt.Sprintf("Unsupported output format: %s. Using wav instead.", opts.OutputFormat),
		})
	}

	generationConfig := map[string]interface{}{
		"responseModalities": []string{"AUDIO"},
		"speechConfig":       speechConfig,
	}
	if usesStructured && opts.OutputFormat != "" {
		generationConfig["responseFormat"] = map[string]interface{}{
			"audio": map[string]interface{}{"mimeType": formats[resolved]},
		}
	}

	return map[string]interface{}{
		"contents": []interface{}{
			map[string]interface{}{"role": "user", "parts": parts},
		},
		"generationConfig": generationConfig,
	}, formats[resolved], usesStructured, warnings, nil
}

// googleSpeechOrderedBody gives request.body the key order of the TS
// requestBody literal ({contents: [{role, parts: [{text, speechMetadata:
// {style, speaker}}]}], generationConfig: {responseModalities, speechConfig:
// {multiSpeakerVoiceConfig | voiceConfig, languageCode}, responseFormat}}),
// which JSON.stringify keeps and a Go map sorts.
func googleSpeechOrderedBody(body map[string]interface{}) interface{} {
	ordered := func(m map[string]interface{}, keys ...string) interface{} {
		if m == nil {
			return nil
		}
		return providerutils.OrderedMap{Keys: keys, Vals: m}
	}
	contents, _ := body["contents"].([]interface{})
	orderedContents := make([]interface{}, len(contents))
	for i, c := range contents {
		content, _ := c.(map[string]interface{})
		parts, _ := content["parts"].([]interface{})
		orderedParts := make([]interface{}, len(parts))
		for j, raw := range parts {
			part, _ := raw.(map[string]interface{})
			vals := map[string]interface{}{"text": part["text"]}
			if meta, ok := part["speechMetadata"].(map[string]interface{}); ok {
				vals["speechMetadata"] = ordered(meta, "style", "speaker")
			}
			orderedParts[j] = ordered(vals, "text", "speechMetadata")
		}
		orderedContents[i] = ordered(map[string]interface{}{"role": content["role"], "parts": orderedParts}, "role", "parts")
	}
	generationConfig, _ := body["generationConfig"].(map[string]interface{})
	if sc, ok := generationConfig["speechConfig"].(map[string]interface{}); ok {
		gc := make(map[string]interface{}, len(generationConfig))
		for k, v := range generationConfig {
			gc[k] = v
		}
		gc["speechConfig"] = ordered(sc, "multiSpeakerVoiceConfig", "voiceConfig", "languageCode")
		generationConfig = gc
	}
	return ordered(map[string]interface{}{
		"contents":         orderedContents,
		"generationConfig": ordered(generationConfig, "responseModalities", "speechConfig", "responseFormat"),
	}, "contents", "generationConfig")
}

// googleSpeechHasSpeaker reports whether speaker names one of the configured
// multi-speaker voices.
func googleSpeechHasSpeaker(config map[string]interface{}, speaker string) bool {
	speakers, _ := config["speakerVoiceConfigs"].([]interface{})
	for _, raw := range speakers {
		if c, ok := raw.(map[string]interface{}); ok && c["speaker"] == speaker && speaker != "" {
			return true
		}
	}
	return false
}

func (m *SpeechModel) extractProviderOptions(providerOptions map[string]interface{}) (GoogleSpeechModelOptions, error) {
	if providerOptions == nil {
		return GoogleSpeechModelOptions{}, nil
	}
	for _, key := range m.cfg.ProviderOptionsKeys {
		raw, ok := providerOptions[key]
		if !ok || isNilOption(raw) {
			continue
		}
		opts, err := parseGoogleSpeechOptions(raw)
		if err != nil {
			return GoogleSpeechModelOptions{}, providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid %s provider options", key), err)
		}
		return opts, nil
	}
	return GoogleSpeechModelOptions{}, nil
}

func parseGoogleSpeechOptions(raw interface{}) (GoogleSpeechModelOptions, error) {
	// Typed-option ruling: anything but the typed options struct is read in
	// its JSON form (map[string]string, []map[string]string, int64, ...).
	switch raw.(type) {
	case GoogleSpeechModelOptions, *GoogleSpeechModelOptions:
	default:
		raw = providerutils.NormalizeOptionsJSON(map[string]interface{}{"v": raw})["v"]
	}
	switch v := raw.(type) {
	case GoogleSpeechModelOptions:
		return validateGoogleSpeechModelOptions(v)
	case *GoogleSpeechModelOptions:
		if v == nil {
			return GoogleSpeechModelOptions{}, nil
		}
		return validateGoogleSpeechModelOptions(*v)
	case map[string]interface{}:
		out := GoogleSpeechModelOptions{}
		// zod .optional() accepts an absent key and rejects null (TS
		// googleSpeechProviderOptionsSchema): a null member is not "absent"
		if rawMeta, ok := v["speechMetadata"]; ok {
			if rawMeta == nil {
				return GoogleSpeechModelOptions{}, fmt.Errorf("invalid google speech speechMetadata: expected object, received null")
			}
			meta, err := parseGoogleSpeechMetadata(rawMeta)
			if err != nil {
				return GoogleSpeechModelOptions{}, err
			}
			out.SpeechMetadata = meta
		}
		if rawTurns, ok := v["turns"]; ok {
			if rawTurns == nil {
				return GoogleSpeechModelOptions{}, fmt.Errorf("invalid google speech turns: expected array, received null")
			}
			turns, err := parseGoogleSpeechTurns(rawTurns)
			if err != nil {
				return GoogleSpeechModelOptions{}, err
			}
			out.Turns = turns
		}
		if rawConfig, ok := v["multiSpeakerVoiceConfig"]; ok {
			m, ok := rawConfig.(map[string]interface{})
			if !ok {
				return GoogleSpeechModelOptions{}, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig: expected object")
			}
			normalized, err := normalizeGoogleMultiSpeakerVoiceConfig(m)
			if err != nil {
				return GoogleSpeechModelOptions{}, err
			}
			out.MultiSpeakerVoiceConfig = normalized
		}
		return out, nil
	default:
		return GoogleSpeechModelOptions{}, fmt.Errorf("invalid google speech provider options: expected object")
	}
}

func parseGoogleSpeechMetadata(raw interface{}) (*GoogleSpeechMetadata, error) {
	switch v := raw.(type) {
	case GoogleSpeechMetadata:
		return validateGoogleSpeechMetadata(v)
	case *GoogleSpeechMetadata:
		if v == nil {
			return nil, nil
		}
		return validateGoogleSpeechMetadata(*v)
	case map[string]interface{}:
		out := GoogleSpeechMetadata{}
		if sp, ok := v["speaker"]; ok {
			s, ok := sp.(string)
			if !ok {
				return nil, fmt.Errorf("invalid google speech speechMetadata.speaker: expected string")
			}
			out.Speaker = s
			if s == "" {
				return nil, fmt.Errorf("invalid google speech speechMetadata.speaker: expected a non-empty string")
			}
		}
		if st, ok := v["style"]; ok {
			s, ok := st.(string)
			if !ok {
				return nil, fmt.Errorf("invalid google speech speechMetadata.style: expected string")
			}
			out.Style = &s
		}
		return &out, nil
	default:
		return nil, fmt.Errorf("invalid google speech speechMetadata: expected object")
	}
}

func validateGoogleSpeechMetadata(m GoogleSpeechMetadata) (*GoogleSpeechMetadata, error) {
	return &m, nil
}

func parseGoogleSpeechTurns(raw interface{}) ([]GoogleSpeechTurn, error) {
	var list []interface{}
	switch v := raw.(type) {
	case []GoogleSpeechTurn:
		if len(v) == 0 {
			return nil, fmt.Errorf("invalid google speech turns: expected at least one turn")
		}
		return v, nil
	case []interface{}:
		list = v
	case []map[string]interface{}:
		for _, t := range v {
			list = append(list, t)
		}
	default:
		return nil, fmt.Errorf("invalid google speech turns: expected array")
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("invalid google speech turns: expected at least one turn")
	}
	turns := make([]GoogleSpeechTurn, 0, len(list))
	for i, item := range list {
		switch t := item.(type) {
		case GoogleSpeechTurn:
			turns = append(turns, t)
		case map[string]interface{}:
			text, ok := t["text"].(string)
			if !ok {
				return nil, fmt.Errorf("invalid google speech turns[%d].text: expected string", i)
			}
			turn := GoogleSpeechTurn{Text: text}
			if rawMeta, ok := t["speechMetadata"]; ok {
				if rawMeta == nil {
					return nil, fmt.Errorf("invalid google speech turns[%d].speechMetadata: expected object, received null", i)
				}
				meta, err := parseGoogleSpeechMetadata(rawMeta)
				if err != nil {
					return nil, err
				}
				turn.SpeechMetadata = meta
			}
			turns = append(turns, turn)
		default:
			return nil, fmt.Errorf("invalid google speech turns[%d]: expected object", i)
		}
	}
	return turns, nil
}

func validateGoogleSpeechModelOptions(opts GoogleSpeechModelOptions) (GoogleSpeechModelOptions, error) {
	if len(opts.Turns) == 0 {
		opts.Turns = nil
	}
	if opts.MultiSpeakerVoiceConfig != nil {
		normalized, err := normalizeGoogleMultiSpeakerVoiceConfig(opts.MultiSpeakerVoiceConfig)
		if err != nil {
			return opts, err
		}
		opts.MultiSpeakerVoiceConfig = normalized
	}
	return opts, nil
}

func normalizeGoogleMultiSpeakerVoiceConfig(config map[string]interface{}) (map[string]interface{}, error) {
	// A typed struct field may hold Go-typed nested literals
	// ([]map[string]interface{} speakers); read it in its JSON form.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(config)
	if optsErr1 != nil {
		return nil, optsErr1
	}
	config = optsChecked1
	rawSpeakers, ok := config["speakerVoiceConfigs"]
	if !ok {
		return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig: missing speakerVoiceConfigs")
	}
	var speakers []map[string]interface{}
	switch v := rawSpeakers.(type) {
	case []interface{}:
		speakers = make([]map[string]interface{}, len(v))
		for i, raw := range v {
			speakerConfig, ok := raw.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d]: expected object", i)
			}
			speakers[i] = speakerConfig
		}
	case []map[string]interface{}:
		speakers = v
	default:
		return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs: expected array")
	}
	normalizedSpeakers := make([]interface{}, 0, len(speakers))
	for i, speakerConfig := range speakers {
		speaker, ok := speakerConfig["speaker"].(string)
		if !ok {
			return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d].speaker: expected string", i)
		}
		voiceConfig, ok := speakerConfig["voiceConfig"].(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d].voiceConfig: expected object", i)
		}
		if v, present := voiceConfig["voice"]; present && v != nil {
			return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d].voiceConfig.voice: not supported; use prebuiltVoiceConfig", i)
		}
		prebuilt, ok := voiceConfig["prebuiltVoiceConfig"].(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d].voiceConfig.prebuiltVoiceConfig: expected object", i)
		}
		voiceName, ok := prebuilt["voiceName"].(string)
		if !ok {
			return nil, fmt.Errorf("invalid google speech multiSpeakerVoiceConfig.speakerVoiceConfigs[%d].voiceConfig.prebuiltVoiceConfig.voiceName: expected string", i)
		}
		normalizedSpeakers = append(normalizedSpeakers, map[string]interface{}{
			"speaker": speaker,
			"voiceConfig": map[string]interface{}{
				"prebuiltVoiceConfig": map[string]interface{}{
					"voiceName": voiceName,
				},
			},
		})
	}
	return map[string]interface{}{"speakerVoiceConfigs": normalizedSpeakers}, nil
}

type googleSpeechResponse struct {
	Candidates []struct {
		Content *struct {
			Parts []struct {
				InlineData *struct {
					MimeType *string `json:"mimeType"`
					Data     string  `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata map[string]interface{} `json:"usageMetadata,omitempty"`
}

// firstGoogleSpeechAudioPresence is firstGoogleSpeechAudio plus whether the
// part carried a non-null mimeType (TS `inlineData.mimeType ?? undefined`).
func firstGoogleSpeechAudioPresence(response googleSpeechResponse) (string, string, bool) {
	for _, candidate := range response.Candidates {
		if candidate.Content == nil {
			continue
		}
		for _, part := range candidate.Content.Parts {
			if part.InlineData != nil && part.InlineData.Data != "" {
				if part.InlineData.MimeType == nil {
					return part.InlineData.Data, "", false
				}
				return part.InlineData.Data, *part.InlineData.MimeType, true
			}
		}
	}
	return "", "", false
}

// googleSpeechMimeType is TS `mimeType ?? null`.
func googleSpeechMimeType(mimeType string, present bool) interface{} {
	if !present {
		return nil
	}
	return mimeType
}

var geminiRateRE = regexp.MustCompile(`rate=(\d+)`)

func parseGeminiSampleRate(mimeType string) int {
	rate, _ := parseGeminiSampleRateOK(mimeType)
	return rate
}

// parseGeminiSampleRateOK is TS parseSampleRate: the rate=<digits> value and
// whether one was parsed.
func parseGeminiSampleRateOK(mimeType string) (int, bool) {
	match := geminiRateRE.FindStringSubmatch(mimeType)
	if len(match) != 2 {
		return 0, false
	}
	// strconv.Atoi clamps to math.MaxInt64/MinInt64 (with a non-nil, here
	// ignored, error) rather than returning 0 when match[1] overflows an
	// int, so an out-of-range value must be rejected explicitly instead of
	// being treated as a real sample rate.
	rate, err := strconv.Atoi(match[1])
	if err != nil || rate < 0 || int64(rate) > math.MaxUint32 {
		return 0, false
	}
	return rate, true
}

func addGeminiWAVHeader(pcm []byte, sampleRate int) []byte {
	const (
		numChannels   = 1
		bitsPerSample = 16
		headerSize    = 44
	)
	// sampleRate is parsed from the API-provided mimeType (see
	// parseGeminiSampleRate) via strconv.Atoi, which is architecture-sized
	// and can exceed uint32's range (or, on a parse overflow, be clamped to
	// math.MaxInt64). Guard the narrowing conversion below explicitly so an
	// out-of-range value can't silently truncate into a bogus WAV header
	// field instead of being treated as "unknown".
	if sampleRate < 0 || int64(sampleRate) > math.MaxUint32 {
		sampleRate = 0
	}
	blockAlign := numChannels * bitsPerSample / 8
	byteRate := sampleRate * blockAlign
	dataSize := len(pcm)
	out := make([]byte, headerSize+dataSize)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+dataSize))
	copy(out[8:], "WAVE")
	copy(out[12:], "fmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], numChannels)
	binary.LittleEndian.PutUint32(out[24:], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:], uint32(byteRate))
	binary.LittleEndian.PutUint16(out[32:], uint16(blockAlign))
	binary.LittleEndian.PutUint16(out[34:], bitsPerSample)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(dataSize))
	copy(out[headerSize:], pcm)
	return out
}
