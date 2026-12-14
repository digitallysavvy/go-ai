package openai

import (
	"context"
	"encoding/json"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func openaiIntPtr(v int) *int { return &v }

// Ported from packages/openai/src/openai-batch.test.ts.

func openaiTextBatchRequest(id, modelID, prompt string) provider.BatchV4Request {
	return provider.BatchV4Request{
		Type: provider.BatchRequestTypeText,
		Text: &provider.TextBatchV4Request{
			ID:      id,
			ModelID: modelID,
			Options: provider.GenerateOptions{Prompt: types.Prompt{Text: prompt}},
		},
	}
}

func TestOpenAIBatch_Metadata(t *testing.T) {
	p := New(Config{APIKey: "k"})
	b := p.ExperimentalBatch()
	if b.SpecificationVersion() != "v4" {
		t.Fatalf("SpecificationVersion = %q", b.SpecificationVersion())
	}
	if b.Provider() != "openai.batch" {
		t.Fatalf("Provider = %q, want openai.batch", b.Provider())
	}
	if len(b.SupportedURLs()) == 0 {
		t.Fatal("SupportedURLs should not be empty")
	}
}

func TestOpenAIBatch_RejectsUnsupportedRequestType(t *testing.T) {
	p := New(Config{APIKey: "k"})
	b := p.ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{ID: "image-1"}}},
	})
	if err == nil || !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenAIBatch_RejectsMixedModels(t *testing.T) {
	p := New(Config{APIKey: "k"})
	b := p.ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{
			openaiTextBatchRequest("a", "gpt-5.6", "Hello"),
			openaiTextBatchRequest("b", "gpt-4o", "World"),
		},
	})
	if err == nil {
		t.Fatal("expected an error for mixed models")
	}
}

