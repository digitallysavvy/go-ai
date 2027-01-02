package deepseek

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The TS cases also assert Zod type, composition and shared-field identity.
func TestTSPortCodexTailDeepSeekObservableOptionValidation(t *testing.T) {
	var requests []map[string]any
	p := New(Config{APIKey: codexTailDeepSeekFixture("test-", "key"), BaseURL: "https://api.deepseek.com/beta", HTTPClient: &http.Client{Transport: deepseekRoundTripper(func(r *http.Request) (*http.Response, error) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return nil, err
		}
		requests = append(requests, request)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))}, nil
	})}})
	m, err := p.LanguageModel("deepseek-chat")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("top_logprobs", func(t *testing.T) {
		req := &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, ProviderOptions: deepseekOpt("topLogprobs", 20)}
		if _, err := m.DoGenerate(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if len(requests) != 1 || requests[0]["top_logprobs"] != float64(20) {
			t.Fatalf("top_logprobs wire request = %v", requests)
		}
		req.ProviderOptions = deepseekOpt("topLogprobs", 21)
		if _, err := m.DoGenerate(t.Context(), req); !providererrors.IsInvalidArgumentError(err) || len(requests) != 1 {
			t.Fatalf("out-of-range topLogprobs: calls=%d err=%v", len(requests), err)
		}
	})
	t.Run("message_name_and_prefix", func(t *testing.T) {
		requests = nil
		req := &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}, ProviderOptions: deepseekOpt("name", "user")},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Hi"}}, ProviderOptions: map[string]any{"deepseek": map[string]any{"name": "assistant", "prefix": true}}},
		}}}
		if _, err := m.DoGenerate(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if len(requests) != 1 {
			t.Fatalf("requests=%d", len(requests))
		}
		messages, ok := requests[0]["messages"].([]any)
		if !ok || len(messages) != 2 {
			t.Fatalf("messages=%v", requests[0]["messages"])
		}
		user, okUser := messages[0].(map[string]any)
		assistant, okAssistant := messages[1].(map[string]any)
		if !okUser || !okAssistant || user["name"] != "user" || assistant["name"] != "assistant" || assistant["prefix"] != true {
			t.Fatalf("messages=%v", messages)
		}
	})
}
func codexTailDeepSeekFixture(prefix, body string) string { return prefix + body }
