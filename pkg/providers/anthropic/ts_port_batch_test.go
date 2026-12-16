package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/anthropic/src/anthropic-batch.test.ts. The TS tests run
// against a local test server; an in-memory http.RoundTripper (tsFilesFake)
// stands in for it. Go idiom: an unset TS field is "" or nil, an AbortSignal
// is a context (the context value seen by the transport proves it reaches the
// request), a thrown error is a returned error whose Go type is asserted in
// place of the TS error name.

const tsBatchModel = "claude-3-haiku-20240307"

type tsBatchCtxKey struct{}

func tsBatchResponseBody(overrides map[string]interface{}) map[string]interface{} {
	m := map[string]interface{}{
		"id": "msgbatch_123", "type": "message_batch", "processing_status": "ended",
		"request_counts": map[string]interface{}{"processing": 0, "succeeded": 1, "errored": 0, "canceled": 0, "expired": 0},
		"created_at":     "2024-09-24T18:37:24.100Z", "expires_at": "2024-09-25T18:37:24.100Z",
		"archived_at": nil, "cancel_initiated_at": nil, "ended_at": "2024-09-24T18:38:24.100Z",
		"results_url": tsFilesBase + "/messages/batches/msgbatch_123/results",
	}
	for k, v := range overrides {
		m[k] = v
	}
	return m
}

// tsBatchRequest is the TS request() helper: a text request for tsBatchModel.
func tsBatchRequest(id, prompt string, mutate func(*provider.GenerateOptions)) provider.BatchV4Request {
	r := textBatchRequest(id, tsBatchModel, prompt)
	if mutate != nil {
		mutate(&r.Text.Options)
	}
	return r
}

func tsBatchProvider(t *testing.T, f *tsFilesFake, headers map[string]string) provider.BatchV4 {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "")
	return New(Config{APIKey: "test-api-key", BaseURL: tsFilesBase, Headers: headers, HTTPClient: &http.Client{Transport: f}}).ExperimentalBatch()
}

func tsBatchNeverCalled(t *testing.T) *tsFilesFake {
	return &tsFilesFake{respond: func(r *http.Request) (int, http.Header, []byte) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
		return 500, nil, []byte(`{}`)
	}}
}

func tsBatchUnsupported(t *testing.T, err error, functionality string) *providererrors.UnsupportedFunctionalityError {
	t.Helper()
	var u *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v (%T), want UnsupportedFunctionalityError", err, err)
	}
	if u.Functionality != functionality {
		t.Fatalf("functionality = %q, want %q", u.Functionality, functionality)
	}
	return u
}

func tsBatchInvalidArg(t *testing.T, err error, argument string) *providererrors.InvalidArgumentError {
	t.Helper()
	var u *providererrors.InvalidArgumentError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
	}
	if u.Field != argument {
		t.Fatalf("argument = %q, want %q", u.Field, argument)
	}
	return u
}

func tsBatchDecode(t *testing.T, body []byte) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return v
}

