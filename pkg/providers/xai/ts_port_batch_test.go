package xai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/xai/src/xai-batch.test.ts, through an in-memory transport
// that replaces the TS test server.

type tsBatchCall struct {
	method, url string
	header      http.Header
	body        []byte
	fileName    string
	fileType    string
	fileBytes   []byte
	fields      map[string]string
}

type tsBatchServer struct {
	calls     []tsBatchCall
	responses map[string]string // "METHOD url-without-query" -> JSON body
	ctxs      []context.Context
}

func (s *tsBatchServer) client() *http.Client {
	return &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		c := tsBatchCall{method: r.Method, url: r.URL.String(), header: r.Header.Clone(), fields: map[string]string{}}
		s.ctxs = append(s.ctxs, r.Context())
		var raw []byte
		if r.Body != nil {
			raw, _ = io.ReadAll(r.Body)
		}
		if mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && strings.HasPrefix(mt, "multipart/") {
			mr := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				data, _ := io.ReadAll(part)
				if part.FormName() == "file" {
					c.fileName, c.fileType, c.fileBytes = part.FileName(), part.Header.Get("Content-Type"), data
				} else {
					c.fields[part.FormName()] = string(data)
				}
			}
		} else {
			c.body = raw
		}
		s.calls = append(s.calls, c)
		key := r.Method + " " + r.URL.Scheme + "://" + r.URL.Host + r.URL.Path
		body, ok := s.responses[key]
		if !ok {
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
}

func (s *tsBatchServer) batch(headers map[string]string) *Batch {
	return NewBatch(New(Config{APIKey: "test-api-key", BaseURL: "https://api.x.ai/v1", HTTPClient: s.client(), Headers: headers}))
}

const tsBatchResponseJSON = `{"batch_id":"batch_123","name":"ai-sdk-text-batch","create_time":"2026-08-25T12:00:00Z","expire_time":"2099-08-26T12:00:00Z","cancel_time":null,"cancel_by_xai_message":null,"state":{"num_requests":2,"num_pending":0,"num_success":2,"num_error":0,"num_cancelled":0}}`

func tsBatchTextRequest(id, model, prompt string, topK *int) provider.BatchV4Request {
	return provider.BatchV4Request{Type: provider.BatchRequestTypeText, Text: &provider.TextBatchV4Request{
		ID: id, ModelID: model, Options: provider.GenerateOptions{Prompt: types.Prompt{Text: prompt}, TopK: topK},
	}}
}

func tsJSONEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON mismatch\n got: %s\nwant: %s", got, want)
	}
}

