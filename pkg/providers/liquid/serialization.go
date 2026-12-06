package liquid

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func init() {
	provider.RegisterDecisionModelDeserializer(decisionProviderName, deserializeDecisionModel)
}

// Serialize implements provider.SerializableModel for workflow boundaries.
// Mirrors TS liquid-decision-model.ts [WORKFLOW_SERIALIZE]: the endpoint and
// static headers travel, the fetch implementation does not. As for every Go
// provider, the API key is not serialized: the restored model reads
// LIQUID_API_KEY again.
func (m *DecisionModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{
		Provider: m.Provider(),
		ModelID:  m.ModelID(),
		Config:   provider.SerializableConfig(m.provider.config),
	}
}

func deserializeDecisionModel(serialized provider.SerializedModel) (provider.DecisionModel, error) {
	var cfg Config
	data, err := jsonstr.StdMarshal(serialized.Config)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return New(cfg).DecisionModel(serialized.ModelID)
}
