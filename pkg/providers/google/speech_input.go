package google

import "strings"

// SpeechInput is what GetSpeechInput reports about a speech request (TS
// getGoogleSpeechInput return value).
type SpeechInput struct {
	// Text is the transcript: the concatenated turn texts when providerOptions
	// carry well-formed google turns, else the text argument.
	Text string
	// UsesCustomVoice reports a custom voice (voice_ or voicekey_ prefix, or an
	// explicit voiceConfig.voice on a multi-speaker entry).
	UsesCustomVoice bool
}

// GetSpeechInput inspects speech input without replacing provider option
// validation (TS getGoogleSpeechInput). It is meant for intermediaries that
// need the transcript or voice kind before invoking a model.
func GetSpeechInput(text, voice string, providerOptions map[string]interface{}) SpeechInput {
	options, _ := providerOptions["google"].(map[string]interface{})

	if turns, ok := options["turns"].([]interface{}); ok && len(turns) > 0 {
		var texts []string
		for _, turn := range turns {
			tm, isMap := turn.(map[string]interface{})
			if !isMap {
				break
			}
			tt, isString := tm["text"].(string)
			if !isString {
				break
			}
			texts = append(texts, tt)
		}
		if len(texts) == len(turns) {
			text = strings.Join(texts, "")
		}
	}

	usesCustomVoice := strings.HasPrefix(voice, "voice_") || strings.HasPrefix(voice, "voicekey_")
	if config, ok := options["multiSpeakerVoiceConfig"].(map[string]interface{}); ok {
		speakers, _ := config["speakerVoiceConfigs"].([]interface{})
		for _, speaker := range speakers {
			sm, isMap := speaker.(map[string]interface{})
			if !isMap {
				continue
			}
			if vc, isMap := sm["voiceConfig"].(map[string]interface{}); isMap {
				if _, has := vc["voice"]; has {
					usesCustomVoice = true
				}
			}
		}
	}
	return SpeechInput{Text: text, UsesCustomVoice: usesCustomVoice}
}
