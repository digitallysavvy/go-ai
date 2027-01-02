package minimax

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// headerServer answers every request with a MiniMax chat message, a video
// task or a succeeded status, and records the request headers.
type tsHeaderServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	headers []http.Header
	paths   []string
}

func newTSHeaderServer(t *testing.T) *tsHeaderServer {
	t.Helper()
	s := &tsHeaderServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		s.mu.Lock()
		s.headers = append(s.headers, r.Header.Clone())
		s.paths = append(s.paths, r.URL.EscapedPath())
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/v2/video_generation"):
			_, _ = io.WriteString(w, `{"task_id":"task-123"}`)
		case strings.Contains(r.URL.Path, "/v2/query/video_generation/"):
			_, _ = io.WriteString(w, minimaxSucceededResponse())
		default:
			_, _ = io.WriteString(w, m31JSONBody)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *tsHeaderServer) header(t *testing.T, i int) http.Header {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.headers) {
		t.Fatalf("no request #%d (have %d)", i, len(s.headers))
	}
	return s.headers[i]
}

func tsChatOnce(t *testing.T, p *Provider, modelID string) {
	t.Helper()
	m, err := p.LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	maxTokens := 16
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: m31Prompt(m31Text("Hello")), MaxTokens: &maxTokens}); err != nil {
		t.Fatal(err)
	}
}