func TestOpenAIBatch_CreatesBatchFromPreparedJSONL(t *testing.T) {
	var uploadForm map[string]string
	var uploadFileName string
	var uploadFileContent string
	var batchCreateBody map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/files":
			uploadForm, uploadFileName, uploadFileContent = decodeMultipartFieldsAndFile(t, r)
			_, _ = w.Write([]byte(`{"id":"file-input","object":"file","filename":"batch.jsonl","purpose":"batch","expires_at":1700172800}`))
		case "/batches":
			_ = json.NewDecoder(r.Body).Decode(&batchCreateBody)
			_, _ = w.Write([]byte(`{"id":"batch_123","status":"validating","output_file_id":null,"error_file_id":null,"created_at":1700000000,"expires_at":1700086400,"request_counts":{"total":2,"completed":0,"failed":0},"errors":null}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()

	germanyReq := openaiTextBatchRequest("germany", "gpt-5.6", "What is the capital of Germany?")
	germanyReq.Text.Options.TopK = openaiIntPtr(10)

	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{
			openaiTextBatchRequest("france", "gpt-5.6", "What is the capital of France?"),
			germanyReq,
		},
		WebhookURL: "https://example.com/batch-webhook",
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}

	if result.BatchID != "batch_123" {
		t.Fatalf("BatchID = %q", result.BatchID)
	}
	if result.Status != provider.BatchStatusPending || result.RawStatus != "validating" {
		t.Fatalf("Status = %+v", result.BatchV4Status)
	}
	if result.RequestCounts == nil || result.RequestCounts.Total != 2 || result.RequestCounts.Pending != 2 {
		t.Fatalf("RequestCounts = %+v", result.RequestCounts)
	}
	meta, _ := result.ProviderMetadata["openai"].(map[string]interface{})
	if meta["inputFileId"] != "file-input" {
		t.Fatalf("providerMetadata = %+v", meta)
	}
	if _, ok := meta["inputFileExpiresAt"]; !ok {
		t.Fatal("inputFileExpiresAt should be present when the upload response carries an expiry")
	}

	foundWebhookWarning := false
	foundTopKWarning := false
	for _, w := range result.Warnings {
		if w.Warning.Feature == "webhookUrl" {
			foundWebhookWarning = true
		}
		if w.RequestID == "germany" && w.Warning.Feature == "topK" {
			foundTopKWarning = true
		}
	}
	if !foundWebhookWarning {
		t.Fatalf("warnings = %+v, want a webhookUrl warning", result.Warnings)
	}
	if !foundTopKWarning {
		t.Fatalf("warnings = %+v, want a topK warning for the germany request", result.Warnings)
	}

	if uploadForm["purpose"] != "batch" || uploadForm["expires_after[anchor]"] != "created_at" || uploadForm["expires_after[seconds]"] != "172800" {
		t.Fatalf("upload form = %+v", uploadForm)
	}
	if uploadFileName != "batch.jsonl" {
		t.Fatalf("upload filename = %q", uploadFileName)
	}

	lines := strings.Split(strings.TrimSpace(uploadFileContent), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	var franceLine map[string]interface{}
	if err := json.Unmarshal([]byte(lines[0]), &franceLine); err != nil {
		t.Fatalf("unmarshal line 0: %v", err)
	}
	if franceLine["custom_id"] != "france" || franceLine["method"] != "POST" || franceLine["url"] != "/v1/responses" {
		t.Fatalf("line 0 = %+v", franceLine)
	}
	body, _ := franceLine["body"].(map[string]interface{})
	if body["model"] != "gpt-5.6" {
		t.Fatalf("line 0 body = %+v", body)
	}

	if batchCreateBody["input_file_id"] != "file-input" || batchCreateBody["endpoint"] != "/v1/responses" || batchCreateBody["completion_window"] != "24h" {
		t.Fatalf("batch create body = %+v", batchCreateBody)
	}
}

// TestOpenAIBatch_ThreadsContextToFileUploadAndBatchCreation ports TS
// "forwards the abort signal to file upload and batch creation"
// (openai-batch.test.ts:393): doStartBatch makes two HTTP calls (upload the
// JSONL input file, then create the batch), and TS asserts both fetch calls
// carry the same AbortSignal. Go has no AbortSignal option; the equivalent
// mechanism is ctx. This cancels ctx from inside the /files handler (after
// the upload response is already in flight) so that by the time DoStartBatch
// issues the second HTTP call to POST /batches, ctx is already done -
// proving both calls use the same context rather than the second one
// deriving a fresh background context.
func TestOpenAIBatch_ThreadsContextToFileUploadAndBatchCreation(t *testing.T) {
	var batchCalls atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/files":
			_, _ = w.Write([]byte(`{"id":"file-input","object":"file"}`))
			cancel()
		case "/batches":
			batchCalls.Add(1)
			_, _ = w.Write([]byte(`{"id":"batch_123","status":"validating","created_at":1700000000,"expires_at":1700086400}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()

	_, err := b.DoStartBatch(ctx, provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{
			openaiTextBatchRequest("france", "gpt-5.6", "What is the capital of France?"),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("err = %v, want a context canceled error", err)
	}
	if got := batchCalls.Load(); got != 0 {
		t.Fatalf("POST /batches should not have been attempted once ctx was canceled during upload, got %d call(s)", got)
	}
}

func TestOpenAIBatch_OmitsInputFileExpiresAtWhenAbsent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			_, _ = w.Write([]byte(`{"id":"file-input","object":"file"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":null,"error_file_id":null}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{openaiTextBatchRequest("a", "gpt-5.6", "Hi")},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	meta, _ := result.ProviderMetadata["openai"].(map[string]interface{})
	if _, ok := meta["inputFileExpiresAt"]; ok {
		t.Fatalf("inputFileExpiresAt should be omitted, got %+v", meta)
	}
}

func TestOpenAIBatch_AppliesInputFileExpiresAfterProviderOption(t *testing.T) {
	var uploadForm map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			uploadForm = decodeMultipartFields(t, r)
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed"}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests:        []provider.BatchV4Request{openaiTextBatchRequest("a", "gpt-5.6", "Hi")},
		ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"inputFileExpiresAfter": float64(3600)}},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	if uploadForm["expires_after[seconds]"] != "3600" {
		t.Fatalf("form = %+v", uploadForm)
	}
}

func TestOpenAIBatch_WarnsOnUnsupportedProviderTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed"}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	req := openaiTextBatchRequest("a", "gpt-5.6", "Hi")
	req.Text.Options.Tools = []types.Tool{
		{Type: types.ToolTypeProviderDefined, Name: "image_generation", ProviderID: "openai.image_generation"},
	}
	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{req}})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	found := false
	for _, w := range result.Warnings {
		if strings.Contains(w.Warning.Feature, "image_generation") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %+v, want a warning about the unconvertible provider tool", result.Warnings)
	}
}

func TestBatchWarnsForUnsupportedHostedTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed"}`))
	}))
	defer srv.Close()

	b := New(Config{APIKey: "k", BaseURL: srv.URL}).ExperimentalBatch()
	req := openaiTextBatchRequest("a", "gpt-5.6", "Hi")
	// Typed hosted tools carry the id in Name and ProviderExecuted, not Type.
	req.Text.Options.Tools = []types.Tool{openaitool.ImageGeneration(openaitool.ImageGenerationConfig{}), openaitool.WebSearch(openaitool.WebSearchConfig{})}
	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{req}})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0].Warning.Feature, "image_generation") {
		t.Fatalf("warnings = %+v, want exactly one for image_generation", result.Warnings)
	}
}

