package openai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of cases of packages/openai/src/openai-batch.test.ts with the full TS
// assertions (the older TestOpenAIBatch_* tests assert subsets). Go idiom: the
// TS test server is an httptest server; `fetch` call counts are server hits.

type tsportBatchCall struct {
	method, path, query string
	header              http.Header
	body                []byte
	fileName, fileType  string
	form                map[string]string
}

type tsportBatchServer struct {
	mu    sync.Mutex
	calls []tsportBatchCall
	URL   string
	close func()
}

func tsportBatchBatchResponse(overrides map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{
		"id": "batch_123", "status": "completed", "output_file_id": nil, "error_file_id": nil,
		"created_at": 1700000000, "expires_at": 1700086400,
		"request_counts": map[string]interface{}{"total": 2, "completed": 2, "failed": 0}, "errors": nil,
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

// tsportBatchStart serves /files (the TS prepareCreateResponse file) and
// whatever `respond` returns for other paths.
func tsportBatchStart(t *testing.T, respond func(r *http.Request) interface{}) *tsportBatchServer {
	t.Helper()
	s := &tsportBatchServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := tsportBatchCall{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), form: map[string]string{}}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
			}
			for k, v := range r.MultipartForm.Value {
				c.form[k] = v[0]
			}
			f, h, err := r.FormFile("file")
			if err != nil {
				t.Errorf("file part: %v", err)
			} else {
				c.body, _ = io.ReadAll(f)
				c.fileName, c.fileType = h.Filename, h.Header.Get("Content-Type")
			}
		} else {
			c.body, _ = io.ReadAll(r.Body)
		}
		s.mu.Lock()
		s.calls = append(s.calls, c)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			_, _ = w.Write([]byte(`{"id":"file-input","object":"file","filename":"batch.jsonl","purpose":"batch","expires_at":1700172800}`))
			return
		}
		raw, _ := json.Marshal(respond(r))
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func tsportBatchHasHeaders(t *testing.T, h http.Header, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("header %s = %q, want %q (all %v)", k, got, v, h)
		}
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > rejects unsupported request types before uploading a batch input file
func TestTSPortBatchRejectsUnsupportedRequestTypeBeforeUpload(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} { return map[string]interface{}{} })
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL}).ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{ID: "image-1"}}},
	})
	var uf *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &uf) || uf.Functionality != "batch request type: image" {
		t.Fatalf("err = %#v", err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("server calls = %d, want 0", len(s.calls))
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > rejects mixed models before uploading the batch input file
func TestTSPortBatchRejectsMixedModelsBeforeUpload(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} { return map[string]interface{}{} })
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL}).ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{
		openaiTextBatchRequest("first", "gpt-5.6", "First request"),
		openaiTextBatchRequest("second", "gpt-5-mini", "Second request"),
	}})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "requests" ||
		ia.Message != `The OpenAI Batch API requires all requests in a batch to use the same model. Found "gpt-5.6" and "gpt-5-mini".` {
		t.Fatalf("err = %#v", err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("server calls = %d, want 0", len(s.calls))
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > creates a Responses batch from prepared JSONL requests
func TestTSPortBatchCreatesResponsesBatchFromPreparedJSONL(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} {
		return tsportBatchBatchResponse(map[string]interface{}{"status": "validating", "request_counts": map[string]interface{}{"total": 2, "completed": 0, "failed": 0}})
	})
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL, Headers: map[string]string{"Provider-Header": "provider"}}).ExperimentalBatch()
	userPrompt := func(id, text string) provider.BatchV4Request {
		r := openaiTextBatchRequest(id, "gpt-5.6", "")
		r.Text.Options.Prompt = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}}}
		return r
	}
	germany := userPrompt("germany", "What is the capital of Germany?")
	germany.Text.Options.TopK = openaiIntPtr(10)
	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests:   []provider.BatchV4Request{userPrompt("france", "What is the capital of France?"), germany},
		Headers:    map[string]string{"Operation-Header": "operation"},
		WebhookURL: "https://example.com/batch-webhook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BatchID != "batch_123" || result.Status != provider.BatchStatusPending || result.RawStatus != "validating" ||
		!reflect.DeepEqual(result.RequestCounts, &provider.BatchRequestCounts{Total: 2, Pending: 2, Completed: 0, Failed: 0}) ||
		result.CreatedAt != "2023-11-14T22:13:20.000Z" || result.ExpiresAt != "2023-11-15T22:13:20.000Z" {
		t.Fatalf("result = %#v", result)
	}
	wantMeta := map[string]interface{}{"openai": map[string]interface{}{"inputFileId": "file-input", "inputFileExpiresAt": "2023-11-16T22:13:20.000Z"}}
	if !reflect.DeepEqual(result.ProviderMetadata, wantMeta) {
		t.Fatalf("providerMetadata = %#v", result.ProviderMetadata)
	}
	if len(result.Warnings) != 2 ||
		result.Warnings[0].RequestID != "" || result.Warnings[0].Warning.Type != "unsupported" || result.Warnings[0].Warning.Feature != "webhookUrl" ||
		result.Warnings[0].Warning.Details != "The OpenAI Batch API does not support per-batch webhook URLs." ||
		result.Warnings[1].RequestID != "germany" || result.Warnings[1].Warning.Type != "unsupported" || result.Warnings[1].Warning.Feature != "topK" {
		t.Fatalf("warnings = %#v", result.Warnings)
	}
	if len(s.calls) != 2 {
		t.Fatalf("calls = %d", len(s.calls))
	}
	up := s.calls[0]
	if up.form["purpose"] != "batch" || up.form["expires_after[anchor]"] != "created_at" || up.form["expires_after[seconds]"] != "172800" ||
		up.fileName != "batch.jsonl" || up.fileType != "application/jsonl" {
		t.Fatalf("upload = %#v", up)
	}
	lines := strings.Split(strings.TrimSpace(string(up.body)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	var l0, l1 map[string]interface{}
	_ = json.Unmarshal([]byte(lines[0]), &l0)
	_ = json.Unmarshal([]byte(lines[1]), &l1)
	body0, _ := l0["body"].(map[string]interface{})
	wantInput := []interface{}{map[string]interface{}{"role": "user", "content": []interface{}{map[string]interface{}{"type": "input_text", "text": "What is the capital of France?"}}}}
	if l0["custom_id"] != "france" || l0["method"] != "POST" || l0["url"] != "/v1/responses" || body0["model"] != "gpt-5.6" || !reflect.DeepEqual(body0["input"], wantInput) {
		t.Fatalf("line 0 = %v", l0)
	}
	if body1, _ := l1["body"].(map[string]interface{}); l1["custom_id"] != "germany" || body1["model"] != "gpt-5.6" {
		t.Fatalf("line 1 = %v", l1)
	}
	var create map[string]interface{}
	_ = json.Unmarshal(s.calls[1].body, &create)
	if !reflect.DeepEqual(create, map[string]interface{}{"input_file_id": "file-input", "endpoint": "/v1/responses", "completion_window": "24h"}) {
		t.Fatalf("create body = %v", create)
	}
	for i := 0; i < 2; i++ {
		tsportBatchHasHeaders(t, s.calls[i].header, map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > warns when a provider tool can return unsupported batch output
func TestTSPortBatchWarnsOnUnsupportedProviderToolOutput(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} { return tsportBatchBatchResponse(nil) })
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL}).ExperimentalBatch()
	req := openaiTextBatchRequest("image", "gpt-5.6", "Generate an image.")
	req.Text.Options.Tools = []types.Tool{{Type: types.ToolTypeProviderDefined, Name: "image", ProviderID: "openai.image_generation", ProviderArgs: map[string]interface{}{}}}
	result, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{req}})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range result.Warnings {
		if w.RequestID == "image" && w.Warning.Type == "unsupported" && w.Warning.Feature == `batch result conversion for tool "image"` &&
			w.Warning.Details == "OpenAI may return output for this tool that AI SDK text batches cannot currently convert." {
			return
		}
	}
	t.Fatalf("warnings = %#v", result.Warnings)
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > cancels a batch
func TestTSPortBatchCancelsBatch(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} {
		return tsportBatchBatchResponse(map[string]interface{}{"status": "cancelling"})
	})
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL, Headers: map[string]string{"Provider-Header": "provider"}}).ExperimentalBatch().(provider.BatchV4Canceller)
	ctx := t.Context()
	res, err := b.DoCancelBatch(ctx, provider.BatchV4OperationOptions{BatchID: "batch_123", Headers: map[string]string{"Operation-Header": "operation"}})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.ProviderMetadata) != 0 {
		t.Fatalf("result = %#v, want {}", res)
	}
	c := s.calls[0]
	if c.method != http.MethodPost || c.path != "/batches/batch_123/cancel" {
		t.Fatalf("call = %#v", c)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(c.body, &body); err != nil || len(body) != 0 {
		t.Fatalf("body = %q (%v), want {}", c.body, err)
	}
	tsportBatchHasHeaders(t, c.header, map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > lists and normalizes a page of batches
func TestTSPortBatchListsAndNormalizesPage(t *testing.T) {
	s := tsportBatchStart(t, func(*http.Request) interface{} {
		return map[string]interface{}{"object": "list", "data": []interface{}{
			tsportBatchBatchResponse(map[string]interface{}{"id": "batch_123", "status": "in_progress", "request_counts": map[string]interface{}{"total": 3, "completed": 1, "failed": 0}}),
			tsportBatchBatchResponse(map[string]interface{}{"id": "batch_122", "status": "completed", "output_file_id": "file-output", "error_file_id": "file-errors", "request_counts": map[string]interface{}{"total": 2, "completed": 1, "failed": 1}}),
		}, "first_id": "batch_123", "last_id": "batch_122", "has_more": true}
	})
	b := New(Config{APIKey: "test-api-key", BaseURL: s.URL, Headers: map[string]string{"Provider-Header": "provider"}}).ExperimentalBatch().(provider.BatchV4Lister)
	ctx := t.Context()
	res, err := b.DoListBatches(ctx, provider.BatchV4ListOptions{Limit: openaiIntPtr(2), Cursor: "batch_122", Headers: map[string]string{"Operation-Header": "operation"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Batches) != 2 || res.NextCursor != "batch_122" {
		t.Fatalf("result = %#v", res)
	}
	want := []provider.BatchV4ListItem{
		{BatchID: "batch_123", BatchV4Status: provider.BatchV4Status{Status: provider.BatchStatusPending, RawStatus: "in_progress",
			RequestCounts: &provider.BatchRequestCounts{Total: 3, Pending: 2, Completed: 1, Failed: 0}, CreatedAt: "2023-11-14T22:13:20.000Z", ExpiresAt: "2023-11-15T22:13:20.000Z"}},
		{BatchID: "batch_122", BatchV4Status: provider.BatchV4Status{Status: provider.BatchStatusCompleted, RawStatus: "completed",
			RequestCounts: &provider.BatchRequestCounts{Total: 2, Pending: 0, Completed: 1, Failed: 1}, CreatedAt: "2023-11-14T22:13:20.000Z", ExpiresAt: "2023-11-15T22:13:20.000Z",
			ProviderMetadata: map[string]interface{}{"openai": map[string]interface{}{"outputFileId": "file-output", "errorFileId": "file-errors"}}}},
	}
	for i := range want {
		if !reflect.DeepEqual(res.Batches[i], want[i]) {
			t.Errorf("batch %d = %#v\nwant %#v", i, res.Batches[i], want[i])
		}
	}
	c := s.calls[0]
	tsportBatchHasHeaders(t, c.header, map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
	if q := c.query; q != "after=batch_122&limit=2" && q != "limit=2&after=batch_122" {
		t.Errorf("query = %q", q)
	}
}

// TS: packages/openai/src/openai-batch.test.ts :: OpenAI batch service > exposes batch support on the provider instead of its models
func TestTSPortBatchSupportIsOnTheProviderNotTheModels(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	b := p.ExperimentalBatch()
	if _, ok := b.(provider.BatchV4Canceller); !ok {
		t.Error("batch has no DoCancelBatch")
	}
	if _, ok := b.(provider.BatchV4Lister); !ok {
		t.Error("batch has no DoListBatches")
	}
	// DoStartBatch, DoGetBatchStatus and DoGetBatchResults are required by BatchV4.
	var _ provider.BatchV4 = b
	for name, build := range map[string]func() (provider.LanguageModel, error){
		"default":    func() (provider.LanguageModel, error) { return p.LanguageModel("gpt-5.6") },
		"responses":  func() (provider.LanguageModel, error) { return p.ResponsesModel("gpt-5.6") },
		"chat":       func() (provider.LanguageModel, error) { return p.ChatModel("gpt-5.6") },
		"completion": func() (provider.LanguageModel, error) { return p.CompletionModel("gpt-3.5-turbo-instruct") },
	} {
		m, err := build()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := m.(provider.BatchV4); ok {
			t.Errorf("%s model implements BatchV4", name)
		}
		if _, ok := m.(provider.BatchV4Canceller); ok {
			t.Errorf("%s model implements BatchV4Canceller", name)
		}
		if _, ok := m.(provider.BatchV4Lister); ok {
			t.Errorf("%s model implements BatchV4Lister", name)
		}
	}
}
