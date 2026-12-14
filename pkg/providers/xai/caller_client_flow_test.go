package xai

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The image flow (generation request, then the image download from the
// provider's own host) is carried by the caller's HTTPClient.
func TestCallerClientCarriesTheImageFlow(t *testing.T) {
	var kit *callerclient.Kit
	kit = callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"url":"` + kit.Server.URL + `/out.png"}]}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	im, err := prov.ImageModel("grok-2-image")
	if err != nil {
		t.Fatal(err)
	}
	res, err := im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
	if err != nil || len(res.Image) == 0 {
		t.Fatalf("DoGenerate: %v", err)
	}
	kit.Check(2)
}

// The realtime client-secret request goes through the caller's HTTPClient too
// (TS `fetch` covers it; only the WebSocket dial is outside the setting).
func TestCallerClientCarriesTheRealtimeClientSecret(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":"secret","expires_at":123}`))
	}))
	prov := New(Config{APIKey: "k", BaseURL: kit.Server.URL, HTTPClient: kit.Client})
	secret, err := NewRealtimeModel(prov, "grok-voice-latest").DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err != nil || secret.Token != "secret" {
		t.Fatalf("DoCreateClientSecret: %v / %+v", err, secret)
	}
	kit.Check(1)
}