func TestOpenAIBatch_CancelsBatch(t *testing.T) {
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"cancelling"}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch().(provider.BatchV4Canceller)
	_, err := b.DoCancelBatch(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoCancelBatch: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/batches/batch_123/cancel" {
		t.Fatalf("method=%s path=%s", gotMethod, gotPath)
	}
}

func TestOpenAIBatch_ListsAndNormalizesBatches(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id":"batch_123","status":"in_progress","request_counts":{"total":3,"completed":1,"failed":0},"created_at":1700000000,"expires_at":1700086400},
				{"id":"batch_122","status":"completed","request_counts":{"total":2,"completed":2,"failed":0},"created_at":1700000000,"expires_at":1700086400}
			],
			"has_more": true, "last_id": "batch_122"
		}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch().(provider.BatchV4Lister)
	result, err := b.DoListBatches(t.Context(), provider.BatchV4ListOptions{Limit: intPtr(2), Cursor: "batch_122"})
	if err != nil {
		t.Fatalf("DoListBatches: %v", err)
	}
	if !strings.Contains(gotQuery, "limit=2") || !strings.Contains(gotQuery, "after=batch_122") {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(result.Batches) != 2 {
		t.Fatalf("Batches = %+v", result.Batches)
	}
	if result.Batches[0].Status != provider.BatchStatusPending || result.Batches[0].RequestCounts.Pending != 2 {
		t.Fatalf("Batches[0] = %+v", result.Batches[0])
	}
	if result.Batches[1].Status != provider.BatchStatusCompleted {
		t.Fatalf("Batches[1] = %+v", result.Batches[1])
	}
	if result.NextCursor != "batch_122" {
		t.Fatalf("NextCursor = %q", result.NextCursor)
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > omits the next cursor when there are no more batches
func TestOpenAIBatch_OmitsNextCursorWhenNoMore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[],"has_more":false,"last_id":null}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch().(provider.BatchV4Lister)
	result, err := b.DoListBatches(t.Context(), provider.BatchV4ListOptions{})
	if err != nil {
		t.Fatalf("DoListBatches: %v", err)
	}
	if result.NextCursor != "" || len(result.Batches) != 0 {
		t.Fatalf("result = %+v", result)
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > maps status %s to %s
func TestOpenAIBatch_MapsStatuses(t *testing.T) {
	cases := []struct {
		raw  string
		want provider.BatchStatusValue
	}{
		{"validating", provider.BatchStatusPending},
		{"in_progress", provider.BatchStatusPending},
		{"finalizing", provider.BatchStatusPending},
		{"cancelling", provider.BatchStatusPending},
		{"completed", provider.BatchStatusCompleted},
		{"failed", provider.BatchStatusFailed},
		{"expired", provider.BatchStatusFailed},
		{"cancelled", provider.BatchStatusFailed},
		{"future_status", provider.BatchStatusPending},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"batch_123","status":"` + tc.raw + `"}`))
		}))
		p := New(Config{APIKey: "k", BaseURL: srv.URL})
		b := p.ExperimentalBatch()
		status, err := b.DoGetBatchStatus(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
		srv.Close()
		if err != nil {
			t.Fatalf("status %s: %v", tc.raw, err)
		}
		if status.Status != tc.want || status.RawStatus != tc.raw {
			t.Fatalf("status %s: got %+v", tc.raw, status)
		}
	}
}

func TestOpenAIBatch_NormalizesCountsTimestampsAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"failed","request_counts":{"total":5,"completed":2,"failed":1},"errors":{"data":[{"code":"invalid_request","message":"Invalid input file."}]},"created_at":1700000000,"expires_at":1700086400}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	status, err := b.DoGetBatchStatus(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchStatus: %v", err)
	}
	if status.RequestCounts.Total != 5 || status.RequestCounts.Pending != 2 || status.RequestCounts.Completed != 2 || status.RequestCounts.Failed != 1 {
		t.Fatalf("RequestCounts = %+v", status.RequestCounts)
	}
	if status.Error == nil || status.Error.Code != "invalid_request" || status.Error.Message != "Invalid input file." {
		t.Fatalf("Error = %+v", status.Error)
	}
}

// TestOpenAIBatch_OmitsInconsistentOrMissingRequestCounts mirrors TS
// normalizeBatchRequestCounts's "returns undefined for invalid counts"
// cases: a partial or negative request_counts block must be omitted
// entirely, not surfaced with fabricated/negative values. (OpenAI's
// `pending` is always derived as total-completed-failed, so it can never
// disagree with `total` by construction; the only way normalization can
// fail here is a missing or negative count.)
func TestOpenAIBatch_OmitsInconsistentOrMissingRequestCounts(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"negative completed", `{"id":"batch_123","status":"failed","request_counts":{"total":2,"completed":-1,"failed":0}}`},
		{"missing total", `{"id":"batch_123","status":"failed","request_counts":{"completed":1,"failed":0}}`},
		{"no request_counts", `{"id":"batch_123","status":"failed"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			p := New(Config{APIKey: "k", BaseURL: srv.URL})
			b := p.ExperimentalBatch()
			status, err := b.DoGetBatchStatus(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
			if err != nil {
				t.Fatalf("DoGetBatchStatus: %v", err)
			}
			if status.RequestCounts != nil {
				t.Fatalf("RequestCounts = %+v, want nil", status.RequestCounts)
			}
		})
	}
}

func TestOpenAIBatch_AcceptsIncompleteErrorDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"failed","errors":{"data":[{"code":"invalid_request"}]}}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	status, err := b.DoGetBatchStatus(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchStatus: %v", err)
	}
	if status.Error == nil || status.Error.Code != "invalid_request" || status.Error.Message != "OpenAI batch failed." {
		t.Fatalf("Error = %+v", status.Error)
	}
}

