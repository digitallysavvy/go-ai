package quiverai

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/middleware"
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

// TS: packages/quiverai/src/quiverai-generate-image.test.ts :: QuiverAI generateImage integration > generates multiple edits with $modelId (middleware: $useMiddleware)
func TestTSPortGenerateImageMultipleEdits(t *testing.T) {
	const editResponse = `{"id":"svg-edit-1","created":1713374520,"data":[{"svg":"<svg viewBox=\"0 0 10 10\"><rect width=\"10\" height=\"10\" fill=\"blue\"/></svg>","mime_type":"image/svg+xml"}],"usage":{"total_tokens":25,"input_tokens":14,"output_tokens":11}}`
	const sourceSVG = `<svg><rect width="10" height="10"/></svg>`
	for _, modelID := range []string{"arrow-2", "arrow-2-telos"} {
		for _, useMiddleware := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/middleware=%v", modelID, useMiddleware), func(t *testing.T) {
				var mu sync.Mutex
				var bodies []string
				var paths []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					mu.Lock()
					bodies, paths = append(bodies, string(raw)), append(paths, r.URL.Path)
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(editResponse))
				}))
				defer srv.Close()
				var model provider.ImageModel = NewImageModel(New(Config{APIKey: "test-api-key", BaseURL: srv.URL}), modelID)
				providerOptions := qpOp("edit")
				var callOptions map[string]interface{} = providerOptions
				if useMiddleware {
					model = middleware.WrapImageModel(model, []*middleware.ImageModelMiddleware{{
						SpecificationVersion: "v4",
						TransformParams: func(_ context.Context, params *provider.ImageGenerateOptions, _ provider.ImageModel) (*provider.ImageGenerateOptions, error) {
							p := *params
							p.ProviderOptions = providerOptions
							return &p, nil
						},
					}}, nil, nil)
					callOptions = nil
				}
				if f := provider.ImageModelSupportsFileInputs(model); f == nil || !*f {
					t.Fatalf("supportsFileInputs = %v", f)
				}
				if m := provider.ImageModelSupportsMaskInputs(model); m == nil || *m {
					t.Fatalf("supportsMaskInputs = %v", m)
				}
				n := 2
				res, err := ai.GenerateImage(t.Context(), ai.GenerateImageOptions{
					Model:            model,
					Prompt:           "Make the icon blue.",
					Files:            []provider.ImageFile{{Data: []byte(sourceSVG), MediaType: "image/svg+xml"}},
					N:                &n,
					MaxImagesPerCall: 1,
					ProviderOptions:  callOptions,
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Images) != 2 {
					t.Fatalf("images = %d", len(res.Images))
				}
				for _, img := range res.Images {
					if string(img.Data) != `<svg viewBox="0 0 10 10"><rect width="10" height="10" fill="blue"/></svg>` {
						t.Fatalf("image = %q", img.Data)
					}
				}
				want := fmt.Sprintf(`{"model":%q,"prompt":"Make the icon blue.","svg_source":{"base64":%q},"stream":false}`, modelID, base64.StdEncoding.EncodeToString([]byte(sourceSVG)))
				mu.Lock()
				defer mu.Unlock()
				if len(bodies) != 2 || bodies[0] != want || bodies[1] != bodies[0] || paths[0] != "/svgs/edits" || paths[1] != "/svgs/edits" {
					t.Fatalf("paths = %v, bodies = %q, want %s", paths, bodies, want)
				}
			})
		}
	}
}
