package bedrock

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// The replay of this case cannot run: tsfixture hands responseFormat.schema
// to Go as a map, which has no key order, and the case asserts the schema
// text key by key in the TS order. This port gives Go the ordered schema.
//
// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doGenerate > should use JSON instructions instead of forced tool use for claude-opus-5-5 with structuredOutputMode jsonTool
func TestTSPortBedrockJSONInstructionsInsteadOfForcedToolUseOpus55(t *testing.T) {
	var gotPath string
	var gotBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"{\"answer\":\"OK\"}"}]}},"usage":{"inputTokens":4,"outputTokens":5,"totalTokens":9},"stopReason":"end_turn"}`))
	}))
	defer server.Close()

	s, err := schema.NewOrderedSchema([]byte(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`))
	if err != nil {
		t.Fatal(err)
	}
	model := newHTTPTestBedrockModel(t, server, "us.anthropic.claude-opus-5-5")
	result, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Return an answer of OK."}}}}},
		ResponseFormat:  &provider.ResponseFormat{Type: "json", Schema: s},
		ProviderOptions: map[string]interface{}{"amazonBedrock": map[string]interface{}{"structuredOutputMode": "jsonTool"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/model/us.anthropic.claude-opus-5-5/converse" {
		t.Errorf("request path = %q", gotPath)
	}
	if v, ok := gotBody["toolConfig"]; ok {
		t.Errorf("toolConfig = %v, want absent", v)
	}
	fields, _ := gotBody["additionalModelRequestFields"].(map[string]interface{})
	if v, ok := fields["output_config"]; ok {
		t.Errorf("additionalModelRequestFields.output_config = %v, want absent", v)
	}
	wantSystem := []interface{}{map[string]interface{}{"text": "JSON schema:\n" +
		`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}` + "\n" +
		"You MUST answer with only a JSON object that matches the JSON schema above. Do not wrap it in markdown fences or include any other text."}}
	gotSystem, _ := json.Marshal(gotBody["system"])
	wantJSON, _ := json.Marshal(wantSystem)
	if string(gotSystem) != string(wantJSON) {
		t.Errorf("system = %s\nwant     %s", gotSystem, wantJSON)
	}
	if result.Text != `{"answer":"OK"}` {
		t.Errorf("Text = %q", result.Text)
	}
	if bm, _ := result.ProviderMetadata["bedrock"].(map[string]interface{}); bm["isJsonResponseFromTool"] != nil {
		t.Errorf("isJsonResponseFromTool = %v, want unset", bm["isJsonResponseFromTool"])
	}
}
