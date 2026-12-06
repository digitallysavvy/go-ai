package subquadratic

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func init() {
	provider.RegisterModelDeserializer(chatProviderName, deserializeLanguageModel)
	provider.RegisterDecisionModelDeserializer(decisionProviderName, deserializeDecisionModel)
}

// serializedConfig is the config that travels: the endpoint and the static
// headers (an authorization header is dropped by SerializableConfig). As for
// every Go provider, the API key is not serialized: the restored model reads
// SUBQUADRATIC_API_KEY again. Mirrors TS [WORKFLOW_SERIALIZE]
// ({modelId, config}); the fetch implementation does not travel.
func (p *Provider) serializedConfig() map[string]interface{} {
	return provider.SerializableConfig(p.config)
}

// Serialize implements provider.SerializableModel for workflow boundaries.
func (m *LanguageModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: m.provider.serializedConfig()}
}

// Serialize implements provider.SerializableModel for workflow boundaries.
func (m *DecisionModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: m.provider.serializedConfig()}
}

func restoreProvider(serialized provider.SerializedModel) (*Provider, error) {
	var cfg Config
	data, err := jsonstr.StdMarshal(serialized.Config)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return New(Config{BaseURL: cfg.BaseURL, Headers: cfg.Headers}), nil
}

func deserializeLanguageModel(serialized provider.SerializedModel) (provider.LanguageModel, error) {
	p, err := restoreProvider(serialized)
	if err != nil {
		return nil, err
	}
	return p.LanguageModel(serialized.ModelID)
}

func deserializeDecisionModel(serialized provider.SerializedModel) (provider.DecisionModel, error) {
	p, err := restoreProvider(serialized)
	if err != nil {
		return nil, err
	}
	return p.DecisionModel(serialized.ModelID)
}
