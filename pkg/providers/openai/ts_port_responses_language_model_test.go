package openai

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of two cases of packages/openai/src/responses/openai-responses-language-model.test.ts.

// TS: packages/openai/src/responses/openai-responses-language-model.test.ts :: OpenAIResponsesLanguageModel > doGenerate > basic text response > should reject an unsupported promptCacheOptions ttl
func TestTSPortResponsesRejectsUnsupportedPromptCacheTTL(t *testing.T) {
	m := NewResponsesLanguageModel(New(Config{APIKey: "test-api-key"}), "gpt-6.1-sol")
	_, err := m.DoGenerate(t.Context(), &provider.GenerateOptions{
		Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}},
		ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"promptCacheOptions": map[string]interface{}{"ttl": "24h"}}},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("err = %v, want InvalidArgumentError", err)
	}
}

// TS: packages/openai/src/responses/openai-responses-language-model.test.ts :: OpenAIResponsesLanguageModel > doStream > errors > should make the stream available after response.in_progress without waiting for the first output token
func TestTSPortResponsesStreamAvailableAfterInProgress(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = fmt.Fprint(w, `data:{"type":"response.created","sequence_number":0,"response":{"id":"resp_in_progress_early","created_at":1741269019,"model":"gpt-4o-2024-07-18","service_tier":null}}`+"\n\n")
		_, _ = fmt.Fprint(w, `data:{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_in_progress_early","created_at":1741269019,"model":"gpt-4o-2024-07-18","service_tier":null}}`+"\n\n")
		fl.Flush()
		// the stream now stalls: no output item yet (first token pending)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprint(w, `data:{"type":"response.output_item.added","sequence_number":2,"output_index":0,"item":{"id":"msg_in_progress_early","type":"message"}}`+"\n\n")
		_, _ = fmt.Fprint(w, `data:{"type":"response.output_text.delta","sequence_number":3,"item_id":"msg_in_progress_early","output_index":0,"delta":"Hello"}`+"\n\n")
		_, _ = fmt.Fprint(w, `data:{"type":"response.completed","sequence_number":4,"response":{"id":"resp_in_progress_early","object":"response","created_at":1741269019,"status":"completed","error":null,"incomplete_details":null,"model":"gpt-4o-2024-07-18","output":[],"service_tier":null,"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":11}}}`+"\n\n")
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	m := NewResponsesLanguageModel(New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), "gpt-4o-mini")

	type result struct {
		s   provider.TextStream
		err error
	}
	resolved := make(chan result, 1)
	go func() {
		s, err := m.DoStream(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}})
		resolved <- result{s, err}
	}()
	var s provider.TextStream
	select {
	case r := <-resolved:
		if r.err != nil {
			t.Fatal(r.err)
		}
		s = r.s
	case <-time.After(5 * time.Second):
		t.Fatal("DoStream did not resolve while the stream was stalled after response.in_progress")
	}
	defer func() { _ = s.Close() }()
	close(release) // output arrives after the stream is already available
	var sawMetadata, sawHello bool
	for {
		c, err := s.Next()
		if err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
		if c.Type == provider.ChunkTypeResponseMetadata && c.ResponseMetadata != nil && c.ResponseMetadata.ID == "resp_in_progress_early" &&
			c.ResponseMetadata.ModelID == "gpt-4o-2024-07-18" && c.ResponseMetadata.Timestamp.Equal(time.Date(2025, 3, 6, 13, 50, 19, 0, time.UTC)) {
			sawMetadata = true
		}
		if c.Type == provider.ChunkTypeText && c.ID == "msg_in_progress_early" && c.Text == "Hello" {
			sawHello = true
		}
	}
	if !sawMetadata || !sawHello {
		t.Fatalf("response-metadata seen = %v, text-delta Hello seen = %v", sawMetadata, sawHello)
	}
}
