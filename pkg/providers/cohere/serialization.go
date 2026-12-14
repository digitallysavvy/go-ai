package cohere

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func init() {
	provider.RegisterModelDeserializer("cohere", deserializeModel)
	provider.RegisterModelDeserializer("cohere.chat", deserializeModel)
	provider.RegisterEmbeddingModelDeserializer("cohere", deserializeEmbeddingModel)
	provider.RegisterEmbeddingModelDeserializer("cohere.textEmbedding", deserializeEmbeddingModel)
}

func (m *LanguageModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: provider.SerializableConfig(m.provider.config)}
}

func deserializeModel(serialized provider.SerializedModel) (provider.LanguageModel, error) {
	var cfg Config
	data, _ := jsonstr.StdMarshal(serialized.Config)
	_ = json.Unmarshal(data, &cfg)
	return New(cfg).LanguageModel(serialized.ModelID)
}

// Serialize implements provider.SerializableModel for workflow boundaries.
// Mirrors TS cohere-embedding-model.ts [WORKFLOW_SERIALIZE]: only the
// provider config (baseURL/headers) is serialized, not per-call embedding
// options (inputType/truncate/outputDimension), matching TS's
// CohereEmbeddingConfig shape.
func (m *EmbeddingModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: provider.SerializableConfig(m.provider.config)}
}

func deserializeEmbeddingModel(serialized provider.SerializedModel) (provider.EmbeddingModel, error) {
	var cfg Config
	data, _ := jsonstr.StdMarshal(serialized.Config)
	_ = json.Unmarshal(data, &cfg)
	return New(cfg).EmbeddingModel(serialized.ModelID)
}
