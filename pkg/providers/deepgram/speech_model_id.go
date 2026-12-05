package deepgram

import (
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// isFluxSpeechModelID is TS isDeepgramFluxSpeechModelId: Flux TTS voices
// (`flux`, `flux-<voice>-<language>`) are served only by /v2/speak; Aura
// voices only by /v1/speak.
func isFluxSpeechModelID(modelID string) bool {
	return modelID == "flux" || strings.HasPrefix(modelID, "flux-")
}

// isFluxTranscriptionModelID is TS isDeepgramFluxTranscriptionModelId (catalog
// `requestConfig.transcription.flux`): any ID starting "flux". Flux models are
// served only by the turn-based /v2/listen WebSocket.
func isFluxTranscriptionModelID(modelID string) bool {
	return strings.HasPrefix(modelID, "flux")
}

// isSpeechVoiceFamilyID reports a bare family ID (`aura`, `aura-2`, `flux`)
// that composes the upstream model ID from the voice and language call
// options (`<family>-<voice>-<language>`). Full voice IDs pass through.
func isSpeechVoiceFamilyID(modelID string) bool {
	return modelID == "aura" || modelID == "aura-2" || modelID == "flux"
}

// speechPath is the batch speech endpoint of a model ID.
func speechPath(modelID string) string {
	if isFluxSpeechModelID(modelID) {
		return "/v2/speak"
	}
	return "/v1/speak"
}

// composeSpeechModelID is TS composeDeepgramSpeechModelId. A full voice ID
// returns unchanged. A family ID needs a non-blank voice (error text as TS,
// suggesting "haley" for Flux and "thalia" for Aura) and gives
// `<family>-<trimmed voice>-<language>`, "en" when the language is empty or
// "auto" (the latter adds a compatibility warning to warnings).
func composeSpeechModelID(modelID, voice, language string, warnings *[]types.Warning) (string, error) {
	if !isSpeechVoiceFamilyID(modelID) {
		return modelID, nil
	}
	trimmedVoice := providerutils.JSTrim(voice)
	if trimmedVoice == "" {
		example := "thalia"
		if isFluxSpeechModelID(modelID) {
			example = "haley"
		}
		return "", fmt.Errorf("Deepgram speech model \"%s\" requires a `voice` to be set (e.g. voice: '%s').", modelID, example) //nolint:staticcheck // matches TS SDK's exact error text
	}
	if language == "auto" {
		*warnings = append(*warnings, types.Warning{
			Type:    "compatibility",
			Feature: "language",
			Details: `Deepgram TTS models do not support automatic language detection. Language "en" was used instead.`,
		})
	}
	lang := "en"
	if language != "" && language != "auto" {
		lang = language
	}
	return fmt.Sprintf("%s-%s-%s", modelID, trimmedVoice, lang), nil
}

// ignoredVoiceWarning is TS getIgnoredVoiceWarning: a full voice ID embeds
// the voice, so a voice call option cannot compose. The voice is sanitized.
func ignoredVoiceWarning(modelID, upstreamModelID, voice string) *types.Warning {
	if upstreamModelID != modelID || voice == "" || voice == modelID {
		return nil
	}
	return &types.Warning{
		Type:    "unsupported",
		Feature: "voice",
		Details: fmt.Sprintf(`Deepgram TTS models embed the voice in the model ID. The voice parameter "%s" was ignored. Use the model ID to select a voice (e.g., "aura-2-helena-en").`, sanitizeWarningText(voice)),
	}
}

// ignoredLanguageWarning is TS getIgnoredLanguageWarning: a full voice ID is
// already language-specific. The language is sanitized.
func ignoredLanguageWarning(modelID, upstreamModelID, language string) *types.Warning {
	if upstreamModelID != modelID || language == "" {
		return nil
	}
	return &types.Warning{
		Type:    "unsupported",
		Feature: "language",
		Details: fmt.Sprintf(`Deepgram TTS models are language-specific via the model ID. Language parameter "%s" was ignored. Select a model with the appropriate language suffix (e.g., "-en" for English).`, sanitizeWarningText(language)),
	}
}
