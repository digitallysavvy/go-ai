package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > applies the factory maxLineBytes setting of %s
// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > incrementally parses Responses results across chunk boundaries
// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > errors the result stream when a JSONL line is malformed
// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > streams output and error files after retrieving fresh batch metadata
// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > batch result lifecycle > fails an invalid item and continues with later results
func TestOpenAIBatchRecordedResults(t *testing.T) {
	const prefix = "OpenAI batch service > "
	recordings := make(map[string]tsfixture.WireTest)
	for _, fixture := range tsfixture.LoadWire(t, "../testdata/tswire/openai__openai-batch.jsonl.gz") {
		recordings[strings.TrimPrefix(fixture.Test, prefix)] = fixture
	}

	for _, test := range []struct {
		name         string
		maxLineBytes int
		refresh      bool
		check        func(*testing.T, provider.BatchV4ItemResultStream)
	}{
		{"incrementally parses Responses results across chunk boundaries", 0, false, checkOpenAIBatchRecordedChunks},
		{"batch result lifecycle > fails an invalid item and continues with later results", 0, false, func(t *testing.T, stream provider.BatchV4ItemResultStream) {
			item := nextOpenAIBatchRecordedItem(t, stream)
			want := provider.BatchError{Message: "OpenAI returned an invalid Responses batch result.", Code: "invalid_response"}
			if item.ID != "invalid" || item.Status != provider.BatchItemFailed || item.TextResult != nil || !reflect.DeepEqual(item.Error, &want) {
				t.Fatalf("invalid item = %+v, error = %+v", item, item.Error)
			}
			checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "valid", "Paris")
			checkOpenAIBatchRecordedEOF(t, stream)
		}},
		{"errors the result stream when a JSONL line is malformed", 0, false, func(t *testing.T, stream provider.BatchV4ItemResultStream) {
			checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "france", "Paris")
			item, err := stream.Next()
			if parseErr, ok := errors.AsType[*providererrors.JSONParseError](err); item != nil || !ok || parseErr.Text != "{not json}" {
				t.Fatalf("malformed row: item = %+v, error = %v", item, err)
			}
			if repeatedItem, repeatedErr := stream.Next(); repeatedItem != nil || repeatedErr != err || stream.Err() != err {
				t.Fatalf("stream did not retain terminal error, Next = (%+v, %v), Err = %v", repeatedItem, repeatedErr, stream.Err())
			}
		}},
		{"applies the factory maxLineBytes setting of 4096", 4096, false, func(t *testing.T, stream provider.BatchV4ItemResultStream) {
			checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "france", "Paris")
			checkOpenAIBatchRecordedEOF(t, stream)
		}},
		{"applies the factory maxLineBytes setting of 16", 16, false, func(t *testing.T, stream provider.BatchV4ItemResultStream) {
			item, err := stream.Next()
			if downloadErr, ok := errors.AsType[*providererrors.DownloadError](err); item != nil || !ok ||
				downloadErr.Message != "JSON Lines response exceeded maximum line size of 16 bytes." ||
				downloadErr.URL != "https://api.openai.com/v1/files/file-output/content" {
				t.Fatalf("oversized row: item = %+v, error = %v", item, err)
			}
			if stream.Err() != err {
				t.Fatalf("stream.Err() = %v, want %v", stream.Err(), err)
			}
		}},
		{"forwards the abort signal when retrieving results", 0, false, nil},
		{"streams output and error files after retrieving fresh batch metadata", 0, true, checkOpenAIBatchRecordedErrors},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, ok := recordings[test.name]
			if !ok {
				t.Fatal("missing pinned wire recording")
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var requestContexts []context.Context
			batch := New(Config{
				APIKey:               "test-api-key",
				BaseURL:              DefaultBaseURL,
				BatchResultDownloads: providerutils.BatchResultDownloads{MaxLineBytes: test.maxLineBytes},
				HTTPClient: &http.Client{Transport: r101integRoundTrip(func(req *http.Request) (*http.Response, error) {
					requestIndex := len(requestContexts)
					requestContexts = append(requestContexts, req.Context())
					if requestIndex >= len(fixture.HTTP) {
						t.Fatalf("unexpected request %s %s", req.Method, req.URL)
					}
					exchange := fixture.HTTP[requestIndex]
					if req.Method != exchange.Method || req.URL.String() != exchange.URL {
						t.Fatalf("request %d = %s %s, want %s %s", requestIndex, req.Method, req.URL, exchange.Method, exchange.URL)
					}
					response := exchange.Response
					headers := make(http.Header, len(response.Headers))
					for key, value := range response.Headers {
						headers.Set(key, value)
					}
					var reader io.Reader
					switch response.Type {
					case "json-value":
						body, err := json.Marshal(response.Body)
						if err != nil {
							t.Fatal(err)
						}
						reader = bytes.NewReader(body)
					case "stream-chunks":
						chunks := make([]io.Reader, 0, len(response.Chunks))
						for _, chunk := range response.Chunks {
							chunks = append(chunks, strings.NewReader(chunk))
						}
						reader = io.MultiReader(chunks...)
					default:
						t.Fatalf("unexpected response type %q", response.Type)
					}
					return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(reader)}, nil
				})},
			}).ExperimentalBatch()

			opts := provider.BatchV4OperationOptions{BatchID: "batch_123"}
			if test.refresh {
				if _, err := batch.DoGetBatchStatus(ctx, opts); err != nil {
					t.Fatal(err)
				}
			}
			stream, err := batch.DoGetBatchResults(ctx, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := stream.Close(); err != nil {
					t.Error(err)
				}
			}()

			if test.check == nil {
				// Finish reading the item so both requests have started. The
				// file context must still be live until the caller cancels.
				checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "france", "Paris")
				for i, requestContext := range requestContexts {
					if requestContext.Err() != nil {
						t.Errorf("request %d context was already done: %v", i, requestContext.Err())
					}
				}
				cancel()
				for i, requestContext := range requestContexts {
					if !errors.Is(requestContext.Err(), context.Canceled) {
						t.Errorf("request %d context error = %v, want context.Canceled", i, requestContext.Err())
					}
				}
			} else {
				test.check(t, stream)
			}
			if len(requestContexts) != len(fixture.HTTP) {
				t.Errorf("requests = %d, want %d", len(requestContexts), len(fixture.HTTP))
			}
		})
	}
}

