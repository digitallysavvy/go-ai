package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/openai-compatible/src/image/openai-compatible-image-model.test.ts.

// TS aborts the signal inside the download fetch with a DOMException and
// expects doGenerate to reject with that same error. Go: the download
// handler cancels the call's context with a cause, and the error is (wraps)
// that cause. The image URL is on the provider's own origin (loopback; TS
// uses a mocked fetch).
// TS: packages/openai-compatible/src/image/openai-compatible-image-model.test.ts :: URL image responses (%s) > propagates cancellation during download
func TestTSPortCompatImagePropagatesCancellationDuringDownload(t *testing.T) {
	for _, endpoint := range []string{"generations", "edits"} {
		t.Run(endpoint, func(t *testing.T) {
			cause := errors.New("test: Aborted")
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/images/"+endpoint {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data":[{"url":"` + srv.URL + `/image.png"}]}`))
					return
				}
				cancel(cause)
				<-r.Context().Done()
			}))
			defer srv.Close()
			opts := &provider.ImageGenerateOptions{Prompt: "A photorealistic astronaut riding a horse", Headers: map[string]string{"x-api-key": "custom-key"}}
			if endpoint == "edits" {
				opts.Files = []provider.ImageFile{{Type: "file", Data: []byte{137, 80, 78, 71}, MediaType: "image/png"}}
			}
			m := NewImageModel(New(Config{APIKey: "test-key", Name: "test", BaseURL: srv.URL + "/v1", OpenAICompatible: true}), "test-model")
			done := make(chan error, 1)
			go func() {
				_, err := m.DoGenerate(ctx, opts)
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, cause) {
					t.Fatalf("err = %v (%T), want the abort reason", err, err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("watchdog: DoGenerate did not return")
			}
		})
	}
}

// TS builds OpenAICompatibleImageModel directly with provider
// 'openai-compatible'; Go builds it through the provider, whose image model
// reports '<name>.image' (TS createOpenAICompatible does the same).
// specificationVersion is a spec accessor; supportsFileInputs and
// supportsMaskInputs are undefined in TS and nil in Go.
// TS: packages/openai-compatible/src/image/openai-compatible-image-model.test.ts :: OpenAICompatibleImageModel > constructor > should expose correct provider and model information
func TestTSPortCompatImageModelInformation(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "test-key", Name: "openai-compatible", OpenAICompatible: true}), "dall-e-3")
	if m.Provider() != "openai-compatible.image" || m.ModelID() != "dall-e-3" || m.MaxImagesPerCall() != 10 {
		t.Fatalf("provider %q model %q max %d", m.Provider(), m.ModelID(), m.MaxImagesPerCall())
	}
	if m.SupportsFileInputs() != nil || m.SupportsMaskInputs() != nil {
		t.Fatal("file and mask input support must be unset")
	}
}
