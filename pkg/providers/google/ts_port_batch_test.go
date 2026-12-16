package google

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of google-batch.test.ts (the TS createTestServer is an in-memory
// RoundTripper here: gbServer records every request in order and answers from
// a url -> response table, so no listener is needed). The default base URL is
// used, so the recorded URLs are the TS `urls` constants. TS `abortSignal`
// has no Go twin; a context value stands in for it and every recorded request
// must carry it.

var gbURLs = struct{ uploadStart, uploadSession, create, batches, batch, cancel string }{
	uploadStart:   "https://generativelanguage.googleapis.com/upload/v1beta/files",
	uploadSession: "https://generativelanguage.googleapis.com/upload/v1beta/files/session-123",
	create:        "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:batchGenerateContent",
	batches:       "https://generativelanguage.googleapis.com/v1beta/batches",
	batch:         "https://generativelanguage.googleapis.com/v1beta/batches/batch-123",
	cancel:        "https://generativelanguage.googleapis.com/v1beta/batches/batch-123:cancel",
}

type gbCall struct {
	method string
	url    string
	header http.Header
	body   []byte
	ctx    context.Context
}

type gbResponse struct {
	status  int
	headers map[string]string
	body    string
}

type gbServer struct {
	mu     sync.Mutex
	calls  []gbCall
	routes map[string]gbResponse
}

func (s *gbServer) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	s.mu.Lock()
	s.calls = append(s.calls, gbCall{r.Method, r.URL.String(), r.Header.Clone(), body, r.Context()})
	resp, ok := s.routes[r.URL.String()]
	s.mu.Unlock()
	if !ok {
		resp = gbResponse{status: 404, body: `{"error":{"message":"no route"}}`}
	}
	if resp.status == 0 {
		resp.status = 200
	}
	h := http.Header{"Content-Type": []string{"application/json"}}
	for k, v := range resp.headers {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: resp.status, Header: h, Body: io.NopCloser(strings.NewReader(resp.body)), Request: r}, nil
}

func (s *gbServer) urls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.calls))
	for i, c := range s.calls {
		out[i] = c.url
	}
	return out
}

type gbCtxKey struct{}

// gbBatch builds createGoogle(...).experimental_batch() over the recording server.
func gbBatch(t *testing.T, routes map[string]gbResponse, cfg Config) (*gbServer, provider.BatchV4) {
	t.Helper()
	srv := &gbServer{routes: routes}
	cfg.APIKey = "test-api-key"
	cfg.HTTPClient = &http.Client{Transport: srv}
	return srv, New(cfg).ExperimentalBatch()
}

func gbOperation(metadata string, done bool) string {
	d := "false"
	if done {
		d = "true"
	}
	return `{"name":"batches/batch-123","done":` + d + `,"metadata":{"name":"batches/batch-123","model":"models/gemini-2.5-flash","displayName":"ai-sdk-batch-test-id","state":"BATCH_STATE_SUCCEEDED","createTime":"2026-08-04T12:34:56.123Z","batchStats":{"requestCount":"2","successfulRequestCount":"2","failedRequestCount":"0"}` + metadata + `}}`
}

// gbOperationWith is operation(metadataOverrides) with the overrides replacing
// the default members of the same name.
func gbOperationWith(t *testing.T, metadata map[string]interface{}, top map[string]interface{}) string {
	t.Helper()
	op := rtParse(t, gbOperation("", true)).(map[string]interface{})
	md := op["metadata"].(map[string]interface{})
	for k, v := range metadata {
		md[k] = v
	}
	for k, v := range top {
		op[k] = v
	}
	b, _ := json.Marshal(op)
	return string(b)
}

func gbTextRequest(id, prompt string) provider.BatchV4Request {
	return googleTextBatchRequest(id, "gemini-2.5-flash", prompt)
}

func gbWithOptions(req provider.BatchV4Request, f func(*provider.GenerateOptions)) provider.BatchV4Request {
	f(&req.Text.Options)
	return req
}

func gbPrepareUpload(srv *gbServer) {
	srv.routes[gbURLs.uploadStart] = gbResponse{headers: map[string]string{"x-goog-upload-url": gbURLs.uploadSession}, body: `{}`}
	srv.routes[gbURLs.uploadSession] = gbResponse{body: `{"file":{"name":"files/batch-input","displayName":"batch.jsonl","mimeType":"application/jsonl","sizeBytes":"256","uri":"https://generativelanguage.googleapis.com/v1beta/files/batch-input","state":"ACTIVE","expirationTime":"2026-08-27T12:00:00Z"}}`}
}

