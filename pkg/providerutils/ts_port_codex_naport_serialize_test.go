package providerutils_test

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type naportOptionsModel struct {
	provider.LanguageModel
}

func (naportOptionsModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{
		Provider: "test",
		ModelID:  "model",
		Config: provider.SerializableConfig(map[string]interface{}{
			"provider": "test",
			"tags":     []string{"a", "b"},
			"fn":       func() {},
		}),
	}
}

// TS key 1b201d63a4d8
// TS: packages/provider-utils/src/serialize-model-options.test.ts :: serializeModelOptions > keeps arrays of primitives
func TestTSPortCodexNaportKeepsPrimitiveConfigArray(t *testing.T) {
	got, err := providerutils.SerializeModel(naportOptionsModel{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"config":{"provider":"test","tags":["a","b"]},"modelId":"model","provider":"test"}`
	if string(data) != want {
		t.Fatalf("serialized model = %s, want %s", data, want)
	}
}