func responsesResultBodyJSON(id, text string) string {
	return `{"custom_id":"` + id + `","response":{"status_code":200,"request_id":"openai-` + id + `","body":{"id":"resp_123","created_at":1700000000,"model":"gpt-5.6","output":[{"type":"message","role":"assistant","id":"msg_123","content":[{"type":"output_text","text":"` + text + `","annotations":[]}]}],"usage":{"input_tokens":10,"output_tokens":3}}},"error":null}`
}

func TestOpenAIBatch_StreamsResults(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output","error_file_id":"file-errors"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(responsesResultBodyJSON("france", "Paris") + "\n"))
	})
	mux.HandleFunc("/files/file-errors/content", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"custom_id":"failed-1","response":null,"error":{"code":"batch_cancelled","message":"cancelled"}}` + "\n"))
	})

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()

	items := map[string]*provider.BatchV4ItemResult{}
	for {
		item, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		items[item.ID] = item
	}

	if got := items["france"]; got == nil || got.Status != provider.BatchItemSucceeded || got.TextResult == nil || got.TextResult.Text != "Paris" {
		t.Fatalf("france = %+v", got)
	}
	if got := items["failed-1"]; got == nil || got.Status != provider.BatchItemCancelled {
		t.Fatalf("failed-1 = %+v", got)
	}
}

func TestOpenAIBatch_PreservesReasoningOutput(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":"resp_123","created_at":1700000000,"model":"gpt-5.6","output":[` +
			`{"type":"reasoning","id":"reasoning-123","encrypted_content":"encrypted-reasoning","summary":[{"type":"summary_text","text":"I should answer directly."}]},` +
			`{"type":"message","role":"assistant","id":"msg_123","content":[{"type":"output_text","text":"Paris","annotations":[]}]}` +
			`],"usage":{"input_tokens":10,"output_tokens":3}}`
		line := `{"custom_id":"reasoning","response":{"status_code":200,"body":` + body + `},"error":null}`
		_, _ = w.Write([]byte(line + "\n"))
	})

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()

	item, err := stream.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if item.Status != provider.BatchItemSucceeded {
		t.Fatalf("item = %+v", item)
	}
	var foundReasoning, foundText bool
	for _, c := range item.TextResult.Content {
		if rc, ok := c.(types.ReasoningContent); ok {
			foundReasoning = true
			if rc.Text != "I should answer directly." || rc.EncryptedContent != "encrypted-reasoning" {
				t.Fatalf("reasoning content = %+v", rc)
			}
		}
		if tc, ok := c.(types.TextContent); ok && tc.Text == "Paris" {
			foundText = true
		}
	}
	if !foundReasoning || !foundText {
		t.Fatalf("content = %+v", item.TextResult.Content)
	}
}

