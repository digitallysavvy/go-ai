package googlevertex

// Language model ID constants for Google Vertex AI
// Reflects the full model list from packages/google-vertex/src/google-vertex-options.ts
// Vertex AI supports the same Gemini models as Google Generative AI
// but accessed through Vertex AI endpoints with additional enterprise features.
const (
	EmbeddingModelGeminiEmbedding2        = "gemini-embedding-2"
	EmbeddingModelGeminiEmbedding2Preview = "gemini-embedding-2-preview"

	// Legacy embedding models, still accepted by Vertex's :predict endpoint.
	EmbeddingModelTextEmbeddingGecko                = "textembedding-gecko"
	EmbeddingModelTextEmbeddingGecko001             = "textembedding-gecko@001"
	EmbeddingModelTextEmbeddingGecko003             = "textembedding-gecko@003"
	EmbeddingModelTextEmbeddingGeckoMultilingual    = "textembedding-gecko-multilingual"
	EmbeddingModelTextEmbeddingGeckoMultilingual001 = "textembedding-gecko-multilingual@001"
	EmbeddingModelTextMultilingualEmbedding002      = "text-multilingual-embedding-002"
	EmbeddingModelTextEmbedding004                  = "text-embedding-004"
	EmbeddingModelTextEmbedding005                  = "text-embedding-005"
)

// Gemini TTS speech model ID constants for Google Vertex AI.
const (
	SpeechModelGemini25FlashTTS            = "gemini-2.5-flash-tts"
	SpeechModelGemini25ProTTS              = "gemini-2.5-pro-tts"
	SpeechModelGemini25FlashLitePreviewTTS = "gemini-2.5-flash-lite-preview-tts"
	SpeechModelGemini31FlashTTSPreview     = "gemini-3.1-flash-tts-preview"

	// SpeechModelChirp3HD is Vertex Cloud Text-to-Speech's Chirp 3 HD voice
	// model, a separate (non-Gemini) backend served by the dedicated Cloud
	// Text-to-Speech text:synthesize endpoint (CloudTTSSpeechModel), not
	// Vertex's generateContent endpoint. Provider.SpeechModel() routes any
	// model ID with the "chirp" prefix here (TS: modelId.startsWith('chirp')).
	SpeechModelChirp3HD = "chirp-3-hd"
)

// Cloud Speech-to-Text transcription model IDs (Chirp, telephony). Not yet
// distinguished from Gemini-based transcription in
// Provider.TranscriptionModel(); see WG-G5 (deferred).
const (
	TranscriptionModelChirp2    = "chirp_2"
	TranscriptionModelChirp3    = "chirp_3"
	TranscriptionModelTelephony = "telephony"
)

const (
	InteractionsAgentDeepResearchPreview042026 = "deep-research-preview-04-2026"
	InteractionsAgentDeepResearchMax042026     = "deep-research-max-preview-04-2026"
)

