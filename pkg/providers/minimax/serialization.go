package minimax

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func init() {
	provider.RegisterModelDeserializer("minimax.messages", deserializeModel)
}

// Serialize returns the model's serialized form for workflow transport (TS
// MiniMaxChatLanguageModel[WORKFLOW_SERIALIZE]). Credentials are never part of
// it (provider.SerializableConfig drops them): the restored model resolves the
// API key again (MINIMAX_API_KEY, or the caller's own configuration).
func (m *LanguageModel) Serialize() provider.SerializedModel {
	cfg := provider.SerializableConfig(m.provider.config)
	if cfg == nil {
		cfg = map[string]interface{}{}
	}
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: cfg}
}

func deserializeModel(serialized provider.SerializedModel) (provider.LanguageModel, error) {
	var cfg Config
	data, _ := jsonstr.StdMarshal(serialized.Config)
	_ = json.Unmarshal(data, &cfg)
	return NewLanguageModel(New(cfg), serialized.ModelID), nil
}
