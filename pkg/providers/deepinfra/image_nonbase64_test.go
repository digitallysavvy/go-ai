package deepinfra

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS returns images as given (only the data-URL prefix is stripped) and never
// decodes them. A string that is not base64 stays in Base64Images at its
// index; the matching Images entry is nil, so the two slices stay aligned.
func TestDeepInfraImageModel_NonBase64ImageKeepsIndexAlignment(t *testing.T) {
	cases := []struct {
		name string
		body string
		opts *provider.ImageGenerateOptions
	}{
		{"generate", `{"images":["not base64!","data:image/png;base64,Zm9v"]}`, &provider.ImageGenerateOptions{Prompt: "a cat"}},
		{"edit", `{"data":[{"b64_json":"not base64!"},{"b64_json":"Zm9v"}]}`, &provider.ImageGenerateOptions{
			Prompt: "blue", Files: []provider.ImageFile{{Type: "file", Data: []byte("src"), MediaType: "image/png"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			p := New(Config{APIKey: "k", BaseURL: server.URL + "/openai"})
			model, err := p.ImageModel("black-forest-labs/FLUX.1-Kontext-dev")
			if err != nil {
				t.Fatal(err)
			}
			res, err := model.DoGenerate(context.Background(), tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Base64Images) != 2 || res.Base64Images[0] != "not base64!" || res.Base64Images[1] != "Zm9v" {
				t.Fatalf("Base64Images = %v", res.Base64Images)
			}
			if len(res.Images) != 2 || res.Images[0] != nil || string(res.Images[1]) != "foo" {
				t.Fatalf("Images = %v, want [nil foo] aligned with Base64Images", res.Images)
			}
			if res.Image != nil || res.Base64Image != "not base64!" {
				t.Fatalf("Image = %v, Base64Image = %q: both describe the first image", res.Image, res.Base64Image)
			}
		})
	}
}
