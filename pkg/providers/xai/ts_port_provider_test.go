package xai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Ports of packages/xai/src/xai-provider.test.ts. TS asserts the constructor
// arguments of vi.mock'ed model classes (provider name, baseURL, headers());
// Go has no constructor-call spy, so each case asserts the request the model
// built by the provider actually sends: its URL, headers and model id.

// tsXAICapture runs call against a provider whose transport records the
// request and fails it.
func tsXAICapture(t *testing.T, cfg Config, call func(p *Provider)) (*http.Request, string) {
	t.Helper()
	var got *http.Request
	var body string
	cfg.HTTPClient = &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		got = r
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		return nil, errors.New("recorded")
	})}
	call(New(cfg))
	if got == nil {
		t.Fatal("no request was sent")
	}
	return got, body
}

func tsXAICallResponses(p *Provider, id string) {
	m, _ := p.LanguageModel(id)
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
}
func tsXAICallImage(p *Provider, id string) {
	m, _ := p.ImageModel(id)
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p"})
}
func tsXAICallVideo(p *Provider, id string) {
	m, _ := p.VideoModel(id)
	_, _ = m.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{Prompt: "p"})
}
func tsXAICallSpeech(p *Provider) {
	m, _ := p.SpeechModel("")
	_, _ = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hello"})
}
func tsXAICallTranscription(p *Provider, id string) {
	m, _ := p.TranscriptionModel(id)
	_, _ = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("audio"), MimeType: "audio/wav"})
}

func tsXAIWantHeaders(t *testing.T, r *http.Request, key string) {
	t.Helper()
	for k, want := range map[string]string{
		"Authorization": "Bearer " + key,
		"Custom-Header": "test-value",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	// TS asserts user-agent 'ai-sdk-xai/0.0.0-test' (VERSION mocked). Go
	// appends its runtime tag ("go/<toolchain>"), so the provider tag is
	// checked as the leading token.
	if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "ai-sdk-xai/"+version.Version) {
		t.Errorf("User-Agent = %q, want it to start with ai-sdk-xai/%s", got, version.Version)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > createXAI > should create an XAIProvider instance with default options
func TestTSPortXAIProviderDefaultOptions(t *testing.T) {
	// TS: loadApiKey called with apiKey undefined, environmentVariableName
	// XAI_API_KEY, description 'xAI API key'. Go: the key comes from the
	// XAI_API_KEY variable, and its absence fails with a LoadAPIKeyError
	// naming both.
	t.Setenv("XAI_API_KEY", "env"+"-FAKE-key")
	r, _ := tsXAICapture(t, Config{}, func(p *Provider) { tsXAICallResponses(p, "model-id") })
	if got := r.Header.Get("Authorization"); got != "Bearer env-FAKE-key" {
		t.Errorf("Authorization = %q, want the XAI_API_KEY value", got)
	}
	if got, want := r.URL.String(), "https://api.x.ai/v1/responses"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}

	t.Setenv("XAI_API_KEY", "")
	p := New(Config{})
	m, _ := p.LanguageModel("model-id")
	_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var lk *providererrors.LoadAPIKeyError
	if !errors.As(err, &lk) || !strings.Contains(err.Error(), "XAI_API_KEY") || !strings.Contains(err.Error(), "xAI API key") {
		t.Errorf("err = %v (%T), want a LoadAPIKeyError naming XAI_API_KEY and 'xAI API key'", err, err)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > createXAI > should create an XAIProvider instance with custom options
func TestTSPortXAIProviderCustomOptions(t *testing.T) {
	t.Setenv("XAI_API_KEY", "")
	r, _ := tsXAICapture(t, Config{APIKey: "custom-key", BaseURL: "https://custom.url", Headers: map[string]string{"Custom-Header": "value"}},
		func(p *Provider) { tsXAICallResponses(p, "model-id") })
	if got := r.Header.Get("Authorization"); got != "Bearer custom-key" {
		t.Errorf("Authorization = %q, want Bearer custom-key", got)
	}
	if got := r.Header.Get("Custom-Header"); got != "value" {
		t.Errorf("Custom-Header = %q, want value", got)
	}
	if got, want := r.URL.String(), "https://custom.url/responses"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > createXAI > should return a responses model when called as a function
func TestTSPortXAIProviderReturnsResponsesModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("foo-model-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*ResponsesLanguageModel); !ok {
		t.Fatalf("model is %T, want *ResponsesLanguageModel", m)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > imageModel > should construct an image model with correct configuration
func TestTSPortXAIProviderImageModelConfiguration(t *testing.T) {
	p := New(Config{APIKey: "k"})
	m, err := p.ImageModel("grok-imagine-image")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*ImageModel); !ok || m.ModelID() != "grok-imagine-image" || m.Provider() != "xai.image" {
		t.Fatalf("model = %T %q %q, want *ImageModel grok-imagine-image xai.image", m, m.ModelID(), m.Provider())
	}
	r, body := tsXAICapture(t, Config{APIKey: "k"}, func(p *Provider) { tsXAICallImage(p, "grok-imagine-image") })
	if got, want := r.URL.String(), "https://api.x.ai/v1/images/generations"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
	if !strings.Contains(body, `"model":"grok-imagine-image"`) {
		t.Errorf("body %s lacks the model id", body)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > imageModel > should use custom baseURL for image model
func TestTSPortXAIProviderImageModelCustomBaseURL(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "k", BaseURL: "https://custom.xai.api"}, func(p *Provider) { tsXAICallImage(p, "grok-imagine-image") })
	if got, want := r.URL.String(), "https://custom.xai.api/images/generations"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > imageModel > should pass custom headers to image model
func TestTSPortXAIProviderImageModelCustomHeaders(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "mock-api-key", Headers: map[string]string{"Custom-Header": "test-value"}}, func(p *Provider) { tsXAICallImage(p, "grok-imagine-image") })
	tsXAIWantHeaders(t, r, "mock-api-key")
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > videoModel > should construct a video model with correct configuration
func TestTSPortXAIProviderVideoModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("grok-imagine-video")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*VideoModel); !ok || m.ModelID() != "grok-imagine-video" || m.Provider() != "xai.video" {
		t.Fatalf("model = %T %q %q", m, m.ModelID(), m.Provider())
	}
	r, _ := tsXAICapture(t, Config{APIKey: "k"}, func(p *Provider) { tsXAICallVideo(p, "grok-imagine-video") })
	if got, want := r.URL.String(), "https://api.x.ai/v1/videos/generations"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > videoModel > should use custom baseURL for video model
func TestTSPortXAIProviderVideoModelCustomBaseURL(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "k", BaseURL: "https://custom.xai.api"}, func(p *Provider) { tsXAICallVideo(p, "grok-imagine-video") })
	if got, want := r.URL.String(), "https://custom.xai.api/videos/generations"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > videoModel > should pass custom headers to video model
func TestTSPortXAIProviderVideoModelCustomHeaders(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "mock-api-key", Headers: map[string]string{"Custom-Header": "test-value"}}, func(p *Provider) { tsXAICallVideo(p, "grok-imagine-video") })
	tsXAIWantHeaders(t, r, "mock-api-key")
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > speechModel > should construct a speech model with correct configuration
func TestTSPortXAIProviderSpeechModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).SpeechModel("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*SpeechModel); !ok || m.ModelID() != "" || m.Provider() != "xai.speech" {
		t.Fatalf("model = %T %q %q, want *SpeechModel, empty id, xai.speech", m, m.ModelID(), m.Provider())
	}
	r, _ := tsXAICapture(t, Config{APIKey: "k"}, tsXAICallSpeech)
	if got, want := r.URL.String(), "https://api.x.ai/v1/tts"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > speechModel > should use custom baseURL and headers for speech models