func tsHeaderHas(t *testing.T, c tsBatchCall, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := c.header.Get(k); got != v {
			t.Errorf("%s %s header %s = %q, want %q", c.method, c.url, k, got, v)
		}
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > rejects unsupported request types before uploading a batch input file
func TestTSPortXAIBatchRejectsUnsupportedRequestType(t *testing.T) {
	s := &tsBatchServer{}
	_, err := s.batch(nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: "audio"}},
	})
	var u *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &u) || u.Functionality != "batch request type: audio" {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError 'batch request type: audio'", err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("calls = %d, want 0", len(s.calls))
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > uploads prepared JSONL requests and creates a file-backed batch
func TestTSPortXAIBatchUploadsPreparedJSONL(t *testing.T) {
	s := &tsBatchServer{responses: map[string]string{
		"POST https://api.x.ai/v1/files": `{"id":"file_123","filename":"batch.jsonl","expires_at":1700172800}`,
		"POST https://api.x.ai/v1/batches": strings.Replace(tsBatchResponseJSON,
			`"state":{"num_requests":2,"num_pending":0,"num_success":2,`, `"state":{"num_requests":2,"num_pending":2,"num_success":0,`, 1),
	}}
	topK := 10
	result, err := s.batch(map[string]string{"Provider-Header": "provider"}).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{
			tsBatchTextRequest("france", "grok-4.3", "What is the capital of France?", nil),
			tsBatchTextRequest("germany", "grok-4.20-non-reasoning", "What is the capital of Germany?", &topK),
		},
		Headers:    map[string]string{"Operation-Header": "operation"},
		WebhookURL: "https://example.com/batch-webhook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BatchID != "batch_123" || result.Status != provider.BatchStatusPending {
		t.Errorf("batchId/status = %q/%q", result.BatchID, result.Status)
	}
	if result.RequestCounts == nil || *result.RequestCounts != (provider.BatchRequestCounts{Total: 2, Pending: 2, Completed: 0, Failed: 0}) {
		t.Errorf("RequestCounts = %+v", result.RequestCounts)
	}
	if result.CreatedAt != "2026-08-25T12:00:00Z" || result.ExpiresAt != "2099-08-26T12:00:00Z" {
		t.Errorf("createdAt/expiresAt = %q/%q", result.CreatedAt, result.ExpiresAt)
	}
	if want := map[string]interface{}{"xai": map[string]interface{}{"inputFileId": "file_123", "inputFileExpiresAt": "2023-11-16T22:13:20.000Z"}}; !reflect.DeepEqual(result.ProviderMetadata, want) {
		t.Errorf("ProviderMetadata = %#v, want %#v", result.ProviderMetadata, want)
	}
	wantWarn := []provider.BatchV4Warning{{Warning: types.Warning{Type: "unsupported", Feature: "webhookUrl", Details: "The xAI Batch API does not support per-batch webhook URLs."}}}
	if !reflect.DeepEqual(result.Warnings, wantWarn) {
		t.Errorf("Warnings = %#v, want %#v", result.Warnings, wantWarn)
	}
	if len(s.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(s.calls))
	}
	up := s.calls[0]
	if up.fileName != "batch.jsonl" || up.fileType != "application/jsonl" {
		t.Errorf("file = %q type %q, want batch.jsonl application/jsonl", up.fileName, up.fileType)
	}
	if _, has := up.fields["expires_after"]; has {
		t.Errorf("expires_after sent, want absent")
	}
	lines := strings.Split(strings.TrimSpace(string(up.fileBytes)), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSONL lines = %d, want 2", len(lines))
	}
	tsJSONEqual(t, []byte(lines[0]), `{"custom_id":"france","method":"POST","url":"/v1/responses","body":{"model":"grok-4.3","input":[{"role":"user","content":[{"type":"input_text","text":"What is the capital of France?"}]}]}}`)
	tsJSONEqual(t, []byte(lines[1]), `{"custom_id":"germany","method":"POST","url":"/v1/responses","body":{"model":"grok-4.20-non-reasoning","top_k":10,"input":[{"role":"user","content":[{"type":"input_text","text":"What is the capital of Germany?"}]}]}}`)
	tsJSONEqual(t, s.calls[1].body, `{"name":"ai-sdk-text-batch","input_file_id":"file_123"}`)
	for _, c := range s.calls {
		tsHeaderHas(t, c, map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > cancels a batch
func TestTSPortXAIBatchCancels(t *testing.T) {
	s := &tsBatchServer{responses: map[string]string{
		"POST https://api.x.ai/v1/batches/batch_123:cancel": strings.Replace(tsBatchResponseJSON, `"cancel_time":null`, `"cancel_time":"2026-08-25T12:30:00Z"`, 1),
	}}
	type ctxKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "signal"))
	defer cancel()
	res, err := s.batch(map[string]string{"Provider-Header": "provider"}).DoCancelBatch(ctx, provider.BatchV4OperationOptions{
		BatchID: "batch_123", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.ProviderMetadata != nil {
		t.Errorf("result = %+v, want empty result", res)
	}
	if len(s.calls) != 1 || s.calls[0].method != "POST" {
		t.Fatalf("calls = %+v, want one POST", s.calls)
	}
	if b := strings.TrimSpace(string(s.calls[0].body)); b != "" && b != "{}" {
		t.Errorf("request body = %q, want {}", b)
	}
	tsHeaderHas(t, s.calls[0], map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
	// Go idiom: the AbortSignal is the call's context; the request carries it.
	if s.ctxs[0].Value(ctxKey{}) != "signal" {
		t.Errorf("request context is not derived from the caller's context")
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > lists and normalizes a page of batches
func TestTSPortXAIBatchListsAndNormalizes(t *testing.T) {
	first := strings.Replace(tsBatchResponseJSON, `"state":{"num_requests":2,"num_pending":0,"num_success":2,`, `"state":{"num_requests":3,"num_pending":2,"num_success":1,`, 1)
	second := strings.Replace(tsBatchResponseJSON, `"batch_id":"batch_123"`, `"batch_id":"batch_122"`, 1)
	s := &tsBatchServer{responses: map[string]string{
		"GET https://api.x.ai/v1/batches": `{"batches":[` + first + `,` + second + `],"pagination_token":"next/page"}`,
	}}
	limit := 2
	res, err := s.batch(map[string]string{"Provider-Header": "provider"}).DoListBatches(context.Background(), provider.BatchV4ListOptions{
		Limit: &limit, Cursor: "previous/page", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Batches) != 2 || res.NextCursor != "next/page" {
		t.Fatalf("batches=%d nextCursor=%q", len(res.Batches), res.NextCursor)
	}
	for i, want := range []struct {
		id     string
		status provider.BatchStatusValue
		counts provider.BatchRequestCounts
	}{
		{"batch_123", provider.BatchStatusPending, provider.BatchRequestCounts{Total: 3, Pending: 2, Completed: 1, Failed: 0}},
		{"batch_122", provider.BatchStatusCompleted, provider.BatchRequestCounts{Total: 2, Pending: 0, Completed: 2, Failed: 0}},
	} {
		b := res.Batches[i]
		if b.BatchID != want.id || b.Status != want.status || b.RequestCounts == nil || *b.RequestCounts != want.counts ||
			b.CreatedAt != "2026-08-25T12:00:00Z" || b.ExpiresAt != "2099-08-26T12:00:00Z" {
			t.Errorf("batches[%d] = %+v, want %+v", i, b, want)
		}
	}
	c := s.calls[0]
	tsHeaderHas(t, c, map[string]string{"Authorization": "Bearer test-api-key", "Provider-Header": "provider", "Operation-Header": "operation"})
	u := c.url
	if !strings.Contains(u, "limit=2") || !strings.Contains(u, "pagination_token=previous%2Fpage") || strings.Count(u, "=") != 2 {
		t.Errorf("query of %q, want exactly limit=2 and pagination_token=previous/page", u)
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > omits the next cursor when there are no more batches
func TestTSPortXAIBatchOmitsNextCursor(t *testing.T) {
	s := &tsBatchServer{responses: map[string]string{"GET https://api.x.ai/v1/batches": `{"batches":[],"pagination_token":null}`}}
	res, err := s.batch(nil).DoListBatches(context.Background(), provider.BatchV4ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Batches) != 0 || res.NextCursor != "" || res.ProviderMetadata != nil {
		t.Fatalf("result = %+v, want only an empty batches list", res)
	}
}

// TS: packages/xai/src/xai-batch.test.ts :: xAI batch > exposes batch support on the provider
func TestTSPortXAIBatchExposesSupportOnProvider(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	b := p.ExperimentalBatch()
	if _, ok := b.(provider.BatchV4Canceller); !ok {
		t.Error("batch has no DoCancelBatch")
	}
	if _, ok := b.(provider.BatchV4Lister); !ok {
		t.Error("batch has no DoListBatches")
	}
	// DoStartBatch, DoGetBatchStatus and DoGetBatchResults are methods of the
	// BatchV4 interface itself, so the assignment below is the check.
	var _ provider.BatchV4 = b
	lm, err := p.LanguageModel("grok-4.3")
	if err != nil {
		t.Fatal(err)
	}
	for name, model := range map[string]interface{}{
		"provider.LanguageModel": lm,
		"responses model":        NewResponsesLanguageModel(p, "grok-4.3"),
	} {
		if _, ok := model.(provider.BatchV4); ok {
			t.Errorf("%s implements BatchV4, want no batch methods", name)
		}
	}
}
