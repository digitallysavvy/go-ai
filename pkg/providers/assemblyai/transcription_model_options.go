package assemblyai

// TranscriptionModelOptions contains AssemblyAI-specific transcription
// options, mirroring the TypeScript SDK's assemblyaiTranscriptionModelOptionsSchema.
// See https://www.assemblyai.com/docs/api-reference/transcripts/submit
type TranscriptionModelOptions struct {
	// AudioEndAt is the end time of the audio in milliseconds.
	AudioEndAt *int `json:"audioEndAt,omitempty"`

	// AudioStartFrom is the start time of the audio in milliseconds.
	AudioStartFrom *int `json:"audioStartFrom,omitempty"`

	// AutoChapters enables automatic chapter generation.
	AutoChapters *bool `json:"autoChapters,omitempty"`

	// AutoHighlights enables automatic key-phrase generation.
	AutoHighlights *bool `json:"autoHighlights,omitempty"`

	// BoostParam is the boost level for wordBoost. Deprecated.
	BoostParam string `json:"boostParam,omitempty"`

	// ContentSafety enables content safety filtering.
	ContentSafety *bool `json:"contentSafety,omitempty"`

	// ContentSafetyConfidence is the confidence threshold (25-100).
	ContentSafetyConfidence *int `json:"contentSafetyConfidence,omitempty"`

	// CustomSpelling customizes how words are spelled and formatted.
	CustomSpelling []CustomSpelling `json:"customSpelling,omitempty"`

	// Disfluencies transcribes filler words like "umm".
	Disfluencies *bool `json:"disfluencies,omitempty"`

	// Domain enables a domain-specific model, e.g. "medical-v1".
	Domain string `json:"domain,omitempty"`

	// EntityDetection enables entity detection.
	EntityDetection *bool `json:"entityDetection,omitempty"`

	// FilterProfanity filters profanity from the transcribed text.
	FilterProfanity *bool `json:"filterProfanity,omitempty"`

	// FormatText enables text formatting.
	FormatText *bool `json:"formatText,omitempty"`

	// IabCategories enables topic detection.
	IabCategories *bool `json:"iabCategories,omitempty"`

	// KeytermsPrompt boosts recognition for domain-specific keyterms.
	KeytermsPrompt []string `json:"keytermsPrompt,omitempty"`

	// LanguageCode is the language of the audio file.
	LanguageCode string `json:"languageCode,omitempty"`

	// LanguageConfidenceThreshold is the confidence threshold for detected language.
	LanguageConfidenceThreshold *float64 `json:"languageConfidenceThreshold,omitempty"`

	// LanguageDetection enables automatic language detection.
	LanguageDetection *bool `json:"languageDetection,omitempty"`

	// LanguageDetectionOptions configures automatic language detection.
	LanguageDetectionOptions *LanguageDetectionOptions `json:"languageDetectionOptions,omitempty"`

	// Multichannel processes audio as multichannel.
	Multichannel *bool `json:"multichannel,omitempty"`

	// Prompt provides natural-language context to steer the model.
	Prompt string `json:"prompt,omitempty"`

	// Punctuate adds punctuation to the transcription.
	Punctuate *bool `json:"punctuate,omitempty"`

	// RedactPii redacts personally identifiable information.
	RedactPii *bool `json:"redactPii,omitempty"`

	// RedactPiiAudio generates a PII-redacted copy of the audio.
	RedactPiiAudio *bool `json:"redactPiiAudio,omitempty"`

	// RedactPiiAudioOptions configures PII-redacted audio files.
	RedactPiiAudioOptions *RedactPiiAudioOptions `json:"redactPiiAudioOptions,omitempty"`

	// RedactPiiAudioQuality is the audio format for PII-redacted audio.
	RedactPiiAudioQuality string `json:"redactPiiAudioQuality,omitempty"`

	// RedactPiiPolicies lists PII types to redact.
	RedactPiiPolicies []string `json:"redactPiiPolicies,omitempty"`

	// RedactPiiReturnUnredacted returns the original transcript alongside the redacted one.
	RedactPiiReturnUnredacted *bool `json:"redactPiiReturnUnredacted,omitempty"`

	// RedactPiiSub is the substitution method for redacted PII.
	RedactPiiSub string `json:"redactPiiSub,omitempty"`

	// RedactStaticEntities maps user-defined labels to exact terms to redact.
	RedactStaticEntities map[string][]string `json:"redactStaticEntities,omitempty"`

	// RemoveAudioTags removes inline annotations from rich transcripts.
	RemoveAudioTags string `json:"removeAudioTags,omitempty"`

	// SentimentAnalysis enables sentiment analysis.
	SentimentAnalysis *bool `json:"sentimentAnalysis,omitempty"`

	// SpeakerLabels enables speaker diarization.
	SpeakerLabels *bool `json:"speakerLabels,omitempty"`

	// SpeakerOptions configures speaker diarization.
	SpeakerOptions *SpeakerOptions `json:"speakerOptions,omitempty"`

	// SpeakersExpected is the expected number of speakers.
	SpeakersExpected *int `json:"speakersExpected,omitempty"`

	// SpeechThreshold rejects audio with less than this fraction of speech.
	SpeechThreshold *float64 `json:"speechThreshold,omitempty"`

	// Summarization enables transcript summarization.
	Summarization *bool `json:"summarization,omitempty"`

	// SummaryModel is the model used for summarization.
	SummaryModel string `json:"summaryModel,omitempty"`

	// SummaryType is the type of summary to generate.
	SummaryType string `json:"summaryType,omitempty"`

	// Temperature controls sampling randomness (0-1). Universal-3 Pro models.
	Temperature *float64 `json:"temperature,omitempty"`

	// WebhookAuthHeaderName is the header name for webhook auth.
	WebhookAuthHeaderName string `json:"webhookAuthHeaderName,omitempty"`

	// WebhookAuthHeaderValue is the header value for webhook auth.
	WebhookAuthHeaderValue string `json:"webhookAuthHeaderValue,omitempty"`

	// WebhookUrl is the URL to send webhook notifications to.
	WebhookUrl string `json:"webhookUrl,omitempty"` //nolint:revive,stylecheck // matches TS field naming

	// WordBoost lists words to boost recognition for. Deprecated.
	WordBoost []string `json:"wordBoost,omitempty"`

	// Streaming holds the streaming (realtime) session settings. They apply
	// only to the streaming models (ModelAssemblyAISTT37Realtime and the
	// other streaming IDs) through DoStream; the options above apply to
	// pre-recorded transcription only, and a pre-recorded call that sets
	// Streaming warns.
	Streaming *StreamingOptions `json:"streaming,omitempty"`
}

