package anthropicaws

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS 55d9909f1c: Anthropic AWS runs the shared Anthropic converter, so
// providerOptions.anthropic.midConversationSystemMessages keeps a trailing
// system message (with its cache control) in messages instead of making it the
// top-level system prompt, and the default is unchanged.
func TestR100provaMidConversationSystemMessages(t *testing.T) {
	for _, keep := range []bool{false, true} {
		var body map[string]interface{}
		var beta string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			beta = r.Header.Get("anthropic-beta")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
		}))
		defer srv.Close()
		p, err := New(Config{Region: "us-east-1", WorkspaceID: "w", BaseURL: srv.URL, HTTPClient: srv.Client(), APIKeyFunc: func(context.Context) (string, error) { return "k", nil }})
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel("claude-sonnet-4-6")
		if err != nil {
			t.Fatal(err)
		}
		_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Messages: []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
				{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Be concise."}},
					ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}},
			}},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"midConversationSystemMessages": keep}},
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(body)
		if _, ok := body["midConversationSystemMessages"]; ok {
			t.Fatalf("option sent on the wire: %s", raw)
		}
		hasBeta := strings.Contains(beta, "mid-conversation-system-2026-04-07") || strings.Contains(string(raw), "mid-conversation-system-2026-04-07")
		msgs, _ := json.Marshal(body["messages"])
		if keep {
			if _, ok := body["system"]; ok || !strings.Contains(string(msgs), `"role":"system"`) || !strings.Contains(string(msgs), `"cache_control":{"type":"ephemeral"}`) || !hasBeta {
				t.Fatalf("keep: body = %s beta = %q", raw, beta)
			}
		} else if _, ok := body["system"]; !ok || strings.Contains(string(msgs), `"role":"system"`) || hasBeta {
			t.Fatalf("default: body = %s beta = %q", raw, beta)
		}
	}
}
