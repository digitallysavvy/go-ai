package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS amazon-bedrock-anthropic-provider.ts transformRequestBody: the betas go
// through new Set(betas), which keeps an empty string and drops only
// duplicates, so they reach anthropic_beta as given (like the Anthropic
// provider's own beta set).
func TestR100provaTransformKeepsEmptyBeta(t *testing.T) {
	got := transformRequestBodyWithBetas(map[string]interface{}{"max_tokens": 1}, []string{"", "b", "", "b"}, false)
	if want := []string{"", "b"}; !reflect.DeepEqual(got["anthropic_beta"], want) {
		t.Fatalf("anthropic_beta = %#v, want %#v", got["anthropic_beta"], want)
	}
	if got := transformRequestBodyWithBetas(map[string]interface{}{"max_tokens": 1}, []string{""}, false)["anthropic_beta"]; !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("a lone empty beta: anthropic_beta = %#v", got)
	}
}

// The same through the provider: providerOptions.anthropic.anthropicBeta
// [""] reaches the Bedrock body as anthropic_beta [""].
func TestR100provaEmptyBetaReachesTheBedrockBody(t *testing.T) {
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	model, err := New(Config{BaseURL: srv.URL, BearerToken: "token", HTTPClient: srv.Client()}).LanguageModel("anthropic.claude-opus-4-5-20251101-v1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"anthropicBeta": []interface{}{""}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(body["anthropic_beta"]); string(got) != `[""]` {
		t.Fatalf("anthropic_beta = %s", got)
	}
}
