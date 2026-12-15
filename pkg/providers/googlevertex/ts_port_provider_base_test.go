package googlevertex

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go has one provider entry point (New / CreateGoogleVertex) for what TS splits
// into google-vertex-provider-base plus node and edge wrappers. The TS base
// tests assert, through vi.mock of the model classes, the config object each
// model constructor receives. The observable Go equivalent is the request each
// model sends (URL, headers) and the Provider() name, so these ports drive one
// request per model against a recording transport.

type tsvbTransport struct {
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	respond func(r *http.Request) string
}

func (tr *tsvbTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
	}
	tr.mu.Lock()
	tr.reqs = append(tr.reqs, r.Clone(context.Background()))
	tr.bodies = append(tr.bodies, body)
	tr.mu.Unlock()
	payload := `{}`
	switch {
	case tr.respond != nil:
		payload = tr.respond(r)
	case strings.Contains(r.URL.Path, ":generateContent"):
		payload = `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`
	case strings.Contains(r.URL.Path, ":predictLongRunning"):
		payload = `{"name":"operations/x","done":false}`
	case strings.Contains(r.URL.Path, ":predict"):
		payload = `{"predictions":[{"embeddings":{"values":[1],"statistics":{"token_count":1}}}]}`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
}

func (tr *tsvbTransport) url(t *testing.T) string {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.reqs) == 0 {
		t.Fatal("no request was sent")
	}
	return tr.reqs[0].URL.String()
}

// tsvbProvider builds a provider over a recording transport. Environment
// settings the TS test deletes (GOOGLE_VERTEX_API_KEY) are cleared.
func tsvbProvider(t *testing.T, cfg Config) (*Provider, *tsvbTransport) {
	t.Helper()
	t.Setenv("GOOGLE_VERTEX_API_KEY", "")
	t.Setenv("GOOGLE_VERTEX_PROJECT", "")
	t.Setenv("GOOGLE_VERTEX_LOCATION", "")
	tr := &tsvbTransport{}
	cfg.HTTPClient = &http.Client{Transport: tr}
	if cfg.APIKey == "" && cfg.AccessToken == "" && cfg.AuthToken == nil && cfg.TokenSource == nil {
		cfg.AccessToken = "test-token"
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p, tr
}

func tsvbCallLanguage(t *testing.T, m provider.LanguageModel) {
	t.Helper()
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
}

func tsvbCallEmbedding(t *testing.T, m provider.EmbeddingModel) {
	t.Helper()
	if _, err := m.DoEmbed(context.Background(), "hi", nil); err != nil {
		t.Fatalf("DoEmbed: %v", err)
	}
}

// The image, video and speech models are exercised only far enough to send
// the request; the canned response need not parse for a URL assertion.
func tsvbCallImage(m provider.ImageModel) {
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
}

func tsvbCallVideo(t *testing.T, m provider.VideoModelV3) {
	t.Helper()
	vm, ok := m.(*VideoModel)
	if !ok {
		t.Fatalf("video model type = %T", m)
	}
	if _, err := vm.DoStart(context.Background(), &provider.VideoModelV3StartOptions{
		VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "a rocket", N: 1},
	}); err != nil {
		t.Fatalf("DoStart: %v", err)
	}
}

const tsvbProj = "https://test-location-aiplatform.googleapis.com/v1beta1/projects/test-project/locations/test-location/publishers/google"

