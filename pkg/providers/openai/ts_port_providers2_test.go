package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The TS message names the JS API (openai.chat('model-id') or
// createOpenAI(...).chat('model-id'), @ai-sdk/openai-compatible); the Go
// message names the Go API in those places. Every other character is TS's,
// and the replay of this case cannot hold the Go wording, so the case is
// ported here: the error part, its type, its response body and its text.
//
// TS: packages/openai/src/responses/openai-responses-language-model.test.ts :: OpenAIResponsesLanguageModel > doStream > should return helpful error when Chat Completions stream is received
func TestTSPortOpenAIResponsesChatCompletionsStreamHelpfulError(t *testing.T) {
	const body = `{"choices":[],"created":0,"id":"","model":"","object":"","prompt_filter_results":[{"prompt_index":0,"content_filter_results":{}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data:" + body + "\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).ResponsesModel("gpt-4o")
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
	var got error
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		if c.Type == provider.ChunkTypeError {
			got = c.Err
			break
		}
	}
	if got == nil {
		t.Fatal("no error part in the stream")
	}
	want := "Received a Chat Completions stream while using the OpenAI Responses API. " +
		"The default OpenAI provider model uses the Responses API. If your custom baseURL targets a Chat Completions-compatible endpoint, " +
		"use Provider.ChatModel(\"model-id\") instead of Provider.ResponsesModel/LanguageModel. " +
		"You can also use one of this SDK's OpenAI-compatible providers."
	var perr *providererrors.ProviderError
	if !errors.As(got, &perr) {
		t.Fatalf("error %T is not a *ProviderError (TS AI_APICallError)", got)
	}
	if perr.Message != want {
		t.Errorf("message = %q\nwant      %q", perr.Message, want)
	}
	if perr.ResponseBody != body {
		t.Errorf("responseBody = %q, want %q", perr.ResponseBody, body)
	}
}