func tsBatchHeaderHas(t *testing.T, c tsFilesCall, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := c.Header.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects message threads before making an API request
func TestTSPortBatchRejectsMessageThreads(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{tsBatchRequest("thread-request", "Hello", func(o *provider.GenerateOptions) {
			o.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"thread": map[string]interface{}{"type": "create"}}}
		})},
	})
	if err == nil || !strings.Contains(err.Error(), "Message Batches do not support message threads") {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d, want 0", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects unsupported request types before making an API request
func TestTSPortBatchRejectsUnsupportedRequestTypes(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{ID: "image-1"}}},
	})
	_ = tsBatchUnsupported(t, err, "batch request type: image")
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d, want 0", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > starts a batch from prepared requests and combines batch and inferred betas
func TestTSPortBatchStartsFromPreparedRequests(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsBatchResponseBody(map[string]interface{}{
		"processing_status": "in_progress",
		"request_counts":    map[string]interface{}{"processing": 2, "succeeded": 0, "errored": 0, "canceled": 0, "expired": 0},
		"results_url":       nil,
	}))}
	model := tsBatchProvider(t, f, map[string]string{"Provider-Header": "provider", "Anthropic-Beta": "provider-header-beta"})
	maxFrance, maxGermany := 100, 200
	freq := 0.5
	france := tsBatchRequest("france", "What is the capital of France?", func(o *provider.GenerateOptions) {
		o.MaxTokens, o.FrequencyPenalty = &maxFrance, &freq
		o.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"serviceTier": "auto"}}
	})
	germany := tsBatchRequest("germany", "What is the capital of Germany?", func(o *provider.GenerateOptions) {
		o.MaxTokens = &maxGermany
		o.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{
			"fallbacks": []interface{}{map[string]interface{}{"model": "claude-sonnet-4-5", "max_tokens": 150}},
		}}
	})
	germany.Text.ModelID = "claude-sonnet-4-5"

	result, err := model.DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests:        []provider.BatchV4Request{france, germany},
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"anthropicBeta": []interface{}{"batch-beta"}}},
		Headers:         map[string]string{"Operation-Header": "operation", "anthropic-beta": "operation-header-beta"},
		WebhookURL:      "https://example.com/batch-webhook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BatchID != "msgbatch_123" || result.Status != provider.BatchStatusPending || result.RawStatus != "in_progress" {
		t.Fatalf("result = %+v", result)
	}
	if want := (provider.BatchRequestCounts{Total: 2, Pending: 2}); result.RequestCounts == nil || *result.RequestCounts != want {
		t.Fatalf("requestCounts = %+v, want %+v", result.RequestCounts, want)
	}
	if len(result.Warnings) != 2 {
		t.Fatalf("warnings = %+v", result.Warnings)
	}
	w0, w1 := result.Warnings[0], result.Warnings[1]
	if w0.RequestID != "" || w0.Warning.Type != "unsupported" || w0.Warning.Feature != "webhookUrl" ||
		w0.Warning.Details != "The Anthropic Message Batches API does not support completion webhooks." {
		t.Errorf("warning 0 = %+v", w0)
	}
	if w1.RequestID != "france" || w1.Warning.Type != "unsupported" || w1.Warning.Feature != "frequencyPenalty" {
		t.Errorf("warning 1 = %+v", w1)
	}

	if len(f.calls) != 1 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	call := f.calls[0]
	text := func(s string) []interface{} {
		return []interface{}{map[string]interface{}{"role": "user", "content": []interface{}{map[string]interface{}{"type": "text", "text": s}}}}
	}
	want := map[string]interface{}{"requests": []interface{}{
		map[string]interface{}{"custom_id": "france", "params": map[string]interface{}{
			"model": "claude-3-haiku-20240307", "max_tokens": 100.0, "service_tier": "auto", "messages": text("What is the capital of France?"),
		}},
		map[string]interface{}{"custom_id": "germany", "params": map[string]interface{}{
			"model": "claude-sonnet-4-5", "max_tokens": 200.0,
			"fallbacks": []interface{}{map[string]interface{}{"model": "claude-sonnet-4-5", "max_tokens": 150.0}},
			"messages":  text("What is the capital of Germany?"),
		}},
	}}
	if !jsonEqual(t, tsBatchDecode(t, call.Body), want) {
		t.Errorf("body = %s", call.Body)
	}
	tsBatchHeaderHas(t, call, map[string]string{"x-api-key": "test-api-key", "provider-header": "provider", "operation-header": "operation"})
	var betas []string
	for _, b := range strings.Split(call.Header.Get("anthropic-beta"), ",") {
		betas = append(betas, strings.TrimSpace(b))
	}
	sort.Strings(betas)
	if !reflect.DeepEqual(betas, []string{"batch-beta", "server-side-fallback-2026-06-01"}) {
		t.Errorf("betas = %v, want exactly batch-beta and server-side-fallback-2026-06-01 (unique)", betas)
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects invalid batch-level betas %j before making an API request
func TestTSPortBatchRejectsInvalidBatchLevelBetas(t *testing.T) {
	for name, beta := range map[string]interface{}{"string": "batch-beta", "number array": []interface{}{123}, "null": nil} {
		t.Run(name, func(t *testing.T) {
			f := tsBatchNeverCalled(t)
			_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
				Requests:        []provider.BatchV4Request{tsBatchRequest("request-1", "Hello", nil)},
				ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"anthropicBeta": beta}},
			})
			_ = tsBatchInvalidArg(t, err, "providerOptions")
			if len(f.calls) != 0 {
				t.Fatalf("calls = %d", len(f.calls))
			}
		})
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects per-request betas before making an API request
func TestTSPortBatchRejectsPerRequestBetas(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{tsBatchRequest("request-1", "Hello", func(o *provider.GenerateOptions) {
			o.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"anthropicBeta": []interface{}{"request-beta"}}}
		})},
	})
	u := tsBatchUnsupported(t, err, "per-request providerOptions.anthropic.anthropicBeta")
	if u.Message != `Anthropic Message Batches do not support per-request betas (request "request-1"). Set providerOptions.anthropic.anthropicBeta on startBatch instead.` {
		t.Errorf("message = %q", u.Message)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects structured-output modes that require start-call context
func TestTSPortBatchRejectsJSONToolFallback(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{tsBatchRequest("request-1", "Return JSON", func(o *provider.GenerateOptions) {
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{
				"type": "object", "properties": map[string]interface{}{"answer": map[string]interface{}{"type": "string"}},
			}}
		})},
	})
	_ = tsBatchUnsupported(t, err, "batch responseFormat JSON-tool fallback")
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects aliased provider tool names that cannot be restored later
func TestTSPortBatchRejectsAliasedProviderToolNames(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
		Requests: []provider.BatchV4Request{tsBatchRequest("request-1", "Search", func(o *provider.GenerateOptions) {
			o.Tools = []types.Tool{{Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20250305", Name: "custom_search", ProviderArgs: map[string]interface{}{}}}
		})},
	})
	_ = tsBatchUnsupported(t, err, "aliased provider tool names in batches")
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects unsupported $feature
func TestTSPortBatchRejectsUnsupportedFeature(t *testing.T) {
	cases := []struct {
		feature string
		options map[string]interface{}
		message string
	}{
		{"providerOptions.anthropic.speed", map[string]interface{}{"speed": "fast"},
			`Anthropic Message Batches do not support speed (request "request-1").`},
		{"providerOptions.anthropic.fallbacks[].speed", map[string]interface{}{"fallbacks": []interface{}{map[string]interface{}{"model": "claude-sonnet-4-5", "speed": "standard"}}},
			`Anthropic Message Batches do not support fallback speed (request "request-1").`},
	}
	for _, c := range cases {
		t.Run(c.feature, func(t *testing.T) {
			f := tsBatchNeverCalled(t)
			_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{
				Requests: []provider.BatchV4Request{tsBatchRequest("request-1", "Hello", func(o *provider.GenerateOptions) {
					o.ProviderOptions = map[string]interface{}{"anthropic": c.options}
				})},
			})
			u := tsBatchUnsupported(t, err, c.feature)
			if u.Message != c.message {
				t.Errorf("message = %q, want %q", u.Message, c.message)
			}
			if len(f.calls) != 0 {
				t.Fatalf("calls = %d", len(f.calls))
			}
		})
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects invalid request IDs before making an API request
func TestTSPortBatchRejectsInvalidRequestIDs(t *testing.T) {
	f := tsBatchNeverCalled(t)
	model := tsBatchProvider(t, f, nil)
	_, err := model.DoStartBatch(context.Background(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{tsBatchRequest("invalid id", "Hello", nil)}})
	u := tsBatchInvalidArg(t, err, "requests")
	if u.Message != `Anthropic batch request ID "invalid id" must match ^[A-Za-z0-9_-]{1,64}$.` {
		t.Errorf("message = %q", u.Message)
	}
	_, err = model.DoStartBatch(context.Background(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{tsBatchRequest(strings.Repeat("a", 65), "Hello", nil)}})
	u = tsBatchInvalidArg(t, err, "requests")
	if !strings.Contains(u.Message, "must match ^[A-Za-z0-9_-]{1,64}$.") {
		t.Errorf("message = %q", u.Message)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > rejects duplicate request IDs before making an API request
func TestTSPortBatchRejectsDuplicateRequestIDs(t *testing.T) {
	f := tsBatchNeverCalled(t)
	_, err := tsBatchProvider(t, f, nil).DoStartBatch(context.Background(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{
		tsBatchRequest("duplicate", "First", nil), tsBatchRequest("duplicate", "Second", nil),
	}})
	u := tsBatchInvalidArg(t, err, "requests")
	if u.Message != `Anthropic batch request IDs must be unique; duplicate ID "duplicate".` {
		t.Errorf("message = %q", u.Message)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > cancels a batch
func TestTSPortBatchCancels(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsBatchResponseBody(map[string]interface{}{"processing_status": "canceling"}))}
	// The context stands in for the AbortSignal: the transport must see the
	// very context the caller passed.
	ctx := context.WithValue(context.Background(), tsBatchCtxKey{}, "signal")
	seen := false
	inner := f.respond
	f.respond = func(r *http.Request) (int, http.Header, []byte) {
		seen = r.Context().Value(tsBatchCtxKey{}) == "signal"
		return inner(r)
	}
	batch := tsBatchProvider(t, f, map[string]string{"Provider-Header": "provider"})
	res, err := batch.(provider.BatchV4Canceller).DoCancelBatch(ctx, provider.BatchV4OperationOptions{
		BatchID: "msgbatch_123", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.ProviderMetadata) != 0 {
		t.Errorf("result = %+v, want the empty result {}", res)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	c := f.calls[0]
	if c.Method != "POST" || c.URL != tsFilesBase+"/messages/batches/msgbatch_123/cancel" {
		t.Errorf("call = %s %s", c.Method, c.URL)
	}
	if !jsonEqual(t, tsBatchDecode(t, c.Body), map[string]interface{}{}) {
		t.Errorf("body = %q, want {}", c.Body)
	}
	tsBatchHeaderHas(t, c, map[string]string{"x-api-key": "test-api-key", "provider-header": "provider", "operation-header": "operation"})
	if !seen {
		t.Error("the caller's context did not reach the request")
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > lists and normalizes a page of batches
func TestTSPortBatchListsAndNormalizes(t *testing.T) {
	body := map[string]interface{}{
		"data": []interface{}{
			tsBatchResponseBody(map[string]interface{}{
				"id": "msgbatch_123", "processing_status": "in_progress",
				"request_counts": map[string]interface{}{"processing": 2, "succeeded": 1, "errored": 0, "canceled": 0, "expired": 0},
			}),
			tsBatchResponseBody(map[string]interface{}{"id": "msgbatch_122"}),
		},
		"first_id": "msgbatch_123", "last_id": "msgbatch_122", "has_more": true,
	}
	f := &tsFilesFake{respond: tsFilesJSON(body)}
	ctx := context.WithValue(context.Background(), tsBatchCtxKey{}, "signal")
	seen := false
	inner := f.respond
	f.respond = func(r *http.Request) (int, http.Header, []byte) {
		seen = r.Context().Value(tsBatchCtxKey{}) == "signal"
		return inner(r)
	}
	batch := tsBatchProvider(t, f, map[string]string{"Provider-Header": "provider"})
	limit := 2
	res, err := batch.(provider.BatchV4Lister).DoListBatches(ctx, provider.BatchV4ListOptions{
		Limit: &limit, Cursor: "msgbatch_122", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Batches) != 2 || res.NextCursor != "msgbatch_122" {
		t.Fatalf("result = %+v", res)
	}
	b0, b1 := res.Batches[0], res.Batches[1]
	if b0.BatchID != "msgbatch_123" || b0.Status != provider.BatchStatusPending || b0.RawStatus != "in_progress" ||
		b0.RequestCounts == nil || *b0.RequestCounts != (provider.BatchRequestCounts{Total: 3, Pending: 2, Completed: 1, Failed: 0}) {
		t.Errorf("batch 0 = %+v", b0)
	}
	if b1.BatchID != "msgbatch_122" || b1.Status != provider.BatchStatusCompleted || b1.RawStatus != "ended" {
		t.Errorf("batch 1 = %+v", b1)
	}
	c := f.calls[0]
	tsBatchHeaderHas(t, c, map[string]string{"x-api-key": "test-api-key", "provider-header": "provider", "operation-header": "operation"})
	q, err := url.ParseQuery(c.Query)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(map[string][]string(q), map[string][]string{"limit": {"2"}, "after_id": {"msgbatch_122"}}) {
		t.Errorf("query = %q, want exactly limit=2 and after_id=msgbatch_122", c.Query)
	}
	if !seen {
		t.Error("the caller's context did not reach the request")
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > omits the next cursor when there are no more batches
func TestTSPortBatchOmitsNextCursorWithoutMore(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(map[string]interface{}{"data": []interface{}{}, "first_id": nil, "last_id": nil, "has_more": false})}
	res, err := tsBatchProvider(t, f, nil).(provider.BatchV4Lister).DoListBatches(context.Background(), provider.BatchV4ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// TS resolves to {batches: []}: no nextCursor (and no provider metadata).
	if len(res.Batches) != 0 || res.NextCursor != "" || len(res.ProviderMetadata) != 0 {
		t.Errorf("result = %+v, want only an empty batches list", res)
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > forwards operation headers and the abort signal while retrieving results
func TestTSPortBatchForwardsOperationHeadersAndContextForResults(t *testing.T) {
	resultsPath := "/v1/messages/batches/msgbatch_123/results"
	batchBody, _ := json.Marshal(tsBatchResponseBody(nil))
	f := &tsFilesFake{}
	seen := 0
	f.respond = func(r *http.Request) (int, http.Header, []byte) {
		if r.Context().Value(tsBatchCtxKey{}) == "signal" {
			seen++
		}
		if r.URL.Path == resultsPath {
			return 200, http.Header{"Content-Type": {"application/x-jsonl"}}, []byte(`{"custom_id":"canceled","result":{"type":"canceled"}}`)
		}
		return 200, http.Header{"Content-Type": {"application/json"}}, batchBody
	}
	batch := tsBatchProvider(t, f, map[string]string{"Provider-Header": "provider"})
	ctx := context.WithValue(context.Background(), tsBatchCtxKey{}, "signal")
	stream, err := batch.DoGetBatchResults(ctx, provider.BatchV4OperationOptions{BatchID: "msgbatch_123", Headers: map[string]string{"Operation-Header": "operation"}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	_ = stream.Close()
	if len(f.calls) != 2 || seen != 2 {
		t.Fatalf("calls = %d, calls carrying the caller's context = %d, want 2 and 2", len(f.calls), seen)
	}
	for _, c := range f.calls {
		tsBatchHeaderHas(t, c, map[string]string{"provider-header": "provider", "operation-header": "operation"})
	}
}

// TS: packages/anthropic/src/anthropic-batch.test.ts :: Anthropic batch > exposes batch support on the provider
func TestTSPortBatchExposesBatchSupportOnProvider(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	p := New(Config{APIKey: "test-api-key"})
	var batch interface{} = p.ExperimentalBatch()
	// The five TS functions are the BatchV4 methods plus the optional canceller and lister.
	if _, ok := batch.(provider.BatchV4); !ok {
		t.Error("batch does not implement start, status and results")
	}
	if _, ok := batch.(provider.BatchV4Canceller); !ok {
		t.Error("batch does not implement doCancelBatch")
	}
	if _, ok := batch.(provider.BatchV4Lister); !ok {
		t.Error("batch does not implement doListBatches")
	}
	// No language model carries doStartBatch (TS: provider(), languageModel,
	// chat and messages are the single Go LanguageModel accessor).
	for _, id := range []string{tsBatchModel} {
		m, err := p.LanguageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := interface{}(m).(interface {
			DoStartBatch(context.Context, provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error)
		}); ok {
			t.Errorf("language model %s exposes DoStartBatch", id)
		}
	}
	if _, ok := interface{}(NewLanguageModel(p, tsBatchModel, nil)).(interface {
		DoStartBatch(context.Context, provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error)
	}); ok {
		t.Error("a directly constructed language model exposes DoStartBatch")
	}
}
