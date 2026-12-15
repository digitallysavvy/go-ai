package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// tsPortSerializableLM is a language model that serializes itself, the Go
// counterpart of the TS test's plain languageModel object.
type tsPortSerializableLM struct{ *testutil.MockLanguageModel }

func (m tsPortSerializableLM) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID()}
}

// TS: packages/provider-utils/src/extraction-language-model.test.ts :: round-trips through workflow serialization
func TestTSPortExtractionLanguageModelWorkflowRoundTrip(t *testing.T) {
	const providerName = "tsport.extraction.language"
	provider.RegisterModelDeserializer(providerName, func(s provider.SerializedModel) (provider.LanguageModel, error) {
		return tsPortSerializableLM{&testutil.MockLanguageModel{ProviderName: s.Provider, ModelName: s.ModelID}}, nil
	})
	inner := tsPortSerializableLM{&testutil.MockLanguageModel{ProviderName: providerName, ModelName: "test-model"}}
	model, err := NewExtractionLanguageModel(ExtractionLanguageModelOptions{Model: inner})
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := model.SerializeStrict()
	if err != nil {
		t.Fatal(err)
	}
	if serialized.Provider != providerName+".extraction" {
		t.Fatalf("serialized provider = %q", serialized.Provider)
	}
	innerCfg, _ := serialized.Config["model"].(map[string]interface{})
	if innerCfg["provider"] != providerName || innerCfg["modelId"] != "test-model" {
		t.Fatalf("serialized wrapped model = %#v", serialized.Config["model"])
	}
	// TS maxFieldsPerCall: Infinity (unlimited) is left out in Go.
	if _, ok := serialized.Config["maxFieldsPerCall"]; ok {
		t.Fatalf("unlimited maxFieldsPerCall serialized: %#v", serialized.Config)
	}
	restored, err := DeserializeExtractionLanguageModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Provider() != model.Provider() || restored.ModelID() != model.ModelID() {
		t.Fatalf("restored %q/%q, want %q/%q", restored.Provider(), restored.ModelID(), model.Provider(), model.ModelID())
	}
}
