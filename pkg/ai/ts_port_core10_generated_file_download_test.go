package ai

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// generated-file-download.test.ts > experimental_download. TS stubs
// globalThis.fetch with a spy that must not be called; Go has no global fetch,
// so downloadTransport (the default download's transport) is replaced with one
// that counts requests.

func countingDownloadTransport(t *testing.T) *atomic.Int32 {
	t.Helper()
	var fetches atomic.Int32
	restore := downloadTransport
	downloadTransport = func() http.RoundTripper {
		return r91genRoundTripper(func(*http.Request) (*http.Response, error) {
			fetches.Add(1)
			return nil, errors.New("unexpected fetch")
		})
	}
	t.Cleanup(func() { downloadTransport = restore })
	return &fetches
}

// TS: packages/ai/src/generate-text/generated-file-download.test.ts :: generated file downloads > experimental_download > downloads %s file URLs through the configured download function instead of global fetch
func TestTSPortCore10_GeneratedFileDownload_ConfiguredDownloadFunction(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			fetches := countingDownloadTransport(t)
			var calls [][]promptutils.DownloadRequest
			download := func(_ context.Context, reqs []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
				calls = append(calls, append([]promptutils.DownloadRequest{}, reqs...))
				results := make([]*promptutils.DownloadResult, len(reqs))
				for i := range reqs {
					results[i] = &promptutils.DownloadResult{Data: []byte("Hello World"), MediaType: "text/plain"}
				}
				return results, nil
			}
			var data []byte
			if mode == "generate" {
				res, err := GenerateText(context.Background(), GenerateTextOptions{Model: fileModel(urlFile("https://example.com/generated.txt")), Prompt: "image", ExperimentalDownload: download})
				if err != nil {
					t.Fatal(err)
				}
				data = res.Files[0].Data
			} else {
				res, err := StreamText(context.Background(), StreamTextOptions{Model: fileModel(urlFile("https://example.com/generated.txt")), Prompt: "image", ExperimentalDownload: download})
				if err != nil {
					t.Fatal(err)
				}
				if err := res.ConsumeStream(); err != nil {
					t.Fatal(err)
				}
				data = res.Files()[0].Data
			}
			if string(data) != "Hello World" {
				t.Fatalf("file data = %q", data)
			}
			// The prompt has no URLs, so its batch is empty.
			want := [][]promptutils.DownloadRequest{{}, {{URL: "https://example.com/generated.txt", IsURLSupportedByModel: false}}}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("download calls = %+v, want %+v", calls, want)
			}
			if fetches.Load() != 0 {
				t.Fatalf("fetches = %d, want 0", fetches.Load())
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generated-file-download.test.ts :: generated file downloads > experimental_download > rejects a null result for a generated file URL
func TestTSPortCore10_GeneratedFileDownload_NilResultRejected(t *testing.T) {
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: fileModel(urlFile("https://example.com/generated.txt")), Prompt: "image",
		ExperimentalDownload: func(_ context.Context, reqs []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
			return make([]*promptutils.DownloadResult, len(reqs)), nil
		}})
	var dlErr *providererrors.DownloadError
	if !errors.As(err, &dlErr) {
		t.Fatalf("err = %v, want a DownloadError", err)
	}
	if dlErr.URL != "https://example.com/generated.txt" || !strings.Contains(err.Error(), "returned null") {
		t.Fatalf("url = %q, message = %q", dlErr.URL, err.Error())
	}
}
