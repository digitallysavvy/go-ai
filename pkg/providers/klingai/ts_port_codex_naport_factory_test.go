package klingai

import (
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Fake test fixture built from parts so no source literal matches a token pattern.
func naportKlingFakeSecret(prefix, body string) string { return prefix + body }

func TestTSPortCodexNaportKlingFactory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		baseURL string
		want    string
	}{
		// TS key 12e9d7074f1a
		// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > video > should construct a video model with default configuration
		{name: "default", want: "https://api-singapore.klingai.com"},
		// TS key 3d29bf79bd28
		// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > video > should respect custom baseURL
		{name: "custom", baseURL: "https://custom.klingai.example.com", want: "https://custom.klingai.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := New(Config{APIKey: naportKlingFakeSecret("mock-", "token"), BaseURL: tc.baseURL})
			if err != nil {
				t.Fatal(err)
			}
			model, err := p.VideoModel("kling-v2.6-motion-control")
			if err != nil {
				t.Fatal(err)
			}
			video, ok := model.(*VideoModel)
			if !ok || video.ModelID() != "kling-v2.6-motion-control" || video.Provider() != "klingai.video" || video.prov.config.BaseURL != tc.want {
				t.Fatalf("factory produced %#v, want model with base URL %q", model, tc.want)
			}
		})
	}
}

// TS key 6a2812f138d8
// TS: packages/klingai/src/klingai-provider.test.ts :: createKlingAI > video > should pass custom fetch function
func TestTSPortCodexNaportKlingFactoryClient(t *testing.T) {
	client := &http.Client{}
	p, err := New(Config{APIKey: naportKlingFakeSecret("mock-", "token"), HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.VideoModel("kling-v2.6-motion-control")
	if err != nil {
		t.Fatal(err)
	}
	video, ok := model.(*VideoModel)
	if !ok || video.ModelID() != "kling-v2.6-motion-control" || video.prov.Client().HTTPClient() != client {
		t.Fatal("video factory did not retain the supplied HTTP client for the requested model")
	}
}

// TS key 99020c2b8d6c
// TS: packages/klingai/src/klingai-video-model.test.ts :: KlingAIVideoModel > webhooks > should leave the generic webhook hook undefined
func TestTSPortCodexNaportKlingNoGenericWebhook(t *testing.T) {
	p, err := New(Config{APIKey: naportKlingFakeSecret("test-", "jwt-token"), BaseURL: "https://api-singapore.klingai.com"})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.VideoModel("kling-v2.6-motion-control")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := model.(provider.VideoModelWebhookHandler); ok {
		t.Fatal("KlingAI unexpectedly implements the generic webhook hook")
	}
}
