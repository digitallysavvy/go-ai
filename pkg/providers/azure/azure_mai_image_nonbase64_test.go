package azure

import (
	"context"
	stdhttp "net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS returns b64_json as given (images: data.map(item => item.b64_json)); a
// string that is not base64 stays in Base64Images with a nil Images entry.
func TestAzureMaiImage_NonBase64PassesThrough(t *testing.T) {
	server, _ := newMaiServer(t, func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"not base64!"}]}`))
	})
	m := maiImageModel(t, server, "MAI-Image-2.6")
	res, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "A red apple"})
	if err != nil {
		t.Fatalf("TS returns the string untouched; Go failed: %v", err)
	}
	if len(res.Base64Images) != 1 || res.Base64Images[0] != "not base64!" || res.Base64Image != "not base64!" {
		t.Fatalf("Base64Images = %v", res.Base64Images)
	}
	if len(res.Images) != 1 || res.Images[0] != nil || res.Image != nil {
		t.Fatalf("Images = %v, Image = %v", res.Images, res.Image)
	}
}
