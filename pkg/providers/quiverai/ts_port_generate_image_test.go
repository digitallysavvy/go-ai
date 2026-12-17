package quiverai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// qpServer counts requests so a test can assert none left the process.
func qpServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, "unexpected request", http.StatusTeapot)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func qpOp(op string) map[string]interface{} {
	return map[string]interface{}{"quiverai": map[string]interface{}{"operation": op}}
}

// TS: packages/quiverai/src/quiverai-generate-image.test.ts :: QuiverAI generateImage integration > rejects structurally malformed SVG input before networking
func TestTSPortGenerateImageRejectsMalformedSVG(t *testing.T) {
	srv, calls := qpServer(t)
	model := NewImageModel(New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), "arrow-2")
	_, err := ai.GenerateImage(t.Context(), ai.GenerateImageOptions{
		Model:           model,
		Prompt:          "Make the icon blue.",
		Files:           []provider.ImageFile{{Data: []byte("<svg><g></svg>"), MediaType: "image/svg+xml"}},
		ProviderOptions: qpOp("edit"),
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || atomic.LoadInt32(calls) != 0 {
		t.Fatalf("err = %v, calls = %d", err, atomic.LoadInt32(calls))
	}
}

// TS: packages/quiverai/src/quiverai-generate-image.test.ts :: QuiverAI generateImage integration > rejects multiple outputs in a single edit request before networking
func TestTSPortGenerateImageRejectsMultipleEditOutputs(t *testing.T) {
	srv, calls := qpServer(t)
	model := NewImageModel(New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), "arrow-2")
	n := 2
	_, err := ai.GenerateImage(t.Context(), ai.GenerateImageOptions{
		Model:           model,
		Prompt:          "Make the icon blue.",
		N:               &n,
		Files:           []provider.ImageFile{{Data: []byte(`<svg><rect width="10" height="10"/></svg>`), MediaType: "image/svg+xml"}},
		ProviderOptions: qpOp("edit"),
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || atomic.LoadInt32(calls) != 0 {
		t.Fatalf("err = %v, calls = %d", err, atomic.LoadInt32(calls))
	}
}