func TestOpenAIBatch_ErrorsStreamOnMalformedJSONLine(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(responsesResultBodyJSON("france", "Paris") + "\n{not json}\n"))
	})

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()

	item, err := stream.Next()
	if err != nil {
		t.Fatalf("Next (line 1): %v", err)
	}
	if item.ID != "france" || item.Status != provider.BatchItemSucceeded {
		t.Fatalf("item = %+v", item)
	}
	_, err = stream.Next()
	if err == nil || err == io.EOF {
		t.Fatalf("expected a JSON parse error on the malformed line, got %v", err)
	}
}

func TestOpenAIBatch_RejectsResultRetrievalWhilePending(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"in_progress"}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	_, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err == nil {
		t.Fatal("expected an error while pending")
	}
}

func TestOpenAIBatch_RejectsCompletedBatchWithoutOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":null,"error_file_id":null}`))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	_, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err == nil {
		t.Fatal("expected an error for a completed batch without output")
	}
}

func TestOpenAIBatch_FailedResultsAndUnsupportedItemsDontStopStream(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		lines := []string{
			responsesResultBodyJSON("ok", "Paris"),
			`{"custom_id":"http-error","response":{"status_code":429,"body":{"error":{"message":"rate limited","type":"rate_limit_error"}}},"error":null}`,
			`{"custom_id":"no-response","response":null,"error":null}`,
		}
		_, _ = w.Write([]byte(strings.Join(lines, "\n") + "\n"))
	})

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()

	items := map[string]*provider.BatchV4ItemResult{}
	for {
		item, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		items[item.ID] = item
	}
	if got := items["ok"]; got == nil || got.Status != provider.BatchItemSucceeded {
		t.Fatalf("ok = %+v", got)
	}
	if got := items["http-error"]; got == nil || got.Status != provider.BatchItemFailed || got.Error.Message != "rate limited" || got.Error.StatusCode != 429 {
		t.Fatalf("http-error = %+v", got)
	}
	if got := items["no-response"]; got == nil || got.Status != provider.BatchItemFailed || got.Error.Code != "invalid_batch_result" {
		t.Fatalf("no-response = %+v", got)
	}
}

// TestOpenAIBatch_UnsupportedOutputItemTypeFailsItemWithoutStoppingStream
// ports the core of TS "preserves tool calls and fails unsupported items
// without stopping later results" (openai-batch.test.ts:1005-1215): an
// output item whose type the batch converter doesn't recognize
// (image_generation_call, standing in for any future/unimplemented type)
// must fail that item with an "unsupported_content" error instead of
// silently returning an incomplete "succeeded" result, and must not stop
// later items in the stream from being processed.
//
// file_search_call/code_interpreter_call are deliberately not exercised
// here: TS's batch-local allowlist treats them as known-good (they succeed
// with populated tool-call/tool-result content), but Go's shared
// ResponsesLanguageModel.convertResponse does not yet implement those two
// item types (tracked separately; see FOLLOWUP_TRACKER.md P1-5c item 1) —
// including them here would just document that pre-existing, differently
// scoped gap rather than this fix.
func TestOpenAIBatch_UnsupportedOutputItemTypeFailsItemWithoutStoppingStream(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		lines := []string{
			`{"custom_id":"function-call","response":{"status_code":200,"body":{"id":"resp_1","created_at":1700000000,"model":"gpt-5.6","output":[{"type":"function_call","id":"function-call","call_id":"call-123","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}],"usage":{"input_tokens":1,"output_tokens":1}}},"error":null}`,
			`{"custom_id":"image","response":{"status_code":200,"body":{"id":"resp_2","created_at":1700000000,"model":"gpt-5.6","output":[{"type":"image_generation_call","id":"image-123","result":"aW1hZ2U="}],"usage":{"input_tokens":1,"output_tokens":1}}},"error":null}`,
			responsesResultBodyJSON("valid", "Paris"),
		}
		_, _ = w.Write([]byte(strings.Join(lines, "\n") + "\n"))
	})

	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()

	items := map[string]*provider.BatchV4ItemResult{}
	for {
		item, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		items[item.ID] = item
	}

	if got := items["function-call"]; got == nil || got.Status != provider.BatchItemSucceeded ||
		got.TextResult == nil || len(got.TextResult.ToolCalls) != 1 || got.TextResult.ToolCalls[0].ToolName != "get_weather" {
		t.Fatalf("function-call = %+v", got)
	}
	image := items["image"]
	if image == nil || image.Status != provider.BatchItemFailed || image.Error == nil {
		t.Fatalf("image = %+v", image)
	}
	if image.Error.Code != "unsupported_content" {
		t.Fatalf("image.Error.Code = %q, want unsupported_content", image.Error.Code)
	}
	wantMsg := `OpenAI returned an unsupported "image_generation_call" output item in an AI SDK text batch.`
	if image.Error.Message != wantMsg {
		t.Fatalf("image.Error.Message = %q, want %q", image.Error.Message, wantMsg)
	}
	if got := items["valid"]; got == nil || got.Status != provider.BatchItemSucceeded {
		t.Fatalf("valid = %+v", got)
	}
}

