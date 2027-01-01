package luma

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/luma/src/luma-image-model.test.ts :: LumaImageModel > Image Editing > should throw error when base64 mask data is provided
func TestTSPortLumaRejectsBase64Mask(t *testing.T) {
	model := NewImageModel(New(Config{APIKey: "test-key"}), ModelPhoton1)
	_, err := model.getEditingOptions(
		[]provider.ImageFile{{Type: "url", URL: "https://example.com/input.jpg"}},
		&provider.ImageFile{Type: "file", Data: []byte{255, 255, 255, 0}, MediaType: "image/png"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Luma AI does not support mask-based image editing") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/luma/src/luma-provider.test.ts :: createLuma > image > should construct an image model with default configuration
func TestTSPortLumaProviderDefaultConfiguration(t *testing.T) {
	prov := New(Config{APIKey: "k"})
	m, err := prov.ImageModel("luma-v1")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "luma.image" || m.ModelID() != "luma-v1" || prov.baseURL() != "https://api.lumalabs.ai" {
		t.Fatalf("%q %q %q", m.Provider(), m.ModelID(), prov.baseURL())
	}
}

// TS: packages/luma/src/luma-provider.test.ts :: createLuma > image > should respect custom configuration options
func TestTSPortLumaProviderCustomConfiguration(t *testing.T) {
	var mu sync.Mutex
	var gotHeaders http.Header
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotHeaders, gotPath = r.Header.Clone(), r.URL.Path
		mu.Unlock()
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv.Close()
	prov := New(Config{APIKey: "custom-api-key", BaseURL: srv.URL, Headers: map[string]string{"X-Custom-Header": "value"}})
	m, _ := prov.ImageModel("luma-v1")
	if m.Provider() != "luma.image" {
		t.Fatalf("Provider = %q", m.Provider())
	}
	_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat"})
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/dream-machine/v1/generations/image" || gotHeaders.Get("X-Custom-Header") != "value" || gotHeaders.Get("Authorization") != "Bearer custom-api-key" {
		t.Fatalf("path = %q headers = %v", gotPath, gotHeaders)
	}
}
