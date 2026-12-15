package google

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
	return SpeechInput{}
}
