package alibaba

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

type tapReq struct {
	url    string
	header http.Header
	body   []byte
}

// tapRT is a "fetch" without a network: it records every request and
// answers it from a canned body chosen by the URL path.
type tapRT struct {
	reqs chan tapReq
	body map[string]string
}

func newTapRT() *tapRT {
	return &tapRT{reqs: make(chan tapReq, 8), body: map[string]string{
		"/chat/completions": `{"id":"c","object":"chat.completion","created":1,"model":"qwen-plus","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`,
		"/text-embedding":   `{"output":{"embeddings":[{"embedding":[0.1],"text_index":0}]},"usage":{"total_tokens":1}}`,
		"/video-synthesis":  `{"output":{"task_status":"PENDING","task_id":"task-abc-123"},"request_id":"r"}`,
	}}
}

func (r *tapRT) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	r.reqs <- tapReq{url: req.URL.String(), header: req.Header.Clone(), body: b}
	body := `{}`
	for suffix, v := range r.body {
		if strings.HasSuffix(req.URL.Path, suffix) {
			body = v
		}
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func (r *tapRT) next(t *testing.T) tapReq {
	t.Helper()
	select {
	case req := <-r.reqs:
		return req
	default:
		t.Fatal("no request was sent")
		return tapReq{}
	}
}

func tapClient(rt *tapRT) *http.Client { return &http.Client{Transport: rt} }

func tapHello() types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}
}

func tapChat(t *testing.T, p *Provider) error {
	t.Helper()
	m, err := p.LanguageModel("qwen-plus")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tapHello()})
	return err
}

func tapVideoStart(t *testing.T, p *Provider, modelID string) {
	t.Helper()
	m := NewVideoModel(p, modelID)
	if _, err := m.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "p", PromptSet: true}}); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > createAlibaba > should create an AlibabaProvider instance with default options