// --- test helpers shared with files_api_v4_test.go are reused via
// decodeMultipartFields/decodeMultipartFieldsAndFile.

func intPtr(v int) *int { return &v }

func TestOpenAIBatchInputFileExpiresAfterOptions(t *testing.T) {
	opts := func(key string, v interface{}) map[string]interface{} {
		return map[string]interface{}{key: map[string]interface{}{"inputFileExpiresAfter": v}}
	}
	cases := []struct {
		name     string
		provider string
		options  map[string]interface{}
		want     int
		wantErr  bool
	}{
		{"default", "openai", nil, 172800, false},
		{"openai key", "openai", opts("openai", float64(3600)), 3600, false},
		{"azure key ignored for openai", "openai", opts("azure", float64(3600)), 172800, false},
		{"azure key wins for azure", "azure.responses", map[string]interface{}{
			"azure":  map[string]interface{}{"inputFileExpiresAfter": float64(7200)},
			"openai": map[string]interface{}{"inputFileExpiresAfter": float64(3600)},
		}, 7200, false},
		{"azure falls back to openai", "azure.responses", opts("openai", float64(3600)), 3600, false},
		{"too small", "openai", opts("openai", float64(100)), 0, true},
		{"too large", "openai", opts("openai", float64(2_592_001)), 0, true},
		{"not an integer", "openai", opts("openai", 3600.5), 0, true},
		{"not a number", "openai", opts("openai", "3600"), 0, true},
	}
	for _, tc := range cases {
		got, err := openaiBatchInputFileExpiresAfter(tc.provider, tc.options)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("%s: got (%d, %v), want (%d, err=%v)", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

// Batch calls send the provider headers merged with the per-call headers on
// every request (file upload, batch create, status, list, cancel).
func TestOpenAIBatchSendsProviderAndCallHeaders(t *testing.T) {
	seen := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.Method+" "+r.URL.Path] = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/files":
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
		case r.URL.Path == "/batches" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":[],"has_more":false}`))
		default:
			_, _ = w.Write([]byte(`{"id":"batch_123","status":"in_progress"}`))
		}
	}))
	defer srv.Close()

	p := New(Config{APIKey: "k", BaseURL: srv.URL, Headers: map[string]string{"X-Provider": "p", "X-Both": "provider"}})
	b := NewBatch(p)
	h := map[string]string{"X-Call": "c", "X-Both": "call"}
	ctx := t.Context()
	if _, err := b.DoStartBatch(ctx, provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{openaiTextBatchRequest("a", "gpt-5.6", "Hi")}, Headers: h}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DoGetBatchStatus(ctx, provider.BatchV4OperationOptions{BatchID: "batch_123", Headers: h}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DoCancelBatch(ctx, provider.BatchV4OperationOptions{BatchID: "batch_123", Headers: h}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DoListBatches(ctx, provider.BatchV4ListOptions{Headers: h}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"POST /files", "POST /batches", "GET /batches/batch_123", "POST /batches/batch_123/cancel", "GET /batches"} {
		hd, ok := seen[key]
		if !ok {
			t.Errorf("no request %s (saw %v)", key, seen)
			continue
		}
		if hd.Get("Authorization") != "Bearer k" || hd.Get("X-Provider") != "p" || hd.Get("X-Call") != "c" || hd.Get("X-Both") != "call" {
			t.Errorf("%s headers = %v", key, hd)
		}
	}
	if ct := seen["POST /files"].Get("Content-Type"); !strings.HasPrefix(ct, "multipart/form-data; boundary=") {
		t.Errorf("upload content-type = %q", ct)
	}
	if ct := seen["POST /batches"].Get("Content-Type"); ct != "application/json" {
		t.Errorf("create content-type = %q", ct)
	}
}

// Ported from the TS batch-local result conversion (convertOpenAIBatchResult):
// it only reads output_text, so there are no sources/citations/message metadata;
// hosted web/file search and code interpreter calls are dynamic; logprobs and
// the response id/timestamp/model are part of the result.
func TestOpenAIBatchResultShapeMatchesTSBatchConverter(t *testing.T) {
	body := `{"id":"resp_1","created_at":1700000000,"model":"gpt-5.6","service_tier":"flex","output":[
	  {"type":"file_search_call","id":"fs","queries":["q"],"results":[{"attributes":{},"file_id":"file_1","filename":"a.md","score":0.9,"text":"t"}]},
	  {"type":"web_search_call","id":"ws","status":"completed","action":{"type":"search","query":"x"}},
	  {"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"hi","annotations":[{"type":"url_citation","url":"https://a.test","title":"A","start_index":0,"end_index":2}],"logprobs":[{"token":"a","logprob":-1,"top_logprobs":[]}]}]}
	],"usage":{"input_tokens":1,"output_tokens":2}}`
	res, berr := convertOpenAIBatchResponseBodyBytes(json.RawMessage(body))
	if berr != nil {
		t.Fatalf("convert: %+v", berr)
	}
	var kinds []string
	for _, part := range res.Content {
		switch c := part.(type) {
		case types.SourceContent:
			t.Fatalf("batch result must not carry sources: %+v", c)
		case types.TextContent:
			if len(c.ProviderMetadata) != 0 || len(c.Citations) != 0 {
				t.Fatalf("text carries metadata/citations: %+v", c)
			}
			kinds = append(kinds, "text")
		case types.ToolCallContent:
			if !c.Dynamic {
				t.Fatalf("tool call %s not dynamic", c.ToolName)
			}
			kinds = append(kinds, "call:"+c.ToolName)
		case types.ToolResultContent:
			if !c.Dynamic {
				t.Fatalf("tool result %s not dynamic", c.ToolName)
			}
			kinds = append(kinds, "result:"+c.ToolName)
		}
	}
	if got := strings.Join(kinds, ","); got != "call:file_search,result:file_search,call:web_search,result:web_search,text" {
		t.Fatalf("content order = %s", got)
	}
	meta, _ := res.ProviderMetadata["openai"].(map[string]interface{})
	if meta["responseId"] != "resp_1" || meta["serviceTier"] != "flex" || meta["logprobs"] == nil {
		t.Fatalf("metadata = %+v", meta)
	}
	if res.ResponseMetadata == nil || res.ResponseMetadata.ID != "resp_1" || res.ResponseMetadata.ModelID != "gpt-5.6" || res.ResponseMetadata.Timestamp.Unix() != 1700000000 {
		t.Fatalf("response metadata = %+v", res.ResponseMetadata)
	}
}

// TS: "appends an explicit compaction trigger to batch request input".
func TestOpenAIBatchAppendsCompactionTrigger(t *testing.T) {
	var jsonl []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			mr, _ := r.MultipartReader()
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				if part.FormName() == "file" {
					jsonl, _ = io.ReadAll(part)
				}
			}
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"in_progress"}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	req := openaiTextBatchRequest("compact", "gpt-5.6", "")
	req.Text.Options.Prompt = chatTestPrompt()
	req.Text.Options.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{"compactionTrigger": true}}
	if _, err := NewBatch(p).DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{req}}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(jsonl), `{"custom_id":"compact","method":"POST","url":"/v1/responses","body":`) {
		t.Fatalf("line key order: %s", jsonl)
	}
	var line struct {
		Body struct {
			Input []map[string]interface{} `json:"input"`
		} `json:"body"`
	}
	if err := json.Unmarshal(jsonl, &line); err != nil {
		t.Fatal(err)
	}
	n := len(line.Body.Input)
	if n != 2 || line.Body.Input[n-1]["type"] != "compaction_trigger" {
		t.Fatalf("input = %+v", line.Body.Input)
	}
}
