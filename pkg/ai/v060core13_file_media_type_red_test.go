//go:build tsportred

package ai

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 29: red until the platform owner removes the URL media type
// inference in pkg/providerutils/prompt/file_data.go (NormalizeFileData, URL
// case; change request in reports/v060-core-13.md). TS downloadAssets plans
// a URL part without a media type as not supported by the model
// (`part.mediaType != null && isUrlSupported(...)`), so it is downloaded, and
// convertPartToLanguageModelPart takes the downloaded media type; with none
// it fails with "Media type is missing for file part".
func TestV060core13RedFileURLWithoutMediaTypeTakesDownloadedType(t *testing.T) {
	for _, path := range []string{"/notes", "/report.pdf"} {
		t.Run(path, func(t *testing.T) {
			restore := downloadURLValidator
			downloadURLValidator = func(string) error { return nil }
			t.Cleanup(func() { downloadURLValidator = restore })
			allowLoopbackDownloadTransport(t)
			srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte("hello"))
			}))
			defer srv.Close()
			var got types.FileContent
			model := &r84genSupportedURLModel{
				MockLanguageModel: &testutil.MockLanguageModel{DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					got = opts.Prompt.Messages[0].Content[0].(types.FileContent)
					return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
				}},
				// The model takes every URL of every media type: a part with no
				// media type is still downloaded.
				supported: map[string][]string{"*": {`.*`}},
			}
			_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: []types.Message{{
				Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: srv.URL + path}},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			if got.FileData.Type != types.FileDataTypeData || string(got.FileData.Data) != "hello" || got.MediaType != "text/plain" {
				t.Fatalf("file part = %+v, want downloaded data with media type text/plain", got)
			}
		})
	}
}

func TestV060core13RedFileURLWithoutAnyMediaTypeFails(t *testing.T) {
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		t.Fatal("model called")
		return nil, nil
	}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model,
		Messages: []types.Message{{
			Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: "https://example.test/report.pdf"}},
		}},
		ExperimentalDownload: func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
			if len(requests) != 1 || requests[0].IsURLSupportedByModel {
				t.Fatalf("requests = %+v, want one download not supported by the model", requests)
			}
			return []*DownloadResult{{Data: []byte("no signature")}}, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "Media type is missing for file part") {
		t.Fatalf("err = %v, want \"Media type is missing for file part\"", err)
	}
}