func tsvbConfig() Config { return Config{Project: "test-project", Location: "test-location"} }

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a language model with default settings
//
// TS asserts generateId is a function on the mocked constructor config; that
// is constructor wiring and is not asserted. Provider name, base URL and the
// auth header function (here: the resolved bearer token) are.
func TestTSPortProviderBaseLanguageDefaultSettings(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.LanguageModel("test-model-id")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), tsvbProj+"/models/test-model-id:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	if got := tr.reqs[0].Header.Get("Authorization"); got != "Bearer test-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should configure the tool result download size limit
//
// The TS assertion is the mocked constructor's downloadToolResultFiles
// {maxBytes, supportsGoogleCloudStorageUrls, fetch}. Observed instead: a
// tool-result data: URL of 8 MiB (above the 7 MiB default) downloads under a
// 20 MiB limit and is rejected under the default; gs:// URLs are forwarded
// (supportsGoogleCloudStorageUrls). The fetch field is not asserted.
func TestTSPortProviderBaseToolResultDownloadLimit(t *testing.T) {
	raw := bytes.Repeat([]byte{0x42}, 8*1024*1024)
	prompt := func(url string) types.Prompt {
		return types.Prompt{Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
				ToolCallID: "c1", ToolName: "get-image",
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
					types.FileContentBlock{URL: url, MediaType: "image/png"}}},
			}}},
		}}
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)

	cfg := tsvbConfig()
	cfg.ToolResultDownloads = ToolResultDownloadsConfig{MaxBytes: 20 * 1024 * 1024}
	p, tr := tsvbProvider(t, cfg)
	m, _ := p.LanguageModel("test-model-id")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt(dataURL)}); err != nil {
		t.Fatalf("20 MiB limit rejected an 8 MiB file: %v", err)
	}
	if !bytes.Contains(tr.bodies[0], []byte(base64.StdEncoding.EncodeToString(raw[:60]))) {
		t.Fatal("request body does not carry the downloaded file inline")
	}

	p2, tr2 := tsvbProvider(t, tsvbConfig())
	m2, _ := p2.LanguageModel("test-model-id")
	if _, err := m2.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt(dataURL)}); err == nil {
		t.Fatal("default 7 MiB limit accepted an 8 MiB file")
	}
	if len(tr2.reqs) != 0 {
		t.Fatalf("a request was sent although the download failed")
	}

	// supportsGoogleCloudStorageUrls: on a Gemini 3 model gs:// is not
	// downloaded and is sent as written.
	m2, _ = p2.LanguageModel("gemini-3-pro-preview")
	if _, err := m2.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt("gs://bucket/o.png")}); err != nil {
		t.Fatalf("gs:// tool result: %v", err)
	}
	if !bytes.Contains(tr2.bodies[0], []byte("gs://bucket/o.png")) {
		t.Fatalf("gs:// URL not forwarded: %s", tr2.bodies[0])
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create an interactions model targeting the location-scoped interactions resource
func TestTSPortProviderBaseInteractionsURL(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.Interactions("gemini-omni-flash-preview")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.interactions" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	want := "https://test-location-aiplatform.googleapis.com/v1beta1/projects/test-project/locations/test-location/interactions"
	if got := tr.url(t); got != want {
		t.Fatalf("URL = %s, want %s (no /publishers/google suffix)", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should throw for interactions models when an Express Mode API key is set
func TestTSPortProviderBaseInteractionsRejectExpress(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_API_KEY", "test-api-key")
	p, err := New(Config{Project: "test-project", Location: "test-location"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Interactions("gemini-omni-flash-preview")
	if err == nil || !strings.Contains(err.Error(), "do not support Express Mode API keys") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create an embedding model with correct settings
func TestTSPortProviderBaseEmbeddingSettings(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.EmbeddingModel("test-embedding-model")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.embedding" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallEmbedding(t, m)
	if got, want := tr.url(t), tsvbProj+"/models/test-embedding-model:predict"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	if tr.reqs[0].Header.Get("Authorization") != "Bearer test-token" {
		t.Fatalf("Authorization = %q", tr.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a speech model with correct settings
func TestTSPortProviderBaseSpeechSettings(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.Speech("gemini-2.5-flash-tts")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.speech" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	_, _ = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hello"})
	if got, want := tr.url(t), tsvbProj+"/models/gemini-2.5-flash-tts:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	if tr.reqs[0].Header.Get("Authorization") != "Bearer test-token" {
		t.Fatalf("Authorization = %q", tr.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a speech model via speechModel()
func TestTSPortProviderBaseSpeechModelMethod(t *testing.T) {
	p, _ := tsvbProvider(t, tsvbConfig())
	m, err := p.SpeechModel("gemini-2.5-pro-tts")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.speech" || m.ModelID() != "gemini-2.5-pro-tts" {
		t.Fatalf("Provider/ModelID = %q/%q", m.Provider(), m.ModelID())
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should route chirp speech models to the Cloud Text-to-Speech model
func TestTSPortProviderBaseChirpRoutesToCloudTTS(t *testing.T) {
	p, _ := tsvbProvider(t, tsvbConfig())
	m, err := p.Speech("chirp-3-hd")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*CloudTTSSpeechModel); !ok {
		t.Fatalf("chirp-3-hd model type = %T, want *CloudTTSSpeechModel (not the Gemini speech model)", m)
	}
	if m.Provider() != "google.vertex.speech" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should throw for chirp speech models when an Express Mode API key is set
func TestTSPortProviderBaseChirpRejectsExpress(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_API_KEY", "test-api-key")
	p, err := New(Config{Project: "test-project", Location: "test-location"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Speech("chirp-3-hd")
	want := "Google Vertex Chirp speech models do not support Express Mode API keys. Use standard Google Cloud credentials instead."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should keep routing gemini speech models to the Gemini speech model
func TestTSPortProviderBaseGeminiSpeechRouting(t *testing.T) {
	p, _ := tsvbProvider(t, tsvbConfig())
	m, err := p.SpeechModel("gemini-2.5-flash-tts")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*CloudTTSSpeechModel); ok {
		t.Fatal("gemini speech model was routed to Cloud Text-to-Speech")
	}
	if m.Provider() != "google.vertex.speech" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a transcription model with correct settings
//
// TS asserts project and location on the constructor config; observed here in
// the request URL of the chirp (Speech-to-Text v2) transcription call.
func TestTSPortProviderBaseTranscriptionSettings(t *testing.T) {
	cfg := Config{Project: "test-project", Location: "us-central1"}
	p, tr := tsvbProvider(t, cfg)
	m, err := p.TranscriptionModel("chirp_2")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.transcription" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	_, _ = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"})
	got := tr.url(t)
	if !strings.Contains(got, "projects/test-project/locations/us-central1") {
		t.Fatalf("URL = %s lacks project/location", got)
	}
	if tr.reqs[0].Header.Get("Authorization") != "Bearer test-token" {
		t.Fatalf("Authorization = %q", tr.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a transcription model via transcriptionModel()
func TestTSPortProviderBaseTranscriptionModelMethod(t *testing.T) {
	p, _ := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1"})
	m, err := p.TranscriptionModel("chirp_3")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.transcription" || m.ModelID() != "chirp_3" {
		t.Fatalf("Provider/ModelID = %q/%q", m.Provider(), m.ModelID())
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should reject Express Mode for transcription models
func TestTSPortProviderBaseTranscriptionRejectsExpress(t *testing.T) {
	p, _ := tsvbProvider(t, Config{APIKey: "test-api-key"})
	_, err := p.TranscriptionModel("chirp_3")
	want := "Google Vertex transcription models do not support Express Mode API keys. Use standard Google Cloud credentials instead."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should pass custom headers to the model constructor
//
// TS only checks that the constructor receives a headers function. Observed
// here: the custom header reaches the request.
func TestTSPortProviderBaseCustomHeaders(t *testing.T) {
	cfg := tsvbConfig()
	cfg.Headers = map[string]string{"Custom-Header": "custom-value"}
	p, tr := tsvbProvider(t, cfg)
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	tr.url(t)
	if got := tr.reqs[0].Header.Get("Custom-Header"); got != "custom-value" {
		t.Fatalf("Custom-Header = %q", got)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should pass custom generateId function to the model constructor
//
// Observed: the custom id generator names a tool call that has no id.
func TestTSPortProviderBaseCustomGenerateID(t *testing.T) {
	cfg := tsvbConfig()
	cfg.GenerateID = func() string { return "custom-id" }
	p, tr := tsvbProvider(t, cfg)
	tr.respond = func(*http.Request) string {
		return `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"get","args":{}}}]},"finishReason":"STOP"}]}`
	}
	m, _ := p.LanguageModel("test-model-id")
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "custom-id" {
		t.Fatalf("tool calls = %#v, want one with ID custom-id", res.ToolCalls)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use languageModel method to create a model
func TestTSPortProviderBaseLanguageModelMethod(t *testing.T) {
	p, _ := tsvbProvider(t, tsvbConfig())
	m, err := p.LanguageModel("test-model-id")
	if err != nil || m == nil || m.ModelID() != "test-model-id" {
		t.Fatalf("model = %v, err = %v", m, err)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use custom baseURL when provided
func TestTSPortProviderBaseCustomBaseURL(t *testing.T) {
	cfg := tsvbConfig()
	cfg.BaseURL = "https://custom-endpoint.example.com"
	p, tr := tsvbProvider(t, cfg)
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), "https://custom-endpoint.example.com/models/test-model-id:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use a tuned model endpoints/ id with no publishers/google suffix
func TestTSPortProviderBaseTunedModelURL(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.LanguageModel("endpoints/1234567890")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallLanguage(t, m)
	want := "https://test-location-aiplatform.googleapis.com/v1beta1/projects/test-project/locations/test-location/endpoints/1234567890:generateContent"
	if got := tr.url(t); got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should leave base model ids and the publishers/google base URL unchanged
func TestTSPortProviderBaseBaseModelURLUnchanged(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, _ := p.LanguageModel("gemini-2.5-pro")
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), tsvbProj+"/models/gemini-2.5-pro:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should respect a custom baseURL for tuned model endpoints/ ids
func TestTSPortProviderBaseCustomBaseURLForTunedModel(t *testing.T) {
	cfg := tsvbConfig()
	cfg.BaseURL = "https://custom-endpoint.example.com"
	p, tr := tsvbProvider(t, cfg)
	m, err := p.LanguageModel("endpoints/1234567890")
	if err != nil {
		t.Fatal(err)
	}
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), "https://custom-endpoint.example.com/endpoints/1234567890:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should reject Express Mode for tuned models
func TestTSPortProviderBaseTunedModelRejectsExpress(t *testing.T) {
	p, _ := tsvbProvider(t, Config{APIKey: "test-api-key"})
	_, err := p.LanguageModel("endpoints/1234567890")
	want := "Google Vertex tuned models do not support Express Mode API keys. Use standard Google Cloud credentials instead."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create an image model with default settings
func TestTSPortProviderBaseImageDefaultSettings(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.ImageModel("gemini-2.5-flash-image")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.image" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallImage(m)
	if got, want := tr.url(t), tsvbProj+"/models/gemini-2.5-flash-image:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
	if tr.reqs[0].Header.Get("Authorization") != "Bearer test-token" {
		t.Fatalf("Authorization = %q", tr.reqs[0].Header.Get("Authorization"))
	}
}

const tsvbGlobal = "https://aiplatform.googleapis.com/v1beta1/projects/test-project/locations/global/publishers/google"

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use correct URL for global region
func TestTSPortProviderBaseGlobalLanguageURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "global"})
	m, _ := p.LanguageModel("test-model-id")
	if m.Provider() != "google.vertex.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), tsvbGlobal+"/models/test-model-id:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use correct URL for global region with embedding model
func TestTSPortProviderBaseGlobalEmbeddingURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "global"})
	m, _ := p.EmbeddingModel("test-embedding-model")
	tsvbCallEmbedding(t, m)
	if got, want := tr.url(t), tsvbGlobal+"/models/test-embedding-model:predict"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use correct URL for global region with image model
func TestTSPortProviderBaseGlobalImageURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "global"})
	m, _ := p.ImageModel("gemini-2.5-flash-image")
	tsvbCallImage(m)
	if got, want := tr.url(t), tsvbGlobal+"/models/gemini-2.5-flash-image:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should expose tools
func TestTSPortProviderBaseExposesTools(t *testing.T) {
	for name, tool := range map[string]types.Tool{
		"googleSearch":  GoogleSearchTool(),
		"urlContext":    UrlContextTool(),
		"codeExecution": CodeExecutionTool(),
	} {
		if tool.Name == "" {
			t.Errorf("%s: tool has no name: %#v", name, tool)
		}
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use region-prefixed URL for non-global regions
func TestTSPortProviderBaseRegionPrefixedURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1"})
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	want := "https://us-central1-aiplatform.googleapis.com/v1beta1/projects/test-project/locations/us-central1/publishers/google/models/test-model-id:generateContent"
	if got := tr.url(t); got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use multi-region REP URL for us location
//
// The TS inline snapshot also pins downloadToolResultFiles maxBytes 7340032
// (7 MiB, covered by TestVertexToolResultDownloadMaxBytes_Default and the
// download-limit port above) and mock-function shapes, which are not asserted.
func TestTSPortProviderBaseMultiRegionUS(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us"})
	m, _ := p.LanguageModel("test-model-id")
	if m.Provider() != "google.vertex.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallLanguage(t, m)
	want := "https://aiplatform.us.rep.googleapis.com/v1beta1/projects/test-project/locations/us/publishers/google/models/test-model-id:generateContent"
	if got := tr.url(t); got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use multi-region REP URL for eu location
func TestTSPortProviderBaseMultiRegionEU(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "eu"})
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	want := "https://aiplatform.eu.rep.googleapis.com/v1beta1/projects/test-project/locations/eu/publishers/google/models/test-model-id:generateContent"
	if got := tr.url(t); got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use express mode base URL when apiKey is provided
func TestTSPortProviderBaseExpressModeBaseURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{APIKey: "test-api-key"})
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	if got, want := tr.url(t), "https://aiplatform.googleapis.com/v1/publishers/google/models/test-model-id:generateContent"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should add API key as query parameter via custom fetch
//
// The TS title says query parameter but the assertion is the x-goog-api-key
// header on the forwarded request; that is what is asserted here, plus that
// no bearer token is sent in Express Mode.
func TestTSPortProviderBaseExpressModeAPIKeyHeader(t *testing.T) {
	p, tr := tsvbProvider(t, Config{APIKey: "test-api-key"})
	m, _ := p.LanguageModel("test-model-id")
	tsvbCallLanguage(t, m)
	tr.url(t)
	r := tr.reqs[0]
	if got := r.Header.Get("x-goog-api-key"); got != "test-api-key" {
		t.Fatalf("x-goog-api-key = %q", got)
	}
	if r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
		t.Fatalf("Authorization = %q, query = %q, want neither", r.Header.Get("Authorization"), r.URL.RawQuery)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should create a video model with default settings
func TestTSPortProviderBaseVideoDefaultSettings(t *testing.T) {
	p, tr := tsvbProvider(t, tsvbConfig())
	m, err := p.VideoModel("veo-2.0-generate-001")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "google.vertex.video" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	tsvbCallVideo(t, m)
	if got, want := tr.url(t), tsvbProj+"/models/veo-2.0-generate-001:predictLongRunning"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use correct URL for global region with video model
func TestTSPortProviderBaseGlobalVideoURL(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "global"})
	m, _ := p.VideoModel("veo-3.0-generate-001")
	tsvbCallVideo(t, m)
	if got, want := tr.url(t), tsvbGlobal+"/models/veo-3.0-generate-001:predictLongRunning"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}

// TS: packages/google-vertex/src/google-vertex-provider-base.test.ts :: google-vertex-provider-base > should use custom baseURL for video model when provided
func TestTSPortProviderBaseCustomBaseURLVideo(t *testing.T) {
	cfg := tsvbConfig()
	cfg.BaseURL = "https://custom-endpoint.example.com"
	p, tr := tsvbProvider(t, cfg)
	m, _ := p.VideoModel("veo-2.0-generate-001")
	tsvbCallVideo(t, m)
	if got, want := tr.url(t), "https://custom-endpoint.example.com/models/veo-2.0-generate-001:predictLongRunning"; got != want {
		t.Fatalf("URL = %s, want %s", got, want)
	}
}