const (
	// Gemini 1.0 series (legacy)
	ModelGemini10Pro          = "gemini-1.0-pro"
	ModelGemini10Pro001       = "gemini-1.0-pro-001"
	ModelGemini10Pro002       = "gemini-1.0-pro-002"
	ModelGemini10ProVision001 = "gemini-1.0-pro-vision-001"

	// Gemini 1.5 series
	ModelGemini15Pro      = "gemini-1.5-pro"
	ModelGemini15Pro001   = "gemini-1.5-pro-001"
	ModelGemini15Pro002   = "gemini-1.5-pro-002"
	ModelGemini15Flash    = "gemini-1.5-flash"
	ModelGemini15Flash001 = "gemini-1.5-flash-001"
	ModelGemini15Flash002 = "gemini-1.5-flash-002"
	ModelGemini15Flash8B  = "gemini-1.5-flash-8b"

	// Gemini 2.0 series
	ModelGemini20Flash     = "gemini-2.0-flash"
	ModelGemini20Flash001  = "gemini-2.0-flash-001"
	ModelGemini20FlashExp  = "gemini-2.0-flash-exp"
	ModelGemini20FlashLite = "gemini-2.0-flash-lite"
	ModelGemini20ProExp    = "gemini-2.0-pro-exp-02-05"

	// Gemini 2.5 series
	ModelGemini25Pro        = "gemini-2.5-pro"
	ModelGemini25Flash      = "gemini-2.5-flash"
	ModelGemini25FlashImage = "gemini-2.5-flash-image"
	ModelGemini25FlashLite  = "gemini-2.5-flash-lite"

	// Gemini 3 series — added in #12819
	ModelGemini3ProPreview      = "gemini-3-pro-preview"
	ModelGemini3ProImagePreview = "gemini-3-pro-image-preview"
	ModelGemini3FlashPreview    = "gemini-3-flash-preview"

	// Gemini 3.1 series — added in #12695 and #12883
	ModelGemini31ProPreview        = "gemini-3.1-pro-preview"         // language model (#12695)
	ModelGemini31FlashLitePreview  = "gemini-3.1-flash-lite-preview"  // (#12883)
	ModelGemini31FlashImagePreview = "gemini-3.1-flash-image-preview" // image model (#12883)

	// Gemini 3.5-3.8 series
	ModelGemini35Flash      = "gemini-3.5-flash"
	ModelGemini35FlashLite  = "gemini-3.5-flash-lite"
	ModelGemini36Flash      = "gemini-3.6-flash"
	ModelGemini37Flash      = "gemini-3.7-flash"
	ModelGemini38Flash      = "gemini-3.8-flash"
	ModelGemini4Argon       = "gemini-4-argon"         // long decode (TS #23261)
	ModelGemini4Carbon      = "gemini-4-carbon"        // same capabilities as Argon (TS c160b74576)
	ModelGemini4Hydrogen    = "gemini-4-hydrogen"      // xhigh thinking, no minimal level (TS 4e43721f73)
	ModelGemini4Neon        = "gemini-4-neon"          // same capabilities as Hydrogen (TS 875de7bb27)
	ModelGeminiNanoBanana21 = "gemini-nano-banana-2.1" // language + image model (TS #22164)

	// Preview models
	ModelGemini20FlashLitePreview0205 = "gemini-2.0-flash-lite-preview-02-05"
	ModelGemini25FlashLitePreview0925 = "gemini-2.5-flash-lite-preview-09-2025"
	ModelGemini25FlashPreview0925     = "gemini-2.5-flash-preview-09-2025"

	// Legacy models
	// Deprecated: Use ModelGemini15Pro instead
	ModelGeminiPro = "gemini-pro"
	// Deprecated: Use ModelGemini15Pro instead (supports multimodal by default)
	ModelGeminiProVision = "gemini-pro-vision"
)

// Veo video generation model IDs for Google Vertex AI, matching TS
// GoogleVertexVideoModelId (google-vertex-video-settings.ts). Not yet wired
// to Provider.VideoModel(), which still returns an unimplemented error.
const (
	ModelVeo20GeneratePreview     = "veo-2.0-generate-preview"
	ModelVeo20GenerateExp         = "veo-2.0-generate-exp"
	ModelVeo20Generate001         = "veo-2.0-generate-001"
	ModelVeo30Generate001         = "veo-3.0-generate-001"
	ModelVeo30FastGenerate001     = "veo-3.0-fast-generate-001"
	ModelVeo30GeneratePreview     = "veo-3.0-generate-preview"
	ModelVeo30FastGeneratePreview = "veo-3.0-fast-generate-preview"
	ModelVeo31Generate001         = "veo-3.1-generate-001"
	ModelVeo31FastGenerate001     = "veo-3.1-fast-generate-001"
	ModelVeo31GeneratePreview     = "veo-3.1-generate-preview"
	ModelVeo31FastGeneratePreview = "veo-3.1-fast-generate-preview"
)

// VertexImageSize constants for the sampleImageSize parameter in Vertex AI image generation.
// Controls the output resolution of generated images.
const (
	VertexImageSize1K = "1K"
	VertexImageSize2K = "2K"
)
