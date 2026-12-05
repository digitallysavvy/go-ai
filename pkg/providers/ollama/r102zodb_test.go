package ollama

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR102zodbChatOptionsValidated twins the TS openai-compatible chat option
// schema (openaiCompatibleLanguageModelChatOptions) that
// OpenAICompatibleChatLanguageModel.getArgs parses for the keys
// openai-compatible, openaiCompatible and the provider name: a wrongly typed
// member is an InvalidArgumentError and no request is sent.
func TestR102zodbChatOptionsValidated(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		opts    interface{}
		wantErr bool
	}{
		{"user number", "ollama", map[string]interface{}{"user": 5}, true},
		{"user null", "ollama", map[string]interface{}{"user": nil}, true},
		{"reasoningEffort number", "ollama", map[string]interface{}{"reasoningEffort": 1}, true},
		{"reasoningEffort null ok", "ollama", map[string]interface{}{"reasoningEffort": nil}, false},
		{"textVerbosity bool", "ollama", map[string]interface{}{"textVerbosity": true}, true},
		{"strictJsonSchema string", "ollama", map[string]interface{}{"strictJsonSchema": "yes"}, true},
		{"openai-compatible key", "openai-compatible", map[string]interface{}{"user": 5}, true},
		{"openaiCompatible key", "openaiCompatible", map[string]interface{}{"user": 5}, true},
		{"not an object", "ollama", "x", true},
		{"valid", "ollama", map[string]interface{}{"user": "u", "reasoningEffort": "low", "textVerbosity": "low", "strictJsonSchema": true, "extra": 1}, false},
	}
	for _, stream := range []bool{false, true} {
		for _, tc := range cases {
			name := tc.name
			if stream {
				name += " stream"
			}
			t.Run(name, func(t *testing.T) {
				var hits int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					atomic.AddInt32(&hits, 1)
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = w.Write([]byte("data: [DONE]\n\n"))
						return
					}
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}]}`))
				}))
				defer server.Close()
				m := NewLanguageModel(New(Config{BaseURL: server.URL}), "llama3")
				opts := &provider.GenerateOptions{
					Prompt:          types.Prompt{Text: "hi"},
					ProviderOptions: map[string]interface{}{tc.key: tc.opts},
				}
				var err error
				if stream {
					var s provider.TextStream
					s, err = m.DoStream(context.Background(), opts)
					if s != nil {
						_ = s.Close()
					}
				} else {
					_, err = m.DoGenerate(context.Background(), opts)
				}
				if !tc.wantErr {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					return
				}
				var argErr *providererrors.InvalidArgumentError
				if !errors.As(err, &argErr) {
					t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
				}
				if atomic.LoadInt32(&hits) != 0 {
					t.Fatalf("a request was sent despite invalid options")
				}
			})
		}
	}
}
