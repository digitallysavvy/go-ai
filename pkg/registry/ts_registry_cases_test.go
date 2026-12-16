package registry

import (
	"testing"
)

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should return language model from provider
func TestTSPortRegistry_Language_return_d36948(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "languageModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should return language model with additional colon from provider
func TestTSPortRegistry_Language_colon_c2bd2d(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "languageModel", ":", "provider:model:part2", "model:part2")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Language_noprov_1ed151(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "languageModel", "provider:model:part2")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Language_nil_35c42b(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "languageModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Language_nocolon_e2a6ab(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "languageModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should support custom separator
func TestTSPortRegistry_Language_sep_a14c5e(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "languageModel", "|", "provider|model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > should support custom separator with multiple characters
func TestTSPortRegistry_Language_sepmulti_f7f4dd(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "languageModel", " > ", "provider > model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: embeddingModel > should return embedding model from provider using embeddingModel
func TestTSPortRegistry_Embedding_return_0d3f6e(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "embeddingModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: embeddingModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Embedding_noprov_843228(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "embeddingModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: embeddingModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Embedding_nil_944eb9(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "languageModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: embeddingModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Embedding_nocolon_1fe7d7(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "embeddingModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: embeddingModel > should support custom separator
func TestTSPortRegistry_Embedding_sep_3f72a6(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "embeddingModel", "|", "provider|model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: imageModel > should return image model from provider
func TestTSPortRegistry_Image_return_eacbb7(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "imageModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: imageModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Image_noprov_e609bd(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "imageModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: imageModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Image_nil_7e0a35(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "imageModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: imageModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Image_nocolon_b1960a(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "imageModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: imageModel > should support custom separator
func TestTSPortRegistry_Image_sep_a2ca87(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "imageModel", "|", "provider|model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: transcriptionModel > should return transcription model from provider
func TestTSPortRegistry_Transcription_return_20f2eb(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "transcriptionModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: transcriptionModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Transcription_noprov_34aac5(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "transcriptionModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: transcriptionModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Transcription_nil_5eff71(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "transcriptionModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: transcriptionModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Transcription_nocolon_f14136(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "transcriptionModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: speechModel > should return speech model from provider
func TestTSPortRegistry_Speech_return_34d5f0(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "speechModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: speechModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Speech_noprov_da6272(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "speechModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: speechModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Speech_nil_929c67(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "speechModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: speechModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Speech_nocolon_16a7b1(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "speechModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: rerankingModel > should return reranking model from provider using rerankingModel
func TestTSPortRegistry_Reranking_return_b4132a(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "rerankingModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: rerankingModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Reranking_noprov_70d30e(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "rerankingModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: rerankingModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Reranking_nil_cf031d(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "rerankingModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: rerankingModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Reranking_nocolon_30e2b1(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "rerankingModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: rerankingModel > should support custom separator
func TestTSPortRegistry_Reranking_sep_57adf5(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "rerankingModel", "|", "provider|model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: videoModel > should return video model from provider
func TestTSPortRegistry_Video_return_4cc33e(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "videoModel", ":", "provider:model", "model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: videoModel > should throw NoSuchProviderError if provider does not exist
func TestTSPortRegistry_Video_noprov_5a3b06(t *testing.T) {
	t.Parallel()
	tsRegistryNoProvider(t, "videoModel", "provider:model")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: videoModel > should throw NoSuchModelError if provider does not return a model
func TestTSPortRegistry_Video_nil_1a7c86(t *testing.T) {
	t.Parallel()
	tsRegistryNilModel(t, "videoModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: videoModel > should throw NoSuchModelError if model id doesn't contain a colon
func TestTSPortRegistry_Video_nocolon_36c1d3(t *testing.T) {
	t.Parallel()
	tsRegistryNoColon(t, "videoModel")
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: videoModel > should support custom separator
func TestTSPortRegistry_Video_sep_429ee9(t *testing.T) {
	t.Parallel()
	tsRegistryReturns(t, "videoModel", "|", "provider|model", "model")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: languageModel > should return the language model if it exists
func TestTSPortCustom_Language_return_86db00(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "languageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: embeddingModel > should return the embedding model if it exists
func TestTSPortCustom_Embedding_return_0eb69f(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "embeddingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: imageModel > should return the image model if it exists
func TestTSPortCustom_Image_return_3243e9(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "imageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: transcriptionModel > should return the transcription model if it exists
func TestTSPortCustom_Transcription_return_8f8a29(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "transcriptionModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: speechModel > should return the speech model if it exists
func TestTSPortCustom_Speech_return_36334d(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "speechModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: rerankingModel > should return the reranking model if it exists
func TestTSPortCustom_Reranking_return_b009c9(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "rerankingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: videoModel > should return the video model if it exists
func TestTSPortCustom_Video_return_1a2824(t *testing.T) {
	t.Parallel()
	tsCustomReturns(t, "videoModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: languageModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Language_fb_6d8877(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "languageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: embeddingModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Embedding_fb_520b41(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "embeddingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: imageModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Image_fb_7139a0(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "imageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: languageModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Language_nofb_570afb(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "languageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: embeddingModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Embedding_nofb_37827f(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "embeddingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: imageModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Image_nofb_6eb5a9(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "imageModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: transcriptionModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Transcription_nofb_69b1c7(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "transcriptionModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: speechModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Speech_nofb_13b453(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "speechModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: rerankingModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Reranking_nofb_266d4a(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "rerankingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: videoModel > should throw NoSuchModelError if model not found and no fallback
func TestTSPortCustom_Video_nofb_5d5b16(t *testing.T) {
	t.Parallel()
	tsCustomNoFallback(t, "videoModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: transcriptionModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Transcription_fb_6dad25(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "transcriptionModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: speechModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Speech_fb_7c35ed(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "speechModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: rerankingModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Reranking_fb_249803(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "rerankingModel")
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: videoModel > should use fallback provider if model not found and fallback exists
func TestTSPortCustom_Video_fb_6198e8(t *testing.T) {
	t.Parallel()
	tsCustomFallback(t, "videoModel")
}
