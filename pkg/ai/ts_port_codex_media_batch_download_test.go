package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const codexBatchFileURL = "https://example.com/batch.txt"

func codexBatchFileProvider(kind string) *mockBatchV4 {
	data := types.FileData{Type: types.FileDataTypeURL, URL: codexBatchFileURL}
	var file types.ContentPart = types.GeneratedFileContent{MediaType: "text/plain", FileData: data}
	if kind == "reasoning-file" {
		file = types.ReasoningFileContent{MediaType: "text/plain", FileData: data}
	}
	return codexBatchResults(provider.BatchV4ItemResult{ID: "request", Type: "text", Status: "succeeded", TextResult: &types.GenerateResult{
		Content: []types.ContentPart{file}, FinishReason: "stop", RawFinishReason: "stop", Usage: codexBatchUsage(), Warnings: []types.Warning{},
	}})
}

func codexBatchFileTransport(t *testing.T, r http.RoundTripper) {
	t.Helper()
	tsPC15StubDNS(t)
	previous := downloadTransport
	downloadTransport = func() http.RoundTripper { return r }
	t.Cleanup(func() { downloadTransport = previous })
}

// TS: packages/ai/src/batch/batch.test.ts :: batch generated file downloads > downloads %s content
func TestTSPortCodexMedia2BatchDownloads(t *testing.T) {
	for _, kind := range []string{"file", "reasoning-file"} {
		t.Run(kind, func(t *testing.T) {
			var urls []string
			codexBatchFileTransport(t, r88provcRoundTrip(func(req *http.Request) (*http.Response, error) {
				urls = append(urls, req.URL.String())
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("Hello World")), Request: req}, nil
			}))
			stream, err := ExperimentalGetBatchResults(t.Context(), GetBatchResultsOptions{Provider: codexBatchFileProvider(kind), Batch: codexBatchReference()})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			result, err := codexDrainMediaParts(stream)
			if err != nil || len(result) != 1 || result[0].Status != "succeeded" || result[0].Type != "text" || result[0].Text == nil ||
				len(result[0].Text.Content) != 1 || !reflect.DeepEqual(urls, []string{codexBatchFileURL}) {
				t.Fatalf("results=%#v urls=%v error=%v", result, urls, err)
			}
			file := result[0].Text.Content[0]
			var data []byte
			switch content := file.(type) {
			case types.GeneratedFileContent:
				data = content.Data
			case types.ReasoningFileContent:
				data = content.Data
			default:
				t.Fatalf("content=%T", file)
			}
			if file.ContentType() != kind || string(data) != "Hello World" || base64.StdEncoding.EncodeToString(data) != "SGVsbG8gV29ybGQ=" {
				t.Fatalf("type=%v data=%q", file.ContentType(), data)
			}
		})
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: batch generated file downloads > cancels in-flight downloads on %s
func TestTSPortCodexMedia2BatchDownloadCancellation(t *testing.T) {
	for _, mode := range []string{"abort", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, watchdog := context.WithTimeout(t.Context(), 5*time.Second)
				defer watchdog()
				ctx, abort := context.WithCancelCause(ctx)
				defer abort(nil)
				started := make(chan context.Context, 1)
				codexBatchFileTransport(t, r88provcRoundTrip(func(req *http.Request) (*http.Response, error) {
					started <- req.Context()
					<-req.Context().Done()
					return nil, context.Cause(req.Context())
				}))
				opts := GetBatchResultsOptions{Provider: codexBatchFileProvider("file"), Batch: codexBatchReference()}
				if mode == "timeout" {
					delay := 100 * time.Millisecond
					opts.Timeout = &delay
				}
				stream, err := ExperimentalGetBatchResults(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = stream.Close() }()
				out := make(chan error, 1)
				go func() { _, err := stream.Next(); out <- err }()
				var signal context.Context
				select {
				case signal = <-started:
				case <-ctx.Done():
					t.Fatal("download did not start")
				}
				if signal == nil || signal.Done() == nil || signal.Err() != nil {
					t.Fatalf("download signal=%v", signal)
				}
				if mode == "abort" {
					abort(errors.New("cancelled"))
				}
				select {
				case err := <-out:
					if err == nil || signal.Err() == nil {
						t.Fatalf("result=%v signal=%v", err, signal.Err())
					}
				case <-time.After(time.Second):
					t.Fatal("download did not settle after cancellation")
				}
			})
		})
	}
}
