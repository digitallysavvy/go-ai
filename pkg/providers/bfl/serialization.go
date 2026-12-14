package bfl

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

func init() {
	provider.RegisterImageModelDeserializer("bfl", deserializeImageModel)
	provider.RegisterImageModelDeserializer("black-forest-labs.image", deserializeImageModel)
	provider.RegisterVideoModelDeserializer("bfl.video", deserializeVideoModel)
	provider.RegisterVideoModelDeserializer("black-forest-labs.video", deserializeVideoModel)
}

// Serialize implements provider.SerializableModel for workflow boundaries.
// Mirrors TS black-forest-labs-image-model.ts [WORKFLOW_SERIALIZE].
func (m *ImageModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{
		Provider: m.Provider(),
		ModelID:  m.ModelID(),
		Config:   provider.SerializableConfig(m.provider.config),
	}
}

func deserializeImageModel(serialized provider.SerializedModel) (provider.ImageModel, error) {
	var cfg Config
	data, err := jsonstr.StdMarshal(serialized.Config)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return New(cfg).ImageModel(serialized.ModelID)
}

// Serialize implements provider.SerializableModel for workflow boundaries.
// Mirrors TS black-forest-labs-video-model.ts [WORKFLOW_SERIALIZE].
func (m *VideoModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{
		Provider: m.Provider(),
		ModelID:  m.ModelID(),
		Config:   provider.SerializableConfig(m.provider.config),
	}
}

func deserializeVideoModel(serialized provider.SerializedModel) (provider.VideoModelV3, error) {
	var cfg Config
	data, err := jsonstr.StdMarshal(serialized.Config)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return New(cfg).VideoModel(serialized.ModelID)
}