func gbRequestBody(t *testing.T, c gbCall) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal(c.body, &v); err != nil {
		t.Fatalf("request body is not JSON: %v", err)
	}
	return v
}

func gbWantHeaders(t *testing.T, h http.Header, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Fatalf("request header %s = %q, want %q (all: %v)", k, got, v, h)
		}
	}
}

func gbWantCtx(t *testing.T, calls []gbCall) {
	t.Helper()
	for i, c := range calls {
		if c.ctx.Value(gbCtxKey{}) != "abort" {
			t.Fatalf("call %d (%s) did not carry the caller context", i, c.url)
		}
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > rejects unsupported request types before creating a batch
//
// TS passes `{ id: 'audio-1', type: 'audio' }`; the Go request union carries
// the type only (no id field on an unsupported type).
func TestTSPortBatchRejectsUnsupportedRequestTypes(t *testing.T) {
	srv, b := gbBatch(t, nil, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: provider.BatchRequestType("audio")}},
	})
	var u *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &u) || u.Functionality != "batch request type: audio" {
		t.Fatalf("err = %#v, want UnsupportedFunctionalityError{batch request type: audio}", err)
	}
	if len(srv.urls()) != 0 {
		t.Fatalf("calls = %v, want none", srv.urls())
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > rejects response schemas because the batch endpoint does not reliably enforce them
func TestTSPortBatchRejectsResponseSchemas(t *testing.T) {
	srv, b := gbBatch(t, nil, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{gbWithOptions(gbTextRequest("schema", "Hello"), func(o *provider.GenerateOptions) {
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
		})},
	})
	var u *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &u) || u.Functionality != "structured output schemas in Google batches" ||
		!strings.Contains(err.Error(), "providerOptions.google.structuredOutputs") {
		t.Fatalf("err = %#v", err)
	}
	if len(srv.urls()) != 0 {
		t.Fatalf("calls = %v, want none", srv.urls())
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > allows response schemas when structuredOutputs is disabled and does not send the schema
func TestTSPortBatchAllowsSchemasWhenStructuredOutputsDisabled(t *testing.T) {
	srv, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {body: gbOperation("", true)}}, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{gbWithOptions(gbTextRequest("schema", "Hello"), func(o *provider.GenerateOptions) {
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
			o.ProviderOptions = map[string]interface{}{"google": map[string]interface{}{"structuredOutputs": false}}
		})},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	body := gbRequestBody(t, srv.calls[0]).(map[string]interface{})
	reqs := body["batch"].(map[string]interface{})["inputConfig"].(map[string]interface{})["requests"].(map[string]interface{})["requests"].([]interface{})
	gc := reqs[0].(map[string]interface{})["request"].(map[string]interface{})["generationConfig"].(map[string]interface{})
	if gc["responseMimeType"] != "application/json" {
		t.Fatalf("responseMimeType = %v", gc["responseMimeType"])
	}
	if _, has := gc["responseJsonSchema"]; has {
		t.Fatalf("generationConfig has responseJsonSchema: %v", gc)
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > allows JSON mode without a schema
func TestTSPortBatchAllowsJSONModeWithoutSchema(t *testing.T) {
	srv, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {body: gbOperation("", true)}}, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{gbWithOptions(gbTextRequest("json", "Hello"), func(o *provider.GenerateOptions) {
			o.ResponseFormat = &provider.ResponseFormat{Type: "json"}
		})},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	body := gbRequestBody(t, srv.calls[0]).(map[string]interface{})
	reqs := body["batch"].(map[string]interface{})["inputConfig"].(map[string]interface{})["requests"].(map[string]interface{})["requests"].([]interface{})
	gc := reqs[0].(map[string]interface{})["request"].(map[string]interface{})["generationConfig"].(map[string]interface{})
	if len(reqs) != 1 || gc["responseMimeType"] != "application/json" {
		t.Fatalf("requests = %v", reqs)
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > rejects mixed models before creating a batch
func TestTSPortBatchRejectsMixedModels(t *testing.T) {
	srv, b := gbBatch(t, nil, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{
		gbTextRequest("flash", "Hello"),
		googleTextBatchRequest("pro", "gemini-2.5-pro", "Hello"),
	}})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "requests" ||
		ia.Message != "Google batches require every request to use the same model because the model is part of the batch endpoint." {
		t.Fatalf("err = %#v", err)
	}
	if len(srv.urls()) != 0 {
		t.Fatalf("calls = %v, want none", srv.urls())
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > starts a batch with inline requests when the creation body is under 20 MB
func TestTSPortBatchStartsInlineUnder20MB(t *testing.T) {
	srv, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {body: gbOperationWith(t,
		map[string]interface{}{"state": "BATCH_STATE_PENDING", "batchStats": map[string]interface{}{"requestCount": "1", "successfulRequestCount": "0", "failedRequestCount": "0", "pendingRequestCount": "1"}},
		map[string]interface{}{"done": false})}},
		Config{GenerateID: func() string { return "test-id" }, Headers: map[string]string{"Provider-Header": "provider"}})

	maxTokens, topK := 20, 10
	temp, topP, fp, pp, seed := 0.2, 0.9, 0.1, 0.2, 42
	ctx := context.WithValue(t.Context(), gbCtxKey{}, "abort")
	result, err := b.DoStartBatch(ctx, provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeText, Text: &provider.TextBatchV4Request{
			ID: "france", ModelID: "gemini-2.5-flash",
			Options: provider.GenerateOptions{
				Prompt: types.Prompt{System: "Answer with only the city name.", Messages: []types.Message{{
					Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the capital of France?"}},
				}}},
				MaxTokens: &maxTokens, Temperature: &temp, TopP: &topP, TopK: &topK,
				FrequencyPenalty: &fp, PresencePenalty: &pp, StopSequences: []string{"END"}, Seed: &seed,
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"sharedRequestType": "flex"}},
			},
		}}},
		WebhookURL: "https://example.com/google-batch-webhook",
		Headers:    map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	if result.ProviderMetadata != nil {
		t.Fatalf("ProviderMetadata = %v, want none", result.ProviderMetadata)
	}
	if result.BatchID != "batches/batch-123" || result.Status != provider.BatchStatusPending || result.RawStatus != "BATCH_STATE_PENDING" ||
		result.CreatedAt != "2026-08-04T12:34:56.123Z" ||
		result.RequestCounts == nil || *result.RequestCounts != (provider.BatchRequestCounts{Total: 1, Pending: 1, Completed: 0, Failed: 0}) {
		t.Fatalf("result = %+v counts=%+v", result, result.RequestCounts)
	}
	if len(result.Warnings) != 3 {
		t.Fatalf("warnings = %+v, want 3", result.Warnings)
	}
	w0 := result.Warnings[0]
	if w0.RequestID != "france" || w0.Warning.Type != "other" ||
		!strings.Contains(w0.Warning.Message+w0.Warning.Details, "'sharedRequestType' and 'requestType' are Vertex AI options") {
		t.Fatalf("warnings[0] = %+v", w0)
	}
	for i, feature := range []string{"frequencyPenalty", "presencePenalty"} {
		w := result.Warnings[i+1]
		if w.RequestID != "france" || w.Warning.Type != "unsupported" || w.Warning.Feature != feature {
			t.Fatalf("warnings[%d] = %+v, want unsupported %s", i+1, w, feature)
		}
	}

	if got := srv.urls(); len(got) != 1 || got[0] != gbURLs.create {
		t.Fatalf("urls = %v", got)
	}
	if srv.calls[0].method != http.MethodPost {
		t.Fatalf("method = %s", srv.calls[0].method)
	}
	gbWantHeaders(t, srv.calls[0].header, map[string]string{"provider-header": "provider", "operation-header": "operation", "x-goog-api-key": "test-api-key"})
	rtWantEqual(t, gbRequestBody(t, srv.calls[0]), `{
	  "batch": {
	    "displayName": "ai-sdk-batch-test-id",
	    "webhookConfig": {"uris": ["https://example.com/google-batch-webhook"]},
	    "inputConfig": {"requests": {"requests": [{
	      "request": {
	        "generationConfig": {"maxOutputTokens": 20, "temperature": 0.2, "topK": 10, "topP": 0.9, "stopSequences": ["END"], "seed": 42},
	        "contents": [{"role": "user", "parts": [{"text": "What is the capital of France?"}]}],
	        "systemInstruction": {"parts": [{"text": "Answer with only the city name."}]}
	      },
	      "metadata": {"key": "france"}
	    }]}}
	  }
	}`)
	if len(srv.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(srv.calls))
	}
	gbWantCtx(t, srv.calls)
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > starts an inline image generation batch
func TestTSPortBatchStartsInlineImageGeneration(t *testing.T) {
	srv, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {body: gbOperationWith(t, nil, map[string]interface{}{"done": false})}},
		Config{GenerateID: func() string { return "test-id" }})
	n, seed := 1, 42
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{{
		Type: provider.BatchRequestTypeImage,
		Image: &provider.ImageBatchV4Request{ID: "image-1", ModelID: "gemini-2.5-flash", Options: provider.ImageGenerateOptions{
			Prompt: "A red panda", N: &n, AspectRatio: "16:9", Seed: &seed, ProviderOptions: map[string]interface{}{},
		}},
	}}})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	rtWantEqual(t, gbRequestBody(t, srv.calls[0]), `{
	  "batch": {
	    "displayName": "ai-sdk-batch-test-id",
	    "inputConfig": {"requests": {"requests": [{
	      "metadata": {"key": "image-1"},
	      "request": {
	        "contents": [{"role": "user", "parts": [{"text": "A red panda"}]}],
	        "generationConfig": {"seed": 42, "responseModalities": ["IMAGE"], "imageConfig": {"aspectRatio": "16:9"}}
	      }
	    }]}}
	  }
	}`)
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > cancels a batch
func TestTSPortBatchCancels(t *testing.T) {
	srv, b := gbBatch(t, map[string]gbResponse{gbURLs.cancel: {body: `{}`}}, Config{Headers: map[string]string{"Provider-Header": "provider"}})
	ctx := context.WithValue(t.Context(), gbCtxKey{}, "abort")
	res, err := b.(provider.BatchV4Canceller).DoCancelBatch(ctx, provider.BatchV4OperationOptions{
		BatchID: "batches/batch-123", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatalf("DoCancelBatch: %v", err)
	}
	if res.ProviderMetadata != nil {
		t.Fatalf("result = %+v, want the empty result {}", res)
	}
	c := srv.calls[0]
	if c.method != http.MethodPost || c.url != gbURLs.cancel {
		t.Fatalf("call = %s %s", c.method, c.url)
	}
	rtWantEqual(t, gbRequestBody(t, c), `{}`)
	gbWantHeaders(t, c.header, map[string]string{"x-goog-api-key": "test-api-key", "provider-header": "provider", "operation-header": "operation"})
	gbWantCtx(t, srv.calls)
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > lists and normalizes a page of batches
func TestTSPortBatchListsAndNormalizesPage(t *testing.T) {
	first := gbOperationWith(t, map[string]interface{}{"state": "BATCH_STATE_RUNNING",
		"batchStats": map[string]interface{}{"requestCount": "3", "successfulRequestCount": "1", "failedRequestCount": "0", "pendingRequestCount": "2"}}, nil)
	second := gbOperationWith(t, map[string]interface{}{"state": "BATCH_STATE_SUCCEEDED",
		"batchStats": map[string]interface{}{"requestCount": "2", "successfulRequestCount": "2", "failedRequestCount": "0"}},
		map[string]interface{}{"name": "batches/batch-122"})
	srv, b := gbBatch(t, map[string]gbResponse{
		gbURLs.batches + "?pageSize=2&pageToken=page-token-1": {body: `{"operations":[` + first + `,` + second + `],"nextPageToken":"page-token-2"}`},
	}, Config{Headers: map[string]string{"Provider-Header": "provider"}})
	limit := 2
	ctx := context.WithValue(t.Context(), gbCtxKey{}, "abort")
	res, err := b.(provider.BatchV4Lister).DoListBatches(ctx, provider.BatchV4ListOptions{
		Limit: &limit, Cursor: "page-token-1", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatalf("DoListBatches: %v", err)
	}
	items := make([]interface{}, len(res.Batches))
	for i, it := range res.Batches {
		items[i] = map[string]interface{}{"batchId": it.BatchID, "status": it.Status, "rawStatus": it.RawStatus, "requestCounts": it.RequestCounts, "createdAt": it.CreatedAt}
	}
	rtWantEqual(t, map[string]interface{}{"batches": items, "nextCursor": res.NextCursor}, `{
	  "batches": [
	    {"batchId": "batches/batch-123", "status": "pending", "rawStatus": "BATCH_STATE_RUNNING",
	     "requestCounts": {"total": 3, "pending": 2, "completed": 1, "failed": 0}, "createdAt": "2026-08-04T12:34:56.123Z"},
	    {"batchId": "batches/batch-122", "status": "completed", "rawStatus": "BATCH_STATE_SUCCEEDED",
	     "requestCounts": {"total": 2, "pending": 0, "completed": 2, "failed": 0}, "createdAt": "2026-08-04T12:34:56.123Z"}
	  ],
	  "nextCursor": "page-token-2"
	}`)
	gbWantHeaders(t, srv.calls[0].header, map[string]string{"x-goog-api-key": "test-api-key", "provider-header": "provider", "operation-header": "operation"})
	u := srv.calls[0].url
	if !strings.HasPrefix(u, gbURLs.batches+"?") {
		t.Fatalf("url = %s", u)
	}
	q := map[string]string{}
	for _, kv := range strings.Split(strings.TrimPrefix(u, gbURLs.batches+"?"), "&") {
		p := strings.SplitN(kv, "=", 2)
		q[p[0]] = p[1]
	}
	rtWantEqual(t, q, `{"pageSize":"2","pageToken":"page-token-1"}`)
	gbWantCtx(t, srv.calls)
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > returns an empty terminal page for %j
func TestTSPortBatchEmptyTerminalPage(t *testing.T) {
	for _, resp := range []string{`{}`, `{"operations":[],"nextPageToken":null}`} {
		t.Run(resp, func(t *testing.T) {
			_, b := gbBatch(t, map[string]gbResponse{gbURLs.batches: {body: resp}}, Config{})
			res, err := b.(provider.BatchV4Lister).DoListBatches(t.Context(), provider.BatchV4ListOptions{})
			if err != nil {
				t.Fatalf("DoListBatches: %v", err)
			}
			// TS toEqual({ batches: [] }): no nextCursor, no providerMetadata.
			if len(res.Batches) != 0 || res.NextCursor != "" || res.ProviderMetadata != nil {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}

// gbInlinedRequest is the TS inlinedRequest helper.
func gbInlinedRequest(id, prompt string) map[string]interface{} {
	return map[string]interface{}{
		"request": map[string]interface{}{
			"generationConfig": map[string]interface{}{},
			"contents":         []interface{}{map[string]interface{}{"role": "user", "parts": []interface{}{map[string]interface{}{"text": prompt}}}},
		},
		"metadata": map[string]interface{}{"key": id},
	}
}

func gbInlineBody(largePrompt string) map[string]interface{} {
	return map[string]interface{}{"batch": map[string]interface{}{
		"displayName":   "ai-sdk-batch-test-id",
		"webhookConfig": map[string]interface{}{"uris": []interface{}{"https://example.com/google-batch-webhook"}},
		"inputConfig": map[string]interface{}{"requests": map[string]interface{}{"requests": []interface{}{
			gbInlinedRequest("small-request", "small"), gbInlinedRequest("large-request", largePrompt),
		}}},
	}}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > uses a resumable file upload when the creation body reaches 20 MB
//
// The TS `expect(upload body).toBeInstanceOf(Blob)` has no Go form; the bytes
// of the upload request body are asserted instead.
func TestTSPortBatchResumableUploadAt20MB(t *testing.T) {
	enc := func(v interface{}) int {
		var buf bytes.Buffer
		e := json.NewEncoder(&buf)
		e.SetEscapeHTML(false)
		if err := e.Encode(v); err != nil {
			t.Fatal(err)
		}
		return buf.Len() - 1 // drop the Encoder's newline: JSON.stringify has none
	}
	prompt := strings.Repeat("a", 20_000_000-enc(gbInlineBody("")))
	if got := enc(gbInlineBody(prompt)); got != 20_000_000 {
		t.Fatalf("calibrated body = %d bytes, want 20000000", got)
	}

	routes := map[string]gbResponse{gbURLs.create: {body: gbOperation("", true)}}
	srv, b := gbBatch(t, routes, Config{GenerateID: func() string { return "test-id" }, Headers: map[string]string{"Provider-Header": "provider"}})
	gbPrepareUpload(srv)

	ctx := context.WithValue(t.Context(), gbCtxKey{}, "abort")
	result, err := b.DoStartBatch(ctx, provider.BatchV4StartOptions{
		Requests:   []provider.BatchV4Request{gbTextRequest("small-request", "small"), gbTextRequest("large-request", prompt)},
		WebhookURL: "https://example.com/google-batch-webhook",
		Headers:    map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatalf("DoStartBatch: %v", err)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %+v", result.Warnings)
	}
	rtWantEqual(t, result.ProviderMetadata, `{"google":{"inputFileId":"files/batch-input","inputFileExpiresAt":"2026-08-27T12:00:00Z"}}`)

	if got := srv.urls(); len(got) != 3 || got[0] != gbURLs.uploadStart || got[1] != gbURLs.uploadSession || got[2] != gbURLs.create {
		t.Fatalf("urls = %v", got)
	}
	gbWantHeaders(t, srv.calls[0].header, map[string]string{
		"provider-header": "provider", "operation-header": "operation", "x-goog-api-key": "test-api-key",
		"x-goog-upload-protocol": "resumable", "x-goog-upload-command": "start", "x-goog-upload-header-content-type": "application/jsonl",
	})
	gbWantHeaders(t, srv.calls[1].header, map[string]string{"x-goog-upload-command": "upload, finalize", "x-goog-upload-offset": "0"})
	for _, h := range []string{"x-goog-api-key", "provider-header", "operation-header"} {
		if v := srv.calls[1].header.Values(h); len(v) != 0 {
			t.Fatalf("upload session request has %s = %v", h, v)
		}
	}
	rtWantEqual(t, gbRequestBody(t, srv.calls[2]), `{"batch":{"displayName":"ai-sdk-batch-test-id","webhookConfig":{"uris":["https://example.com/google-batch-webhook"]},"inputConfig":{"fileName":"files/batch-input"}}}`)
	gbWantHeaders(t, srv.calls[2].header, map[string]string{"provider-header": "provider", "operation-header": "operation", "x-goog-api-key": "test-api-key"})

	if len(srv.calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(srv.calls))
	}
	text := string(srv.calls[1].body)
	if !strings.HasPrefix(text, `{"key":"small-request","request":`) || !strings.Contains(text, "\n"+`{"key":"large-request","request":`) || !strings.HasSuffix(text, "\n") {
		t.Fatalf("upload body shape wrong: prefix %q suffix %q", text[:40], text[len(text)-5:])
	}
	gbWantCtx(t, srv.calls)
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > omits webhook configuration for %s input when no webhook URL is provided
func TestTSPortBatchOmitsWebhookConfigWithoutWebhookURL(t *testing.T) {
	for _, inputType := range []string{"inline", "file"} {
		t.Run(inputType, func(t *testing.T) {
			srv, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {body: gbOperation("", true)}}, Config{})
			gbPrepareUpload(srv)
			prompt := "Hello"
			if inputType == "file" {
				prompt = strings.Repeat("a", 20_000_000)
			}
			if _, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{gbTextRequest("request-1", prompt)}}); err != nil {
				t.Fatalf("DoStartBatch: %v", err)
			}
			want := []string{gbURLs.create}
			idx := 0
			if inputType == "file" {
				want = []string{gbURLs.uploadStart, gbURLs.uploadSession, gbURLs.create}
				idx = 2
			}
			got := srv.urls()
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("urls = %v, want %v", got, want)
			}
			batch := gbRequestBody(t, srv.calls[idx]).(map[string]interface{})["batch"].(map[string]interface{})
			if _, has := batch["webhookConfig"]; has {
				t.Fatalf("batch has webhookConfig: %v", batch)
			}
		})
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > encodes response file path segments in the download URL
func TestTSPortBatchEncodesResponseFilePathSegments(t *testing.T) {
	op := gbOperationWith(t, map[string]interface{}{"output": map[string]interface{}{"responsesFile": "files/batch-output?alt=json#fragment"}}, nil)
	download := "https://generativelanguage.googleapis.com/download/v1beta/files/batch-output%3Falt%3Djson%23fragment:download?alt=media"
	srv, b := gbBatch(t, map[string]gbResponse{
		gbURLs.batch: {body: op},
		download:     {body: `{"key":"france","response":` + googleGenerateContentResponseJSON("response-france", "Paris") + `}`},
	}, Config{})
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batches/batch-123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()
	item, err := stream.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if item.ID != "france" || item.Status != provider.BatchItemSucceeded {
		t.Fatalf("item = %+v", item)
	}
	if got := srv.urls(); len(got) != 2 || got[0] != gbURLs.batch || got[1] != download {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/google/src/google-batch.test.ts :: GoogleBatch > surfaces Google HTTP errors from starting a batch
func TestTSPortBatchSurfacesHTTPErrorsFromStart(t *testing.T) {
	_, b := gbBatch(t, map[string]gbResponse{gbURLs.create: {status: 400,
		body: `{"error":{"code":400,"message":"The batch input was invalid.","status":"INVALID_ARGUMENT"}}`}}, Config{})
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{gbTextRequest("france", "What is the capital of France?")}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Message != "The batch input was invalid." || pe.StatusCode != 400 {
		t.Fatalf("err = %#v", err)
	}
}