// StreamingOptions are the streaming (realtime) session settings, mirroring
// the `streaming` object of the TypeScript SDK's
// assemblyaiTranscriptionModelOptionsSchema. A nil pointer field is absent;
// the bounds are those of the TS schema and are checked when the options are
// used, exactly as for the map form.
// See https://www.assemblyai.com/docs/streaming/api-spec/streaming-websocket
type StreamingOptions struct {
	// AgentContext is the voice agent's spoken reply, used as context for the
	// next user turn. At most 1750 characters.
	AgentContext *string `json:"agentContext,omitempty"`

	// Domain is the domain-specific model: "medical-v1" or "veterinary-v1".
	Domain *string `json:"domain,omitempty"`

	// FilterProfanity filters profanity from the transcript.
	FilterProfanity *bool `json:"filterProfanity,omitempty"`

	// InactivityTimeout is the number of seconds (5-3600) without audio or
	// messages before AssemblyAI ends the session.
	InactivityTimeout *int `json:"inactivityTimeout,omitempty"`

	// IncludePartialTurns emits partial transcripts while a turn is in
	// progress.
	IncludePartialTurns *bool `json:"includePartialTurns,omitempty"`

	// InterruptionDelay is the number of milliseconds (0-1000) before the
	// first partial is emitted.
	InterruptionDelay *int `json:"interruptionDelay,omitempty"`

	// KeytermsPrompt lists words and phrases to improve recognition for, at
	// most 100. A non-nil empty list is sent as an empty list.
	KeytermsPrompt []string `json:"keytermsPrompt"`

	// LanguageCodes lists the language codes to steer transcription toward,
	// for example ["en", "es"]. A non-nil empty list is sent as an empty list.
	LanguageCodes []string `json:"languageCodes"`

	// LanguageDetection reports the detected language on each turn.
	LanguageDetection *bool `json:"languageDetection,omitempty"`

	// MaxSpeakers is the maximum number of speaker labels (1-10). Requires
	// SpeakerLabels.
	MaxSpeakers *int `json:"maxSpeakers,omitempty"`

	// MaxTurnSilence is the maximum silence in milliseconds (at least 0)
	// before a turn is forced to end.
	MaxTurnSilence *int `json:"maxTurnSilence,omitempty"`

	// MinTurnSilence is the silence in milliseconds (at least 0) before a
	// speculative end-of-turn check.
	MinTurnSilence *int `json:"minTurnSilence,omitempty"`

	// Mode is the latency and accuracy preset: "balanced", "manual",
	// "max_accuracy" or "min_latency". "manual" is supported only by
	// ModelAssemblyAISTT37RealtimeAgent.
	Mode *string `json:"mode,omitempty"`

	// PreviousContextNTurns is the maximum number of prior turns (0-100)
	// carried forward as context.
	PreviousContextNTurns *int `json:"previousContextNTurns,omitempty"`

	// Prompt describes what the audio is about. At most 1750 characters.
	Prompt *string `json:"prompt,omitempty"`

	// RedactPii redacts PII from final turns.
	RedactPii *bool `json:"redactPii,omitempty"`

	// RedactPiiPolicies lists the PII policies to redact. Requires RedactPii.
	// A non-nil empty list is sent as an empty list.
	RedactPiiPolicies []string `json:"redactPiiPolicies"`

	// RedactPiiSub is the replacement for redacted PII: "entity_name" or
	// "hash". Requires RedactPii.
	RedactPiiSub *string `json:"redactPiiSub,omitempty"`

	// SpeakerLabels labels speakers on each turn.
	SpeakerLabels *bool `json:"speakerLabels,omitempty"`

	// VadThreshold is the confidence threshold (0-1) for classifying audio
	// frames as silence.
	VadThreshold *float64 `json:"vadThreshold,omitempty"`

	// VoiceFocus isolates the primary voice: "near-field" for close
	// microphones, "far-field" for distant ones. Not available on
	// ModelAssemblyAISTT37Realtime.
	VoiceFocus *string `json:"voiceFocus,omitempty"`

	// VoiceFocusThreshold is how aggressively Voice Focus suppresses
	// background audio (0-1). Requires VoiceFocus.
	VoiceFocusThreshold *float64 `json:"voiceFocusThreshold,omitempty"`
}

// CustomSpelling customizes how a word or phrase is spelled/formatted.
type CustomSpelling struct {
	From []string `json:"from"`
	To   string   `json:"to"`
}

// LanguageDetectionOptions configures automatic language detection.
type LanguageDetectionOptions struct {
	ExpectedLanguages                []string `json:"expectedLanguages,omitempty"`
	FallbackLanguage                 string   `json:"fallbackLanguage,omitempty"`
	CodeSwitching                    *bool    `json:"codeSwitching,omitempty"`
	CodeSwitchingConfidenceThreshold *float64 `json:"codeSwitchingConfidenceThreshold,omitempty"`
}

// RedactPiiAudioOptions configures PII-redacted audio output.
type RedactPiiAudioOptions struct {
	ReturnRedactedNoSpeechAudio  *bool  `json:"returnRedactedNoSpeechAudio,omitempty"`
	OverrideAudioRedactionMethod string `json:"overrideAudioRedactionMethod,omitempty"`
}

// SpeakerOptions configures speaker diarization.
type SpeakerOptions struct {
	MinSpeakersExpected *int `json:"minSpeakersExpected,omitempty"`
	MaxSpeakersExpected *int `json:"maxSpeakersExpected,omitempty"`
}
