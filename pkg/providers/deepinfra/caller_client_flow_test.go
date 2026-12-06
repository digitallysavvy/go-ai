package deepinfra

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The image edit (files, multipart) and the generation request are carried by
// the caller's HTTPClient.
func TestCallerClientCarriesImageGenerateAndEdit(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"images":["data:image/png;base64,iVBORw=="],"data":[{"b64_json":"iVBORw=="}]}`))
	}))
	p := New(Config{APIKey: "k", BaseURL: kit.Server.URL + "/v1/openai", HTTPClient: kit.Client})
	im, err := p.ImageModel("stabilityai/sd3.5")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err1 := im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat"})
	_, err2 := im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "edit", Files: []provider.ImageFile{{Type: "file", Data: []byte{1, 2, 3}, MediaType: "image/png"}}})
	t.Logf("generate err %v, edit err %v", err1, err2)
	kit.Check(2)
}
