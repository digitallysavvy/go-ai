package prodia

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/prodia/src/prodia-provider.test.ts :: Prodia provider > creates image models via .image and .imageModel
func TestTSPortProviderImageModels(t *testing.T) {
	// Go has one ImageModel factory (TS .image and .imageModel are aliases).
	p := New(Config{APIKey: "k"})
	m1, err := p.ImageModel("inference.flux-fast.schnell.txt2img.v2")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := p.ImageModel("inference.flux.schnell.txt2img.v2")
	if err != nil {
		t.Fatal(err)
	}
	if m1.Provider() != "prodia.image" || m1.ModelID() != "inference.flux-fast.schnell.txt2img.v2" || m2.ModelID() != "inference.flux.schnell.txt2img.v2" || m1.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q ids=%q,%q spec=%q", m1.Provider(), m1.ModelID(), m2.ModelID(), m1.SpecificationVersion())
	}
}

// TS: packages/prodia/src/prodia-provider.test.ts :: Prodia provider > creates language models via .languageModel
func TestTSPortProviderLanguageModel(t *testing.T) {
	m, err := New(Config{APIKey: "k"}).LanguageModel("inference.nano-banana.img2img.v2")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "prodia.language" || m.ModelID() != "inference.nano-banana.img2img.v2" || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q id=%q spec=%q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/prodia/src/prodia-provider.test.ts :: Prodia provider > creates video models via .video and .videoModel
func TestTSPortProviderVideoModels(t *testing.T) {
	p := New(Config{APIKey: "k"})
	m1, err := p.VideoModel("inference.wan2-2.lightning.txt2vid.v0")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := p.VideoModel("inference.wan2-2.lightning.img2vid.v0")
	if err != nil {
		t.Fatal(err)
	}
	if m1.Provider() != "prodia.video" || m1.ModelID() != "inference.wan2-2.lightning.txt2vid.v0" || m2.ModelID() != "inference.wan2-2.lightning.img2vid.v0" || m1.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q ids=%q,%q spec=%q", m1.Provider(), m1.ModelID(), m2.ModelID(), m1.SpecificationVersion())
	}
}

// TS: packages/prodia/src/prodia-provider.test.ts :: Prodia provider > throws NoSuchModelError for unsupported model types
func TestTSPortProviderNoSuchEmbeddingModel(t *testing.T) {
	_, err := New(Config{APIKey: "k"}).EmbeddingModel("some-id")
	var ns *providererrors.NoSuchModelError
	if !errors.As(err, &ns) {
		t.Fatalf("error = %T %v, want NoSuchModelError", err, err)
	}
	if !strings.Contains(err.Error(), "No such embeddingModel") {
		t.Fatalf("message = %q", err.Error())
	}
}

// TS: packages/prodia/src/prodia-image-model.test.ts :: ProdiaImageModel > constructor > exposes correct provider and model information
func TestTSPortImageModelInfo(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "k"}), "inference.flux-fast.schnell.txt2img.v2")
	if m.Provider() != "prodia.image" || m.ModelID() != "inference.flux-fast.schnell.txt2img.v2" || m.SpecificationVersion() != "v4" || m.MaxImagesPerCall() != 1 {
		t.Fatalf("provider=%q id=%q spec=%q max=%d", m.Provider(), m.ModelID(), m.SpecificationVersion(), m.MaxImagesPerCall())
	}
}

// TS: packages/prodia/src/prodia-video-model.test.ts :: ProdiaVideoModel > constructor > exposes correct provider and model information
func TestTSPortVideoModelInfo(t *testing.T) {
	m := NewVideoModel(New(Config{APIKey: "k"}), "inference.wan2-2.lightning.txt2vid.v0")
	if m.Provider() != "prodia.video" || m.ModelID() != "inference.wan2-2.lightning.txt2vid.v0" || m.SpecificationVersion() != "v4" || m.MaxVideosPerCall() == nil || *m.MaxVideosPerCall() != 1 {
		t.Fatalf("provider=%q id=%q spec=%q max=%v", m.Provider(), m.ModelID(), m.SpecificationVersion(), m.MaxVideosPerCall())
	}
}

// TS: packages/prodia/src/prodia-video-model.test.ts :: ProdiaVideoModel > doGenerate - img2vid > blocks an image URL pointing at a private address (SSRF guard)
func TestTSPortVideoBlocksPrivateImageURL(t *testing.T) {
	var jobs int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&jobs, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	m := NewVideoModel(New(Config{APIKey: "k", BaseURL: srv.URL}), "inference.wan2-2.lightning.img2vid.v0")
	_, err := m.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{
		Prompt: "A cat walking on a beach",
		Image:  &provider.VideoModelV3File{Type: "url", URL: "http://169.254.169.254/latest/meta-data/"},
	})
	if err == nil {
		t.Fatal("expected the private image URL to be rejected")
	}
	// The TS case also asserts that the internal URL is never requested; a
	// connection to a link-local address cannot be observed here, and the
	// job server must see no request.
	if got := atomic.LoadInt32(&jobs); got != 0 {
		t.Fatalf("job requests = %d, want 0", got)
	}
}
