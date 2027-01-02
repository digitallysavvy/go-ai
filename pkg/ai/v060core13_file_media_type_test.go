package ai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 29 (core half). TS convertPartToLanguageModelPart
// (convert-to-language-model-prompt.ts): a user file part or a tool-result
// "file" item that still has no media type after download and image sniffing
// fails the call with "Media type is missing for file part".
func TestV060core13FileMediaTypeMissingFails(t *testing.T) {
	cases := map[string][]types.Message{
		"user file part, inline non-image bytes": {{
			Role:    types.RoleUser,
			Content: []types.ContentPart{types.FileContent{Data: []byte("plain text, no signature")}},
		}},
		"tool result file item, inline non-image bytes": {
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: `{}`}}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
				ToolCallID: "c1", ToolName: "t",
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
					types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("no signature")}},
				}},
			}}},
		},
	}
	for name, messages := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				calls++
				return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
			}}
			_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: messages})
			if err == nil || !strings.Contains(err.Error(), "Media type is missing for file part") {
				t.Fatalf("err = %v, want \"Media type is missing for file part\"", err)
			}
			if calls != 0 {
				t.Fatalf("model called %d times, want 0", calls)
			}
		})
	}
}

// An inline image without a media type is sniffed (TS detectMediaType) and
// does not fail.
func TestV060core13FileMediaTypeSniffedImageStillPasses(t *testing.T) {
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	var got types.FileContent
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		got = opts.Prompt.Messages[0].Content[0].(types.FileContent)
		return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
	}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: []types.Message{{
		Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{Data: png}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.MediaType != "image/png" {
		t.Fatalf("media type = %q, want image/png", got.MediaType)
	}
}

// A URL file part without a media type goes through the guarded default
// downloader, which keeps refusing a loopback address: the call fails with a
// DownloadError and the model is never called.
func TestV060core13FileURLWithoutMediaTypeDefaultDownloaderRefusesLoopback(t *testing.T) {
	hit := make(chan struct{}, 1)
	srv := newIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case hit <- struct{}{}:
		default:
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("secret"))
	}))
	defer srv.Close()
	calls := 0
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		calls++
		return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
	}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: []types.Message{{
		Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: srv.URL + "/notes"}},
	}}})
	var downloadErr *providererrors.DownloadError
	if !errors.As(err, &downloadErr) {
		t.Fatalf("err = %v (%T), want a DownloadError", err, err)
	}
	if calls != 0 {
		t.Fatalf("model called %d times, want 0", calls)
	}
	select {
	case <-hit:
		t.Fatal("loopback server was reached")
	default:
	}
}
