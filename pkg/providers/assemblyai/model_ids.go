package assemblyai

// AssemblyAI model IDs (TS assemblyaiTranscriptionModelIds and
// assemblyaiSpeechModelIds, assemblyai-model-catalog.ts). TranscriptionModel
// and SpeechModel accept any other string too, which is sent through
// `speech_models` / `model_id` unchanged; the API rejects IDs it no longer
// accepts (best, slam-1, universal-3-pro).
// See https://www.assemblyai.com/docs/pre-recorded-audio/select-the-speech-model
const (
	// ModelAssemblyAISTT37 is AssemblyAI's flagship pre-recorded speech-to-text
	// model.
	ModelAssemblyAISTT37 = "assemblyai-stt-3-7"

	// ModelUniversal2 is an earlier Universal model generation; it remains
	// available for languages ModelAssemblyAISTT37 does not support.
	ModelUniversal2 = "universal-2"

	// ModelUniversal35Pro is deprecated in favor of ModelAssemblyAISTT37.
	ModelUniversal35Pro = "universal-3-5-pro"

	// ModelAssemblyAISTT37Realtime is AssemblyAI's streaming (realtime) model
	// for notetakers and captions. It works only with DoStream.
	ModelAssemblyAISTT37Realtime = "assemblyai-stt-3-7-realtime"

	// ModelAssemblyAISTT37RealtimeAgent is AssemblyAI's streaming (realtime)
	// model for voice agents. It works only with DoStream.
	ModelAssemblyAISTT37RealtimeAgent = "assemblyai-stt-3-7-realtime-agent"

	// ModelUniversal36Pro is AssemblyAI's previous flagship streaming model; it
	// works only with DoStream and DoStream warns that it is superseded by
	// ModelAssemblyAISTT37Realtime and ModelAssemblyAISTT37RealtimeAgent.
	ModelUniversal36Pro = "universal-3-6-pro"

	// SpeechModelTTS1 is AssemblyAI's text-to-speech model.
	SpeechModelTTS1 = "assemblyai-tts-1"
)

// streamingModelIDs lists the models whose catalog policy is `streaming: true`
// (TS modelPolicies in assemblyai-model-catalog.ts). A streaming model
// transcribes only through DoStream and a pre-recorded one only through
// DoTranscribe; any other ID is treated as pre-recorded, like TS.
var streamingModelIDs = map[string]bool{
	ModelAssemblyAISTT37Realtime:      true,
	ModelAssemblyAISTT37RealtimeAgent: true,
	ModelUniversal36Pro:               true,
}

// isStreamingModelID is TS isStreamingTranscriptionModelId.
func isStreamingModelID(modelID string) bool { return streamingModelIDs[modelID] }

// streamingReplacementWarning is the TS catalog `replacementWarning` of a
// streaming model ("" when it has none).
func streamingReplacementWarning(modelID string) string {
	if modelID == ModelUniversal36Pro {
		return "'universal-3-6-pro' is AssemblyAI's previous flagship streaming model and is still supported; use 'assemblyai-stt-3-7-realtime' for notetakers and captions or 'assemblyai-stt-3-7-realtime-agent' for voice agents."
	}
	return ""
}
