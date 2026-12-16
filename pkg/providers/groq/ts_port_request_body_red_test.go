//go:build tsportred

package groq

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// groqTSRequestBodyServer answers every request with a minimal text response
// (generate or stream, by the path's Accept header).
func groqTSRequestBodyServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "text/event-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","created":1,"model":"gemma2-9b-it","choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}]}`))
	}))
}

// sameJSONText reports whether got is a string holding the JSON of want. The
// TS body text is JSON.stringify of an object built in a fixed key order; a
// Go map has no order, so the comparison is of the decoded values.
func sameJSONText(t *testing.T, got interface{}, want string) {
	t.Helper()
	s, ok := got.(string)
	if !ok {
		t.Fatalf("request.body = %#v (%T), want the JSON text %s", got, got, want)
	}
	var a, b interface{}
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		t.Fatalf("request.body is not JSON: %v: %q", err, s)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatalf("request.body = %s, want %s", s, want)
	}
}

// TS: packages/groq/src/groq-chat-language-model.test.ts :: doGenerate > should send request body
func TestTSPortGroqDoGenerateRequestBodyIsJSONText(t *testing.T) {
	srv := groqTSRequestBodyServer(t)
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).LanguageModel("gemma2-9b-it")
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	sameJSONText(t, res.RawRequest, `{"model":"gemma2-9b-it","messages":[{"role":"user","content":"Hello"}]}`)
}

// TS: packages/groq/src/groq-chat-language-model.test.ts :: doStream > should send request body
func TestTSPortGroqDoStreamRequestBodyIsJSONText(t *testing.T) {
	srv := groqTSRequestBodyServer(t)
	defer srv.Close()
	m, err := New(Config{APIKey: "test-api-key", BaseURL: srv.URL}).LanguageModel("gemma2-9b-it")
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck
	rb, ok := s.(provider.StreamRequestBody)
	if !ok {
		t.Fatalf("stream %T has no RequestBody", s)
	}
	sameJSONText(t, rb.RequestBody(), `{"model":"gemma2-9b-it","messages":[{"role":"user","content":"Hello"}],"stream":true}`)
}