func TestTSPortXAIProviderSpeechModelCustomBaseURLAndHeaders(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "mock-api-key", BaseURL: "https://custom.xai.api", Headers: map[string]string{"Custom-Header": "test-value"}}, tsXAICallSpeech)
	if got, want := r.URL.String(), "https://custom.xai.api/tts"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
	tsXAIWantHeaders(t, r, "mock-api-key")
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > transcriptionModel > should construct a transcription model with correct configuration
func TestTSPortXAIProviderTranscriptionModelConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).TranscriptionModel("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*TranscriptionModel); !ok || m.ModelID() != "" || m.Provider() != "xai.transcription" {
		t.Fatalf("model = %T %q %q, want *TranscriptionModel, empty id, xai.transcription", m, m.ModelID(), m.Provider())
	}
	r, _ := tsXAICapture(t, Config{APIKey: "k"}, func(p *Provider) { tsXAICallTranscription(p, "") })
	if got, want := r.URL.String(), "https://api.x.ai/v1/stt"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > transcriptionModel > should use custom baseURL and headers for transcription models
func TestTSPortXAIProviderTranscriptionModelCustomBaseURLAndHeaders(t *testing.T) {
	r, _ := tsXAICapture(t, Config{APIKey: "mock-api-key", BaseURL: "https://custom.xai.api", Headers: map[string]string{"Custom-Header": "test-value"}},
		func(p *Provider) { tsXAICallTranscription(p, "") })
	if got, want := r.URL.String(), "https://custom.xai.api/stt"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
	tsXAIWantHeaders(t, r, "mock-api-key")
}

// TS: packages/xai/src/xai-provider.test.ts :: xAIProvider > transcriptionModel > should pass the transcription model id to the constructor
func TestTSPortXAIProviderTranscriptionModelID(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).TranscriptionModel("grok-voice-transcribe-2.0")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "grok-voice-transcribe-2.0" {
		t.Errorf("ModelID() = %q", m.ModelID())
	}
}
