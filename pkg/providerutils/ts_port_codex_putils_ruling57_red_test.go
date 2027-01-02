//go:build tsportred

package providerutils_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexPutilsDecisionSerializable struct {
	*testutil.MockLanguageModel
}

func (*codexPutilsDecisionSerializable) SpecificationVersion() string { return "v4" }

func (m *codexPutilsDecisionSerializable) Serialize() provider.SerializedModel {
	return provider.SerializedModel{
		Provider: m.Provider(),
		ModelID:  m.ModelID(),
		Config:   map[string]any{"fixture": "wrapped-language-model"},
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: restores the wrapped model and provider across workflow hooks
func TestCodexPutilsDecisionWorkflowRoundTrip(t *testing.T) {
	fixture := tsPortDLMSetup(t, func(result *types.GenerateResult) {
		uncached, cacheRead, cacheWrite := int64(15), int64(5), int64(0)
		text, reasoning := int64(8), int64(4)
		result.Content = []types.ContentPart{types.TextContent{Text: result.Text}}
		result.RawFinishReason = "end"
		result.Usage.InputDetails = &types.InputTokenDetails{
			NoCacheTokens: &uncached, CacheReadTokens: &cacheRead, CacheWriteTokens: &cacheWrite,
		}
		result.Usage.OutputDetails = &types.OutputTokenDetails{TextTokens: &text, ReasoningTokens: &reasoning}
		result.ResponseMetadata.Timestamp = time.Unix(0, 0).UTC()
	})
	inner := &codexPutilsDecisionSerializable{fixture.mock}
	model, err := ai.NewDecisionLanguageModel(ai.DecisionLanguageModelOptions{
		Model: inner, Provider: "test.decision",
	})
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := provider.SerializeDecisionModel(model)
	if err != nil {
		t.Fatalf("serialize decision wrapper: %v", err)
	}
	data, err := json.Marshal(serialized)
	if err != nil {
		t.Fatal(err)
	}
	var persisted provider.SerializedModel
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"provider": "test.language",
		"modelId":  "test-model",
		"config":   map[string]any{"fixture": "wrapped-language-model"},
	}
	if !reflect.DeepEqual(persisted.Config["model"], want) {
		t.Fatalf("serialized wrapped model = %#v, want %#v", persisted.Config["model"], want)
	}

	// The registry has no unregister operation. Clear the sole fixture
	// reference on cleanup so the remaining callback retains no model state.
	var source atomic.Pointer[codexPutilsDecisionSerializable]
	source.Store(inner)
	t.Cleanup(func() { source.Store(nil) })
	provider.RegisterModelDeserializer("test.language", func(serialized provider.SerializedModel) (provider.LanguageModel, error) {
		model := source.Load()
		if model == nil {
			return nil, fmt.Errorf("decision round-trip fixture is inactive")
		}
		if !reflect.DeepEqual(serialized, model.Serialize()) {
			return nil, fmt.Errorf("unexpected wrapped model descriptor: %#v", serialized)
		}
		return model, nil
	})
	restored, err := provider.DeserializeDecisionModel(persisted)
	if err != nil {
		t.Fatalf("restore decision wrapper: %v", err)
	}
	options := tsPortDLMOptions()
	if _, err := restored.DoDecide(t.Context(), options); err != nil {
		t.Fatal(err)
	}
	if restored.Provider() != "test.decision" || restored.ModelID() != "test-model" || len(fixture.calls) != 1 {
		t.Fatalf("restored %q/%q, original Generate calls = %d", restored.Provider(), restored.ModelID(), len(fixture.calls))
	}
}

// TS: packages/provider-utils/src/to-json-schema/zod3-to-json-schema/parsers/string.test.ts :: string > should be possible to use email constraint
func TestCodexPutilsZod3RedEmail(t *testing.T) {
	type input struct {
		V string `json:"v" validate:"email"`
	}
	tsPortWantProp(t, tsPortProp(t, tsPortSchemaOf[input](t), "v"), `{"type":"string","format":"email"}`)
}