func TestTSPortAlibabaProviderDefaultOptions(t *testing.T) {
	// Go adaptation: the TS test checks the loadApiKey arguments. What a Go
	// caller sees is the key read from ALIBABA_API_KEY and, when it is
	// missing, the env var name and description in the error.
	t.Setenv("ALIBABA_API_KEY", "")
	rt := newTapRT()
	err := tapChat(t, New(Config{HTTPClient: tapClient(rt)}))
	var lk *providererrors.LoadAPIKeyError
	if !errors.As(err, &lk) || !strings.Contains(err.Error(), "ALIBABA_API_KEY") || !strings.Contains(err.Error(), "Alibaba Cloud (DashScope)") || len(rt.reqs) != 0 {
		t.Fatalf("err = %v, requests = %d", err, len(rt.reqs))
	}

	t.Setenv("ALIBABA_API_KEY", "env-alibaba-key")
	if err := tapChat(t, New(Config{HTTPClient: tapClient(rt)})); err != nil {
		t.Fatal(err)
	}
	if got := rt.next(t).header.Get("Authorization"); got != "Bearer env-alibaba-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > createAlibaba > should create an AlibabaProvider instance with custom options
func TestTSPortAlibabaProviderCustomOptions(t *testing.T) {
	t.Setenv("ALIBABA_API_KEY", "env-alibaba-key")
	rt := newTapRT()
	p := New(Config{APIKey: "custom-key", BaseURL: "https://custom.url", Headers: map[string]string{"Custom-Header": "value"}, HTTPClient: tapClient(rt)})
	if err := tapChat(t, p); err != nil {
		t.Fatal(err)
	}
	req := rt.next(t)
	if req.url != "https://custom.url/chat/completions" || req.header.Get("Authorization") != "Bearer custom-key" || req.header.Get("Custom-Header") != "value" {
		t.Fatalf("request = %s %v", req.url, req.header)
	}
}

func tapModelCheck(t *testing.T, id string) *LanguageModel {
	t.Helper()
	m, err := New(Config{APIKey: "k"}).LanguageModel(id)
	lm, ok := m.(*LanguageModel)
	if err != nil || !ok || lm.ModelID() != id || lm.Provider() != "alibaba.chat" {
		t.Fatalf("model = %#v err = %v", m, err)
	}
	return lm
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > createAlibaba > should return a chat model when called as a function
func TestTSPortAlibabaProviderReturnsChatModel(t *testing.T) { tapModelCheck(t, "qwen3-max") }

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > chat > should construct a chat model with correct configuration
func TestTSPortAlibabaChatModelConfig(t *testing.T) { tapModelCheck(t, "qwen-turbo") }

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > languageModel > should construct a language model with correct configuration
func TestTSPortAlibabaLanguageModelConfig(t *testing.T) { tapModelCheck(t, "qwen3-max") }

func tapStreamIncludesUsage(t *testing.T, cfg Config) interface{} {
	t.Helper()
	rt := newTapRT()
	rt.body["/chat/completions"] = "data: [DONE]\n\n"
	cfg.HTTPClient = tapClient(rt)
	cfg.APIKey = "k"
	m, _ := New(cfg).LanguageModel("qwen-plus")
	st, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: tapHello()})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	var body map[string]interface{}
	if err := json.Unmarshal(rt.next(t).body, &body); err != nil {
		t.Fatal(err)
	}
	so, _ := body["stream_options"].(map[string]interface{})
	return so["include_usage"]
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > createAlibaba > should pass includeUsage option to language model
func TestTSPortAlibabaIncludeUsageOption(t *testing.T) {
	off := false
	if got := tapStreamIncludesUsage(t, Config{IncludeUsage: &off}); got != nil && got != false {
		t.Fatalf("include_usage = %v, want false or absent", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > createAlibaba > should default includeUsage to true
func TestTSPortAlibabaIncludeUsageDefault(t *testing.T) {
	if got := tapStreamIncludesUsage(t, Config{}); got != true {
		t.Fatalf("include_usage = %v, want true", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embedding > should construct an embedding model with correct provider
func TestTSPortAlibabaEmbeddingProvider(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).EmbeddingModel("text-embedding-v4")
	if err != nil || m.ModelID() != "text-embedding-v4" || m.Provider() != "alibaba.embedding" {
		t.Fatalf("model = %v %v err = %v", m.ModelID(), m.Provider(), err)
	}
}

func tapEmbedURL(t *testing.T, cfg Config) tapReq {
	t.Helper()
	rt := newTapRT()
	cfg.HTTPClient = tapClient(rt)
	if cfg.APIKey == "" {
		cfg.APIKey = "k"
	}
	m, _ := New(cfg).EmbeddingModel("text-embedding-v4")
	if _, err := m.DoEmbedMany(context.Background(), []string{"x"}, nil); err != nil {
		t.Fatal(err)
	}
	return rt.next(t)
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embedding > should use default embeddingBaseURL
func TestTSPortAlibabaEmbeddingDefaultBaseURL(t *testing.T) {
	if got := tapEmbedURL(t, Config{}).url; got != "https://dashscope-intl.aliyuncs.com/api/v1/services/embeddings/text-embedding/text-embedding" {
		t.Fatalf("url = %s", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embedding > should use custom embeddingBaseURL
func TestTSPortAlibabaEmbeddingCustomBaseURL(t *testing.T) {
	if got := tapEmbedURL(t, Config{EmbeddingBaseURL: "https://custom-embedding.example.com/api/v1"}).url; got != "https://custom-embedding.example.com/api/v1/services/embeddings/text-embedding/text-embedding" {
		t.Fatalf("url = %s", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embedding > should pass headers function to embedding model
func TestTSPortAlibabaEmbeddingHeaders(t *testing.T) {
	h := tapEmbedURL(t, Config{APIKey: "test-key", Headers: map[string]string{"X-Custom": "value"}}).header
	if h.Get("Authorization") != "Bearer test-key" || h.Get("X-Custom") != "value" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embeddingModel > should construct an embedding model with correct configuration
func TestTSPortAlibabaEmbeddingModelConfig(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).EmbeddingModel("text-embedding-v3")
	if err != nil || m.ModelID() != "text-embedding-v3" || m.Provider() != "alibaba.embedding" {
		t.Fatalf("model = %v %v err = %v", m.ModelID(), m.Provider(), err)
	}
}

func tapVideoReq(t *testing.T, cfg Config, modelID string) tapReq {
	t.Helper()
	rt := newTapRT()
	cfg.HTTPClient = tapClient(rt)
	if cfg.APIKey == "" {
		cfg.APIKey = "k"
	}
	tapVideoStart(t, New(cfg), modelID)
	return rt.next(t)
}

const tapVideoPath = "/api/v1/services/aigc/video-generation/video-synthesis"

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > video > should construct a video model with correct provider
func TestTSPortAlibabaVideoProvider(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("wan2.6-t2v")
	if err != nil || m.ModelID() != "wan2.6-t2v" || m.Provider() != "alibaba.video" {
		t.Fatalf("model = %v %v err = %v", m.ModelID(), m.Provider(), err)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > video > should use default videoBaseURL
func TestTSPortAlibabaVideoDefaultBaseURL(t *testing.T) {
	if got := tapVideoReq(t, Config{}, "wan2.6-t2v").url; got != "https://dashscope-intl.aliyuncs.com"+tapVideoPath {
		t.Fatalf("url = %s", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > video > should use custom videoBaseURL
func TestTSPortAlibabaVideoCustomBaseURL(t *testing.T) {
	if got := tapVideoReq(t, Config{VideoBaseURL: "https://dashscope.aliyuncs.com"}, "wan2.6-t2v").url; got != "https://dashscope.aliyuncs.com"+tapVideoPath {
		t.Fatalf("url = %s", got)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > video > should pass custom fetch to video model
func TestTSPortAlibabaVideoCustomFetch(t *testing.T) {
	// The recording transport is the custom fetch: the request reaches it.
	if got := tapVideoReq(t, Config{}, "wan2.6-t2v").url; got == "" {
		t.Fatal("custom transport saw no request")
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > video > should pass headers function to video model
func TestTSPortAlibabaVideoHeaders(t *testing.T) {
	h := tapVideoReq(t, Config{APIKey: "test-key", Headers: map[string]string{"X-Custom": "value"}}, "wan2.6-t2v").header
	if h.Get("Authorization") != "Bearer test-key" || h.Get("X-Custom") != "value" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > videoModel > should construct a video model with correct configuration
func TestTSPortAlibabaVideoModelConfig(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("wan2.6-i2v-flash")
	if err != nil || m.ModelID() != "wan2.6-i2v-flash" || m.Provider() != "alibaba.video" {
		t.Fatalf("model = %v %v err = %v", m.ModelID(), m.Provider(), err)
	}
}

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > videoModel > should use the same videoBaseURL as video()
func TestTSPortAlibabaVideoModelSameBaseURL(t *testing.T) {
	if got := tapVideoReq(t, Config{VideoBaseURL: "https://custom-video.example.com"}, "wan2.6-r2v").url; got != "https://custom-video.example.com"+tapVideoPath {
		t.Fatalf("url = %s", got)
	}
}
