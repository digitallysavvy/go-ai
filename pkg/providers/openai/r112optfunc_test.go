package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// R112 optfunc: a func or chan member under a pass-through provider option key
// of an OpenAI-compatible chat model is omitted (as JSON.stringify omits it);
// the other options and the request are unaffected. Before: the request failed
// with "failed to marshal request body ... unsupported type: func()".
func TestR112optfuncCompatPassthroughOmitsFuncAndChanMembers(t *testing.T) {
	for name, member := range map[string]interface{}{
		"func": func() {}, "chan": make(chan int), "typed nil func": (func())(nil),
	} {
		var body map[string]interface{}
		requests := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
		}))
		p := New(Config{APIKey: "k", BaseURL: srv.URL, OpenAICompatible: true, Name: "my-host", ChatProviderName: "my-host.chat"})
		m, _ := p.ChatModel("m")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: chatTestPrompt(),
			ProviderOptions: map[string]interface{}{"myHost": map[string]interface{}{
				"top_k": 5, "extra": member, "nested": map[string]interface{}{"keep": 1, "drop": member},
			}},
		})
		srv.Close()
		if err != nil || requests != 1 {
			t.Fatalf("%s: err = %v, requests = %d", name, err, requests)
		}
		if body["top_k"] != float64(5) {
			t.Errorf("%s: other option lost: %v", name, body)
		}
		if _, ok := body["extra"]; ok {
			t.Errorf("%s: member sent: %v", name, body)
		}
		if n, _ := body["nested"].(map[string]interface{}); n["keep"] != float64(1) || len(n) != 1 {
			t.Errorf("%s: nested = %v, want only keep", name, body["nested"])
		}
	}
}
