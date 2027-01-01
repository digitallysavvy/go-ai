package fal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/fal/src/fal-error.test.ts :: falErrorDataSchema > should parse Fal resource exhausted error
func TestTSPortFalErrorParsesResourceExhausted(t *testing.T) {
	body := `{"error":{"message":"{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n","code":429}}`
	want := "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n"
	if got := parseFalErrorMessage([]byte(body), "Bad Request"); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// TS: packages/fal/src/fal-image-model.test.ts :: FalImageModel > constructor > should expose correct provider and model information
func TestTSPortFalImageModelMetadata(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "k"}), "fal-ai/qwen-image")
	if m.Provider() != "fal.image" || m.ModelID() != "fal-ai/qwen-image" || m.SpecificationVersion() != "v4" || m.MaxImagesPerCall() != 1 {
		t.Fatalf("provider %q model %q spec %q max %d", m.Provider(), m.ModelID(), m.SpecificationVersion(), m.MaxImagesPerCall())
	}
}

// TS: packages/fal/src/fal-video-model.test.ts :: FalVideoModel > constructor > should support different model IDs
func TestTSPortFalVideoModelDifferentModelIDs(t *testing.T) {
	m := NewVideoModel(New(Config{APIKey: "k"}), "luma-ray-2")
	if m.ModelID() != "luma-ray-2" {
		t.Fatalf("ModelID() = %q", m.ModelID())
	}
}

// tsRecordingClient counts the requests that go through a custom HTTP client.
type tsRecordingClient struct{ used int }

func (c *tsRecordingClient) RoundTrip(r *http.Request) (*http.Response, error) {
	c.used++
	return http.DefaultTransport.RoundTrip(r)
}

// TS: packages/fal/src/fal-provider.test.ts :: createFal > image > should construct an image model with default configuration
func TestTSPortFalProviderImageDefaultConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).ImageModel("fal-ai/flux/dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*ImageModel); !ok || m.Provider() != "fal.image" || m.ModelID() != "fal-ai/flux/dev" {
		t.Fatalf("model = %T %q %q", m, m.Provider(), m.ModelID())
	}
	if defaultBaseURL != "https://fal.run" {
		t.Fatalf("default base URL = %q", defaultBaseURL)
	}
}

// TS: packages/fal/src/fal-provider.test.ts :: createFal > image > should respect custom configuration options
func TestTSPortFalProviderImageCustomConfiguration(t *testing.T) {
	client := &tsRecordingClient{}
	var gotPath, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		gotPath, gotHeader = r.URL.Path, r.Header.Get("X-Custom-Header")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"images":[{"url":"data:image/png;base64,ZmFrZQ==","content_type":"image/png"}]}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "custom-api-key", BaseURL: srv.URL, Headers: map[string]string{"X-Custom-Header": "value"}, HTTPClient: &http.Client{Transport: client}})
	m, err := p.ImageModel("fal-ai/flux/dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/fal-ai/flux/dev" || gotHeader != "value" || client.used == 0 || m.Provider() != "fal.image" {
		t.Fatalf("path %q header %q client used %d provider %q", gotPath, gotHeader, client.used, m.Provider())
	}
}

// TS: packages/fal/src/fal-provider.test.ts :: createFal > video > should construct a video model with default configuration
func TestTSPortFalProviderVideoDefaultConfiguration(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).VideoModel("luma-dream-machine")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(*VideoModel); !ok || m.Provider() != "fal.video" || m.ModelID() != "luma-dream-machine" {
		t.Fatalf("model = %T %q %q", m, m.Provider(), m.ModelID())
	}
}

// TS: packages/fal/src/fal-provider.test.ts :: createFal > video > should respect custom configuration options
func TestTSPortFalProviderVideoCustomConfiguration(t *testing.T) {
	client := &tsRecordingClient{}
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		gotHeader = r.Header.Get("X-Custom-Header")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"request_id":"r","response_url":"http://` + r.Host + `/requests/r"}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "custom-api-key", Headers: map[string]string{"X-Custom-Header": "value"}, HTTPClient: &http.Client{Transport: client}})
	p.queueHost = srv.URL
	m, err := p.VideoModel("luma-ray-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.(provider.VideoModelStarter).DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "x"}}); err != nil {
		t.Fatal(err)
	}
	if gotHeader != "value" || client.used == 0 || m.Provider() != "fal.video" {
		t.Fatalf("header %q client used %d provider %q", gotHeader, client.used, m.Provider())
	}
}

// TS: packages/fal/src/fal-provider.test.ts :: createFal > video > should support various video model IDs
func TestTSPortFalProviderVariousVideoModelIDs(t *testing.T) {
	p := New(Config{APIKey: "k"})
	for _, id := range []string{"luma-dream-machine", "luma-ray-2", "luma-ray-2-flash", "minimax-video", "minimax-video-01", "hunyuan-video", "custom-model"} {
		m, err := p.VideoModel(id)
		if err != nil || m.ModelID() != id || m.Provider() != "fal.video" {
			t.Errorf("%s: model %v err %v", id, m, err)
		}
	}
}
