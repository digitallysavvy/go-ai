package together

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS getImages returns b64_json as given and never decodes it; a string that
// is not base64 stays in Base64Images, its Images entry is nil.
func TestImageModelNonBase64ImagePassesThrough(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"not base64!"},{"b64_json":"Zm9v"}]}`))
	}))
	defer server.Close()

	m := NewImageModel(New(Config{APIKey: "k", BaseURL: server.URL}), "img-model")
	res, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("TS returns the strings untouched; Go failed: %v", err)
	}
	if len(res.Base64Images) != 2 || res.Base64Images[0] != "not base64!" || res.Base64Images[1] != "Zm9v" {
		t.Fatalf("Base64Images = %v", res.Base64Images)
	}
	if len(res.Images) != 2 || res.Images[0] != nil || string(res.Images[1]) != "foo" {
		t.Fatalf("Images = %v: an undecodable string must be a nil entry, a valid one its bytes", res.Images)
	}
	if res.Image != nil || res.Base64Image != "not base64!" {
		t.Fatalf("Image = %v, Base64Image = %q", res.Image, res.Base64Image)
	}
}