func nextOpenAIBatchRecordedItem(t *testing.T, stream provider.BatchV4ItemResultStream) *provider.BatchV4ItemResult {
	t.Helper()
	item, err := stream.Next()
	if err != nil || item == nil {
		t.Fatalf("Next = (%+v, %v), want item", item, err)
	}
	return item
}

func checkOpenAIBatchRecordedText(t *testing.T, item *provider.BatchV4ItemResult, id, text string) *types.GenerateResult {
	t.Helper()
	if item.ID != id || item.Type != provider.BatchRequestTypeText || item.Status != provider.BatchItemSucceeded || item.TextResult == nil || item.Error != nil {
		t.Fatalf("item = %+v, want successful text item %q", item, id)
	}
	result := item.TextResult
	if want := []types.ContentPart{types.TextContent{Text: text}}; !reflect.DeepEqual(result.Content, want) {
		t.Fatalf("item %q content = %#v, want %#v", id, result.Content, want)
	}
	return result
}

func checkOpenAIBatchRecordedEOF(t *testing.T, stream provider.BatchV4ItemResultStream) {
	t.Helper()
	if item, err := stream.Next(); item != nil || err != io.EOF || stream.Err() != nil {
		t.Fatalf("Next = (%+v, %v), Err = %v, want clean EOF", item, err, stream.Err())
	}
}

func checkOpenAIBatchRecordedChunks(t *testing.T, stream provider.BatchV4ItemResultStream) {
	t.Helper()
	result := checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "france", "Paris")
	if result.FinishReason != types.FinishReasonStop || result.RawFinishReason != "" {
		t.Errorf("finish reason = (%q, %q)", result.FinishReason, result.RawFinishReason)
	}
	usage := result.Usage
	if usage.InputDetails == nil || usage.OutputDetails == nil {
		t.Fatalf("missing token details: %+v", usage)
	}
	for _, token := range []struct {
		name string
		got  *int64
		want int64
	}{
		{"input total", usage.InputTokens, 10},
		{"input without cache", usage.InputDetails.NoCacheTokens, 8},
		{"input cache read", usage.InputDetails.CacheReadTokens, 2},
		{"output total", usage.OutputTokens, 3},
		{"output text", usage.OutputDetails.TextTokens, 2},
		{"output reasoning", usage.OutputDetails.ReasoningTokens, 1},
	} {
		if token.got == nil || *token.got != token.want {
			t.Errorf("%s tokens = %v, want %d", token.name, token.got, token.want)
		}
	}
	response := result.ResponseMetadata
	if response == nil || response.ID != "resp_123" || response.ModelID != "gpt-5.6" || !response.Timestamp.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("response metadata = %+v", response)
	}
	metadata, ok := result.ProviderMetadata["openai"].(map[string]interface{})
	if !ok || metadata["responseId"] != "resp_123" || metadata["serviceTier"] != "default" {
		t.Fatalf("OpenAI metadata = %#v", metadata)
	}
	diagnostics, err := json.Marshal(metadata["promptCacheDiagnostics"])
	if err != nil || string(diagnostics) != `{"cache_missed_tokens":1200,"reason":"input_changed","type":"cache_miss"}` {
		t.Errorf("cache diagnostics = %s, error = %v", diagnostics, err)
	}
	transformations, err := json.Marshal(metadata["inputTransformations"])
	if err != nil || string(transformations) != `[{"action":"removed","id":"rs_1","reason":"prefix_mismatch","type":"reasoning"}]` {
		t.Errorf("input transformations = %s, error = %v", transformations, err)
	}

	checkOpenAIBatchRecordedText(t, nextOpenAIBatchRecordedItem(t, stream), "germany", "Berlin")
	checkOpenAIBatchRecordedEOF(t, stream)
}

func checkOpenAIBatchRecordedErrors(t *testing.T, stream provider.BatchV4ItemResultStream) {
	t.Helper()
	for _, want := range []provider.BatchV4ItemResult{
		{ID: "http-error", Status: provider.BatchItemFailed, Error: &provider.BatchError{Message: "Invalid request.", Type: "invalid_request_error", Code: "invalid_request", StatusCode: 400}},
		{ID: "cancelled", Status: provider.BatchItemCancelled, Error: &provider.BatchError{Message: "Batch cancelled.", Code: "batch_cancelled"}},
		{ID: "expired", Status: provider.BatchItemExpired, Error: &provider.BatchError{Message: "Batch expired.", Code: "batch_expired"}},
		{ID: "failed", Status: provider.BatchItemFailed, Error: &provider.BatchError{Message: "Request timed out.", Code: "request_timeout"}},
	} {
		want.Type = provider.BatchRequestTypeText
		got := nextOpenAIBatchRecordedItem(t, stream)
		if !reflect.DeepEqual(got, &want) {
			t.Errorf("item %q = %+v, error = %+v, want %+v, error = %+v", want.ID, got, got.Error, want, want.Error)
		}
	}
	checkOpenAIBatchRecordedEOF(t, stream)
}
