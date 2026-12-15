package mistral

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TS: packages/mistral/src/mistral-chat-language-model.test.ts :: doGenerate > should inject JSON schema when structured outputs are disabled
func TestTSPortMistralInjectsJSONSchemaWhenStructuredOutputsDisabled(t *testing.T) {
	// The TS schema is an object literal whose key order is type, properties.
	// A Go map cannot keep that order, so the schema is given as an
	// *schema.OrderedSchema built from the same JSON text; the injected text
	// is compared with JSON.stringify(schema) of the TS object.
	ordered, err := schema.NewOrderedSchema([]byte(`{"type":"object","properties":{"name":{"type":"string"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	h := &tsMSSessionHTTP{status: 200, body: tsMistralChatBody(tsMistralBasicUsage)}
	model := NewLanguageModel(New(Config{APIKey: "test-api-key", HTTPClient: h.client()}), "mistral-small-latest")
	result, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}},
		ResponseFormat:  &provider.ResponseFormat{Type: "json", Schema: ordered},
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"structuredOutputs": false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = result
	body := tsMSJSON(t, h.calls[0].body)
	wantMessages := []interface{}{
		map[string]interface{}{
			"role": "system",
			"content": "JSON schema:\n" + `{"type":"object","properties":{"name":{"type":"string"}}}` +
				"\nYou MUST answer with a JSON object that matches the JSON schema above.",
		},
		map[string]interface{}{"role": "user", "content": []interface{}{map[string]interface{}{"type": "text", "text": "Hello"}}},
	}
	if !reflect.DeepEqual(body["messages"], wantMessages) {
		t.Errorf("messages = %#v\nwant %#v", body["messages"], wantMessages)
	}
	if !reflect.DeepEqual(body["response_format"], map[string]interface{}{"type": "json_object"}) {
		t.Errorf("response_format = %#v", body["response_format"])
	}
}
