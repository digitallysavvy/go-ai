package baseten

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type tpSeen struct {
	url    string
	header http.Header
	body   map[string]interface{}
}

type tpRT func(*http.Request) (*http.Response, error)

func (f tpRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// tpClient records the request and answers with status and body.
func tpClient(seen *tpSeen, status int, ctype, body string) *http.Client {
	return &http.Client{Transport: tpRT(func(r *http.Request) (*http.Response, error) {
		seen.url = r.URL.String()
		seen.header = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		seen.body = map[string]interface{}{}
		_ = json.Unmarshal(raw, &seen.body)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {ctype}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

const tpChatOK = `{"id":"c","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func tpGenerate(t *testing.T, cfg Config, modelID string) (*tpSeen, error) {
	t.Helper()
	seen := &tpSeen{}
	cfg.HTTPClient = tpClient(seen, 200, "application/json", tpChatOK)
	if cfg.APIKey == "" {
		cfg.APIKey = "mock-api-key"
	}
	m, err := New(cfg).ChatModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	return seen, err
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > createBaseten > should create a BasetenProvider instance with custom options
func TestTSPortProviderCustomOptions(t *testing.T) {
	// TS reads the config headers closure; Go observes the same headers on the wire.
	seen, err := tpGenerate(t, Config{APIKey: "custom-key", BaseURL: "https://custom.url", Headers: map[string]string{"Custom-Header": "value"}}, "deepseek-ai/DeepSeek-V3-0324")
	if err != nil {
		t.Fatal(err)
	}
	if got := seen.header.Get("Authorization"); got != "Bearer custom-key" {
		t.Errorf("Authorization = %q", got)
	}
	if got := seen.header.Get("Custom-Header"); got != "value" {
		t.Errorf("Custom-Header = %q", got)
	}
	if !strings.HasPrefix(seen.url, "https://custom.url/") {
		t.Errorf("url = %q", seen.url)
	}
}

func tpStream(t *testing.T, cfg Config) *tpSeen {
	t.Helper()
	seen := &tpSeen{}
	cfg.HTTPClient = tpClient(seen, 200, "text/event-stream", "data: [DONE]\n\n")
	cfg.APIKey = "mock-api-key"
	m, err := New(cfg).ChatModel("")
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Next(); err != nil {
			break
		}
	}
	_ = st.Close()
	return seen
}

func tpIncludeUsage(t *testing.T, seen *tpSeen) {
	t.Helper()
	so, _ := seen.body["stream_options"].(map[string]interface{})
	if so["include_usage"] != true {
		t.Fatalf("stream_options = %v, want include_usage true", seen.body["stream_options"])
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > includeUsage > should be set for the default Model APIs path
func TestTSPortIncludeUsageDefault(t *testing.T) {
	tpIncludeUsage(t, tpStream(t, Config{}))
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > includeUsage > should be set for a dedicated /sync/v1 deployment
func TestTSPortIncludeUsageDedicated(t *testing.T) {
	tpIncludeUsage(t, tpStream(t, Config{ModelURL: "https://model-123.api.baseten.co/environments/production/sync/v1"}))
}

func tpErrorMessage(t *testing.T, status int, body string) *providererrors.ProviderError {
	t.Helper()
	seen := &tpSeen{}
	m, err := New(Config{APIKey: "k", HTTPClient: tpClient(seen, status, "application/json", body)}).ChatModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T %v", err, err)
	}
	return pe
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > errorStructure > should parse an error object with a null param and string code
func TestTSPortErrorStructureNullParam(t *testing.T) {
	pe := tpErrorMessage(t, 400, `{"error":{"message":"Invalid value for `+"`temperature`"+`.","param":null,"code":"invalid_request_error","type":"BadRequestError"}}`)
	if pe.Message != "Invalid value for `temperature`." {
		t.Fatalf("Message = %q", pe.Message)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > errorStructure > should reject an error object without a message
func TestTSPortErrorStructureRejectsMissingMessage(t *testing.T) {
	// Go analogue of errorSchema.parse throwing: the body is not an API error,
	// so the message is the HTTP status text and Data is nil.
	pe := tpErrorMessage(t, 404, `{"error":{"code":404}}`)
	if pe.Message != "Not Found" || pe.Data != nil {
		t.Fatalf("Message = %q Data = %#v", pe.Message, pe.Data)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > textEmbeddingModel > should support /sync/v1 endpoints (strips /v1 before passing to Performance Client)
func TestTSPortEmbeddingModelSyncV1(t *testing.T) {
	// The Performance Client part is a Node addon (not applicable); the
	// asserted behaviour is that a /sync/v1 URL yields the "embeddings" model.
	m, err := New(Config{APIKey: "k", ModelURL: "https://model-123.api.baseten.co/environments/production/sync/v1"}).EmbeddingModel("")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "embeddings" {
		t.Fatalf("ModelID = %q", m.ModelID())
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > URL construction > should use default baseURL when no modelURL is provided
func TestTSPortDefaultBaseURL(t *testing.T) {
	seen, err := tpGenerate(t, Config{}, "test-model")
	if err != nil {
		t.Fatal(err)
	}
	if seen.url != "https://inference.baseten.co/v1/chat/completions" {
		t.Fatalf("url = %q", seen.url)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Headers > should include custom headers when provided
func TestTSPortCustomHeaders(t *testing.T) {
	seen, err := tpGenerate(t, Config{Headers: map[string]string{"Custom-Header": "custom-value"}}, "test-model")
	if err != nil {
		t.Fatal(err)
	}
	if seen.header.Get("Authorization") != "Bearer mock-api-key" || seen.header.Get("Custom-Header") != "custom-value" {
		t.Fatalf("headers = %v", seen.header)
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Headers > should include user-agent with version
func TestTSPortUserAgent(t *testing.T) {
	// TS mocks VERSION as 0.0.0-test; Go has its own version, so the prefix is asserted.
	seen, err := tpGenerate(t, Config{}, "test-model")
	if err != nil {
		t.Fatal(err)
	}
	if ua := seen.header.Get("User-Agent"); !strings.Contains(ua, "ai-sdk-baseten/") {
		t.Fatalf("User-Agent = %q", ua)
	}
}