func tsVideoStart(t *testing.T, p *Provider) *provider.VideoModelV3OperationStartResult {
	t.Helper()
	m, err := p.VideoModel("MiniMax-H3")
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.(provider.VideoModelStarter).DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: *minimaxDefaultCallOptions(map[string]interface{}{})})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > createMiniMax > should create a MiniMaxProvider instance with default options
func TestTSPortProviderDefaultOptionsResolveKeyFromEnv(t *testing.T) {
	t.Setenv("MINIMAX_API_KEY", "env-key-value")
	s := newTSHeaderServer(t)
	tsChatOnce(t, New(Config{BaseURL: s.srv.URL}), "minimax-m3")
	if got := s.header(t, 0).Get("x-api-key"); got != "env-key-value" {
		t.Fatalf("x-api-key = %q, want the MINIMAX_API_KEY value", got)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > createMiniMax > should create a MiniMaxProvider instance with custom options
func TestTSPortProviderCustomOptions(t *testing.T) {
	t.Setenv("MINIMAX_API_KEY", "env-key-value")
	s := newTSHeaderServer(t)
	tsChatOnce(t, New(Config{APIKey: "custom-key", BaseURL: s.srv.URL, Headers: map[string]string{"Custom-Header": "value"}}), "minimax-m3")
	h := s.header(t, 0)
	if h.Get("x-api-key") != "custom-key" || h.Get("Custom-Header") != "value" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > createMiniMax > should construct the model with the Anthropic-compatible config
func TestTSPortProviderAnthropicCompatibleConfig(t *testing.T) {
	p := New(Config{APIKey: "mock-api-key"})
	m, err := p.LanguageModel("minimax-m3")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "minimax-m3" || m.Provider() != "minimax.messages" || p.anthropicConfig.BaseURL != "https://api.minimax.io/anthropic/v1" {
		t.Fatalf("model %q provider %q baseURL %q", m.ModelID(), m.Provider(), p.anthropicConfig.BaseURL)
	}
	s := newTSHeaderServer(t)
	tsChatOnce(t, New(Config{APIKey: "mock-api-key", BaseURL: s.srv.URL}), "minimax-m3")
	if h := s.header(t, 0); h.Get("x-api-key") != "mock-api-key" || h.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > languageModel > should construct a language model
func TestTSPortProviderLanguageModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("minimax-m2.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*LanguageModel); !ok || m.Provider() != "minimax.messages" || m.ModelID() != "minimax-m2.5" {
		t.Fatalf("model = %T %q %q", m, m.Provider(), m.ModelID())
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > chat > should construct a chat model
func TestTSPortProviderChat(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ChatModel("minimax-m2.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*LanguageModel); !ok || m.Provider() != "minimax.messages" || m.ModelID() != "minimax-m2.1" {
		t.Fatalf("model = %T %q %q", m, m.Provider(), m.ModelID())
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should construct a video model with the video provider id
func TestTSPortProviderVideoProviderID(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("MiniMax-H3")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*VideoModel); !ok || m.ModelID() != "MiniMax-H3" || m.Provider() != "minimax.video" {
		t.Fatalf("model = %T %q %q", m, m.ModelID(), m.Provider())
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should use the default video base URL, which has no version suffix
func TestTSPortProviderVideoDefaultBaseURL(t *testing.T) {
	if got := New(Config{APIKey: "k"}).videoBaseURL; got != "https://api.minimax.io" {
		t.Fatalf("video base URL = %q", got)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should use a custom videoBaseURL
func TestTSPortProviderVideoCustomBaseURL(t *testing.T) {
	if got := New(Config{APIKey: "k", VideoBaseURL: "https://api.minimaxi.com"}).videoBaseURL; got != "https://api.minimaxi.com" {
		t.Fatalf("video base URL = %q", got)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should not derive the video base URL from the chat baseURL
func TestTSPortProviderVideoBaseURLNotFromChat(t *testing.T) {
	if got := New(Config{APIKey: "k", BaseURL: "https://custom.url/anthropic/v1"}).videoBaseURL; got != "https://api.minimax.io" {
		t.Fatalf("video base URL = %q", got)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should send a bearer token rather than the Anthropic x-api-key header
func TestTSPortProviderVideoBearerToken(t *testing.T) {
	s := newTSHeaderServer(t)
	tsVideoStart(t, New(Config{APIKey: "test-key", VideoBaseURL: s.srv.URL}))
	h := s.header(t, 0)
	if h.Get("Authorization") != "Bearer test-key" || !strings.Contains(h.Get("User-Agent"), "ai-sdk-minimax/") {
		t.Fatalf("headers = %v", h)
	}
	if h.Get("x-api-key") != "" || h.Get("anthropic-version") != "" {
		t.Fatalf("Anthropic headers on a video request: %v", h)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should merge custom headers into the video headers
func TestTSPortProviderVideoMergesCustomHeaders(t *testing.T) {
	s := newTSHeaderServer(t)
	tsVideoStart(t, New(Config{APIKey: "test-key", VideoBaseURL: s.srv.URL, Headers: map[string]string{"Custom-Header": "value"}}))
	if h := s.header(t, 0); h.Get("Authorization") != "Bearer test-key" || h.Get("custom-header") != "value" {
		t.Fatalf("headers = %v", h)
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > video > should pass a custom fetch to the video model
func TestTSPortProviderVideoUsesCustomHTTPClient(t *testing.T) {
	s := newTSHeaderServer(t)
	var used int
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		used++
		return http.DefaultTransport.RoundTrip(r)
	})}
	tsVideoStart(t, New(Config{APIKey: "k", VideoBaseURL: s.srv.URL, HTTPClient: client}))
	if used != 1 {
		t.Fatalf("custom client used %d times, want 1", used)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > image > should construct an image model through both factory methods
func TestTSPortProviderImageFactories(t *testing.T) {
	p := New(Config{APIKey: "k"})
	a, errA := p.Image("MiniMax-H3-Image")
	b, errB := p.ImageModel("MiniMax-H3-Image-Highspeed")
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	for _, m := range []provider.ImageModel{a, b} {
		files, masks := m.(interface{ SupportsFileInputs() *bool }).SupportsFileInputs(), m.(interface{ SupportsMaskInputs() *bool }).SupportsMaskInputs()
		if m.Provider() != "minimax.image" || m.SpecificationVersion() != "v4" || files == nil || !*files || masks == nil || *masks {
			t.Errorf("%q: provider %q spec %q files %v masks %v", m.ModelID(), m.Provider(), m.SpecificationVersion(), files, masks)
		}
	}
}

// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > unsupported model types > should throw NoSuchModelError for embeddingModel
// TS: packages/minimax/src/minimax-provider.test.ts :: MiniMaxProvider > unsupported model types > should throw NoSuchModelError for textEmbeddingModel
func TestTSPortProviderEmbeddingModelIsNoSuchModel(t *testing.T) {
	_, err := New(Config{APIKey: "k"}).EmbeddingModel("foo")
	var noSuch *providererrors.NoSuchModelError
	if !errors.As(err, &noSuch) {
		t.Fatalf("err = %v, want NoSuchModelError", err)
	}
}

// TS: packages/minimax/src/minimax-video-model.test.ts :: MiniMaxVideoModel > should leave the generic webhook hook undefined
func TestTSPortVideoModelHasNoWebhookHook(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("MiniMax-H3")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(provider.VideoModelWebhookHandler); ok {
		t.Fatal("MiniMax video model implements the generic webhook hook")
	}
}

// TS: packages/minimax/src/minimax-video-model.test.ts :: MiniMaxVideoModel > doStart / doStatus > should preserve the $taskId task ID as a URL path segment
func TestTSPortVideoStatusKeepsDotTaskIDAsPathSegment(t *testing.T) {
	for _, tc := range []struct{ taskID, encoded string }{{".", "%252E"}, {"..", "%252E%252E"}} {
		s := newTSHeaderServer(t)
		m, err := New(Config{APIKey: "k", VideoBaseURL: s.srv.URL}).VideoModel("MiniMax-H3")
		if err != nil {
			t.Fatal(err)
		}
		op := []byte(`{"taskId":"` + tc.taskID + `","resolvedInputs":{"imageCount":0,"referenceVideoIndices":[]}}`)
		if _, err := m.(provider.VideoModelStatusChecker).DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: op}); err != nil {
			t.Fatalf("%q: %v", tc.taskID, err)
		}
		s.mu.Lock()
		got := append([]string(nil), s.paths...)
		s.mu.Unlock()
		if want := []string{"/v2/query/video_generation/" + tc.encoded}; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: paths = %v, want %v", tc.taskID, got, want)
		}
	}
}

// TS: packages/minimax/src/minimax-video-model.test.ts :: MiniMaxVideoModel > doStart / doStatus > should propagate abort errors from %s
func TestTSPortVideoAbortErrorsPropagate(t *testing.T) {
	// A handler that waits for the client to give up (watchdog 5s).
	newWaiting := func(t *testing.T, cancel context.CancelFunc) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body) // the server notices a closed connection only after the body is read
			cancel()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	for _, method := range []string{"start", "status"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			srv := newWaiting(t, cancel)
			m, err := New(Config{APIKey: "k", VideoBaseURL: srv.URL}).VideoModel("MiniMax-H3")
			if err != nil {
				t.Fatal(err)
			}
			if method == "start" {
				_, err = m.(provider.VideoModelStarter).DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: *minimaxDefaultCallOptions(map[string]interface{}{})})
			} else {
				op := []byte(`{"taskId":"task-123","resolvedInputs":{"imageCount":0,"referenceVideoIndices":[]}}`)
				_, err = m.(provider.VideoModelStatusChecker).DoStatus(ctx, &provider.VideoModelV3StatusOptions{Operation: op})
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		})
	}
}

// TS: packages/minimax/src/minimax-chat-language-model.test.ts :: MiniMax M3.1 Flash media input > keeps media separate across concurrent calls on the same model
func TestTSPortM31MediaSeparateAcrossConcurrentCalls(t *testing.T) {
	s := newM31Server(t, false)
	m, err := s.provider().LanguageModel("minimax-m3.1-flash")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{"first", "second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			maxTokens := 1000
			_, errs[i] = m.DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt:    m31Prompt(m31Text("Describe."), m31File("video/mp4", types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"minimax": id}}, nil)),
				MaxTokens: &maxTokens,
			})
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("concurrent calls did not finish")
	}
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var urls []string
	for i := 0; i < s.calls(); i++ {
		block := s.body(t, i)["messages"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})[1].(map[string]interface{})
		urls = append(urls, block["source"].(map[string]interface{})["url"].(string))
	}
	sort.Strings(urls)
	if !reflect.DeepEqual(urls, []string{"mm_file://first", "mm_file://second"}) {
		t.Fatalf("urls = %v", urls)
	}
}

func tsRestoredM31(t *testing.T, s *m31Server) provider.LanguageModel {
	t.Helper()
	m, err := s.provider().LanguageModel("minimax-m3.1-flash")
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := provider.SerializeModel(m)
	if err != nil {
		t.Fatal(err)
	}
	if serialized.Provider != "minimax.messages" || serialized.ModelID != "minimax-m3.1-flash" {
		t.Fatalf("serialized = %+v", serialized)
	}
	if _, has := serialized.Config["apiKey"]; has {
		t.Fatalf("credentials serialized: %v", serialized.Config)
	}
	t.Setenv("MINIMAX_API_KEY", "restored-key")
	restored, err := provider.DeserializeModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	return restored
}

// TS: packages/minimax/src/minimax-chat-language-model.test.ts :: MiniMax M3.1 Flash media input > preserves media conversion after workflow serialization
func TestTSPortM31MediaConversionAfterSerialization(t *testing.T) {
	s := newM31Server(t, false)
	restored := tsRestoredM31(t, s)
	maxTokens := 1000
	if _, err := restored.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:    m31Prompt(m31File("video/mp4", types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"minimax": "123"}}, map[string]interface{}{"minimax": map[string]interface{}{"fps": 1}})),
		MaxTokens: &maxTokens,
	}); err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"type": "video", "source": map[string]interface{}{"type": "url", "url": "mm_file://123", "fps": float64(1)}}}
	if got := s.body(t, 0)["messages"].([]interface{})[0].(map[string]interface{})["content"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("content = %#v", got)
	}
	if got := s.headers[0].Get("x-api-key"); got != "restored-key" {
		t.Fatalf("x-api-key = %q", got)
	}
}

// TS: packages/minimax/src/minimax-chat-language-model.test.ts :: MiniMax reasoning > M3.1 Flash top-level reasoning > preserves MiniMax reasoning handling after workflow serialization
func TestTSPortM31ReasoningAfterSerialization(t *testing.T) {
	s := newM31Server(t, false)
	restored := tsRestoredM31(t, s)
	maxTokens := 1000
	if _, err := restored.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: m31Prompt(m31Text("Hello")), MaxTokens: &maxTokens, Reasoning: levelPtr(types.ReasoningHigh),
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.body(t, 0)["output_config"]; !reflect.DeepEqual(got, map[string]interface{}{"effort": "high"}) {
		t.Fatalf("output_config = %#v", got)
	}
}
