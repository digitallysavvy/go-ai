package gmicloud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsPortGmicloudMessage(t *testing.T, status int, body string) string {
	t.Helper()
	parsed := parseGmicloudProviderError(&internalhttp.HTTPStatusError{StatusCode: status, Body: []byte(body)})
	pe, ok := parsed.(*providererrors.ProviderError)
	if !ok {
		t.Fatalf("%T", parsed)
	}
	return pe.Message
}

// tsPortGmicloudDetailsBody builds the verbatim GMI error envelope whose
// error.details holds the engine diagnostic as a JSON-encoded string.
func tsPortGmicloudDetailsBody(t *testing.T, inner string) string {
	t.Helper()
	details, err := json.Marshal(map[string]interface{}{"error": map[string]interface{}{
		"type": "invalid_request_error", "code": "400001", "message": inner, "source": "client",
	}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]interface{}{"error": map[string]interface{}{
		"message": "Backend request failed with status 400", "type": "backend_error", "code": 400, "details": string(details),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > unwraps the engine diagnostic from error.details (max_tokens)
func TestTSPortGmicloudUnwrapsMaxTokens(t *testing.T) {
	const want = "The request is invalid: Invalid max_tokens value, the valid range of max_tokens is [1, 393216]. Please check the request body, required fields, and request format."
	if got := tsPortGmicloudMessage(t, 400, tsPortGmicloudDetailsBody(t, want)); got != want {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > unwraps the engine diagnostic from error.details (thinking tool_choice)
func TestTSPortGmicloudUnwrapsThinkingToolChoice(t *testing.T) {
	const want = "The request is invalid: Thinking mode does not support this tool_choice. Please check the request body, required fields, and request format."
	if got := tsPortGmicloudMessage(t, 400, tsPortGmicloudDetailsBody(t, want)); got != want {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > unwraps the engine diagnostic from error.details (image input)
func TestTSPortGmicloudUnwrapsImageInput(t *testing.T) {
	const want = "The request is invalid: Failed to deserialize the JSON body into the target type: messages[0]: unknown variant `image_url`, expected `text` at line 1 column 265. Please check the request body, required fields, and request format."
	if got := tsPortGmicloudMessage(t, 400, tsPortGmicloudDetailsBody(t, want)); got != want {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > falls back to the outer message when details is absent
func TestTSPortGmicloudOuterMessageWhenDetailsAbsent(t *testing.T) {
	if got := tsPortGmicloudMessage(t, 400, `{"error":{"message":"Backend request failed with status 400"}}`); got != "Backend request failed with status 400" {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > falls back to the outer message when details is not JSON
func TestTSPortGmicloudOuterMessageWhenDetailsNotJSON(t *testing.T) {
	if got := tsPortGmicloudMessage(t, 400, `{"error":{"message":"banner","details":"<html>nginx</html>"}}`); got != "banner" {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > falls back to the outer message when details has no inner message
func TestTSPortGmicloudOuterMessageWhenNoInnerMessage(t *testing.T) {
	if got := tsPortGmicloudMessage(t, 400, `{"error":{"message":"banner","details":"{\"error\":{\"code\":\"500\"}}"}}`); got != "banner" {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-error.test.ts :: gmicloudErrorStructure > rejects GMI’s plain-text 404 body, deferring to status text
func TestTSPortGmicloudPlainTextBodyDefersToStatusText(t *testing.T) {
	if got := tsPortGmicloudMessage(t, 404, "No matching target server found for model foo"); got != "Not Found" {
		t.Fatalf("message = %q", got)
	}
}

// TS: packages/gmicloud/src/gmicloud-provider.test.ts :: createGmicloud > defaults to the GMI Cloud endpoint and GMI_CLOUD_APIKEY
func TestTSPortGmicloudDefaultsAndEnvKey(t *testing.T) {
	t.Setenv("GMI_CLOUD_APIKEY", "env-key")
	if DefaultBaseURL != "https://api.gmi-serving.com/v1" {
		t.Fatalf("DefaultBaseURL = %q", DefaultBaseURL)
	}
	var gotPath string
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotHeaders = r.URL.Path, r.Header.Clone()
		_, _ = w.Write([]byte(`{"id":"r","model":"m","choices":[{"finish_reason":"stop","message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	m, err := New(Config{BaseURL: srv.URL + "/v1"}).LanguageModel("deepseek-ai/DeepSeek-V4-Flash-0731")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "gmicloud.chat" {
		t.Fatalf("Provider = %q", m.Provider())
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/chat/completions" || gotHeaders.Get("Authorization") != "Bearer env-key" || !strings.Contains(gotHeaders.Get("User-Agent"), "ai-sdk-gmicloud/") {
		t.Fatalf("path = %q headers = %v", gotPath, gotHeaders)
	}
}

// TS: packages/gmicloud/src/gmicloud-provider.test.ts :: createGmicloud > attaches the gmicloud error structure and includeUsage
func TestTSPortGmicloudErrorStructureAndIncludeUsage(t *testing.T) {
	var streamOptions interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]interface{}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		if stream, _ := payload["stream"].(bool); stream {
			streamOptions = payload["stream_options"]
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(tsPortGmicloudDetailsBody(t, "engine says no")))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("model")
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Message != "engine says no" {
		t.Fatalf("err = %v", err)
	}
	stream, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Close()
	so, _ := streamOptions.(map[string]interface{})
	if so["include_usage"] != true {
		t.Fatalf("stream_options = %v", streamOptions)
	}
}

// TS: packages/gmicloud/src/gmicloud-provider.test.ts :: createGmicloud > respects a custom baseURL
func TestTSPortGmicloudCustomBaseURL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"r","model":"m","choices":[{"finish_reason":"stop","message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/gmi"}).LanguageModel("model")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/gmi/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
}

// TS: packages/gmicloud/src/gmicloud-provider.test.ts :: createGmicloud > throws NoSuchModelError for embedding and image models
func TestTSPortGmicloudNoSuchModel(t *testing.T) {
	p := New(Config{APIKey: "k"})
	var nsm *providererrors.NoSuchModelError
	if _, err := p.EmbeddingModel("model"); !errors.As(err, &nsm) || !strings.Contains(err.Error(), "embeddingModel") {
		t.Errorf("EmbeddingModel err = %v", err)
	}
	if _, err := p.ImageModel("model"); !errors.As(err, &nsm) || !strings.Contains(err.Error(), "imageModel") {
		t.Errorf("ImageModel err = %v", err)
	}
}
