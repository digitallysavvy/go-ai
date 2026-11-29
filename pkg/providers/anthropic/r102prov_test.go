package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR102provNestedOptionsFollowZod(t *testing.T) {
	cases := []struct {
		name, js string
		tsReject bool
	}{
		{"bb pmb null", `{"thinking":{"type":"adaptive","blockBinding":{"prefixMismatchBehavior":null}}}`, true},
		{"bb missing pmb", `{"thinking":{"type":"adaptive","blockBinding":{}}}`, true},
		{"typeless bb ok", `{"thinking":{"blockBinding":{"prefixMismatchBehavior":"error"}}}`, false},
		{"typeless type null", `{"thinking":{"type":null,"blockBinding":{"prefixMismatchBehavior":"error"}}}`, true},
		{"enabled budget null", `{"thinking":{"type":"enabled","budgetTokens":null}}`, true},
		{"enabled budget ok", `{"thinking":{"type":"enabled","budgetTokens":2000}}`, false},
		{"disabled budget null", `{"thinking":{"type":"disabled","budgetTokens":null}}`, false},
		{"adaptive display null", `{"thinking":{"type":"adaptive","display":null}}`, true},
		{"taskBudget total null", `{"taskBudget":{"type":"tokens","total":null}}`, true},
		{"taskBudget remaining float", `{"taskBudget":{"type":"tokens","total":20000,"remaining":1.5}}`, true},
		{"taskBudget total float", `{"taskBudget":{"type":"tokens","total":20000.5}}`, true},
		{"cm trigger value null", `{"contextManagement":{"edits":[{"type":"clear_tool_uses_20250919","trigger":{"type":"input_tokens","value":null}}]}}`, true},
		{"cm trigger no type", `{"contextManagement":{"edits":[{"type":"clear_tool_uses_20250919","trigger":{"value":3}}]}}`, true},
		{"cm keep null", `{"contextManagement":{"edits":[{"type":"clear_thinking_20251015","keep":null}]}}`, true},
		{"cm keep all", `{"contextManagement":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]}}`, false},
		{"cm keep bad str", `{"contextManagement":{"edits":[{"type":"clear_thinking_20251015","keep":"most"}]}}`, true},
		{"cm keep tt", `{"contextManagement":{"edits":[{"type":"clear_thinking_20251015","keep":{"type":"thinking_turns","value":2}}]}}`, false},
		{"cm keep tt null value", `{"contextManagement":{"edits":[{"type":"clear_thinking_20251015","keep":{"type":"thinking_turns","value":null}}]}}`, true},
		{"cm bad edit type", `{"contextManagement":{"edits":[{"type":"zzz"}]}}`, true},
		{"cm compact trigger null", `{"contextManagement":{"edits":[{"type":"compact_20260112","trigger":null}]}}`, true},
		{"cm compact ok", `{"contextManagement":{"edits":[{"type":"compact_20260112","pauseAfterCompaction":true}]}}`, false},
		{"mcp token null", `{"mcpServers":[{"type":"url","name":"a","url":"b","authorizationToken":null,"toolConfiguration":null}]}`, false},
		{"mcp tc enabled null", `{"mcpServers":[{"type":"url","name":"a","url":"b","toolConfiguration":{"enabled":null,"allowedTools":null}}]}`, false},
		{"mcp name null", `{"mcpServers":[{"type":"url","name":null,"url":"b"}]}`, true},
		{"container id null", `{"container":{"id":null}}`, true},
		{"skill version null", `{"container":{"skills":[{"type":"anthropic","skillId":"x","version":null}]}}`, true},
		{"skill custom ref null val", `{"container":{"skills":[{"type":"custom","providerReference":{"a":null}}]}}`, true},
		{"skill custom ref ok", `{"container":{"skills":[{"type":"custom","providerReference":{"a":"b"}}]}}`, false},
		{"skill anthropic skillId null", `{"container":{"skills":[{"type":"anthropic","skillId":null}]}}`, true},
		{"fallbacks speed null", `{"fallbacks":[{"model":"x","speed":null}]}`, true},
		{"fallbacks model null", `{"fallbacks":[{"model":null}]}`, true},
		{"fallbacks max_tokens float", `{"fallbacks":[{"model":"x","max_tokens":1.5}]}`, true},
		{"fallbacks thinking null", `{"fallbacks":[{"model":"x","thinking":null}]}`, true},
		{"safeguards ctx null", `{"safeguards":[{"type":"dangerous_tool_use","classifierContext":null}]}`, true},
		{"compaction instr null", `{"compaction":{"type":"summarize","instructions":null}}`, true},
		{"metadata userId null", `{"metadata":{"userId":null}}`, true},
		{"thread continue null id", `{"thread":{"type":"continue","previousMessageId":null}}`, true},
		{"beta null item", `{"anthropicBeta":["a",null]}`, true},
		{"beta nonstring item", `{"anthropicBeta":["a",1]}`, true},
		{"excludeTools null item", `{"contextManagement":{"edits":[{"type":"clear_tool_uses_20250919","excludeTools":["a",null]}]}}`, true},
		{"cache ttl bad", `{"cacheControl":{"type":"ephemeral","ttl":"2h"}}`, true},
		{"cache type null", `{"cacheControl":{"type":null}}`, true},
		{"cache no type", `{"cacheControl":{}}`, true},
	}
	// Each row is one zod parse of anthropicLanguageModelOptions
	// (anthropic-language-model-options.ts at 3435be9d27): tsReject is whether
	// that parse fails.
	for _, c := range cases {
		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(c.js), &raw); err != nil {
			t.Fatal(err)
		}
		_, err := decodeAnthropicCallOptions(raw)
		if (err != nil) != c.tsReject {
			t.Errorf("%s: zod rejects=%v, Go error=%v", c.name, c.tsReject, err)
		}
	}
}

// The wire replay skips TS "should send the model id and settings" and
// "should not strip temperature / topP / topK when thinking is disabled": the
// TS tests pass topK 0.1 and Go TopK is an int. The same assertions run here
// with topK 1.
func TestR102provSettingsRequestBodyAndWarnings(t *testing.T) {
	temp, penalty := 0.5, 0.15
	topK, maxTokens := 1, 100
	msgs := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}
	model := NewLanguageModel(New(Config{APIKey: "k"}), "claude-3-haiku-20240307", nil)
	req, err := model.prepareRequest(&provider.GenerateOptions{
		Prompt: msgs, Temperature: &temp, MaxTokens: &maxTokens, TopK: &topK,
		StopSequences: []string{"abc", "def"}, FrequencyPenalty: &penalty,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(req.body)
	want := `{"max_tokens":100,"messages":[{"content":[{"text":"Hello","type":"text"}],"role":"user"}],"model":"claude-3-haiku-20240307","stop_sequences":["abc","def"],"temperature":0.5,"top_k":1}`
	if string(got) != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
	if len(req.warnings) != 1 || req.warnings[0].Type != "unsupported" || req.warnings[0].Feature != "frequencyPenalty" {
		t.Errorf("warnings = %#v, want one unsupported frequencyPenalty", req.warnings)
	}

	sonnet := NewLanguageModel(New(Config{APIKey: "k"}), "claude-sonnet-4-5", nil)
	req, err = sonnet.prepareRequest(&provider.GenerateOptions{
		Prompt: msgs, Temperature: &temp, MaxTokens: &maxTokens, TopK: &topK,
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"thinking": map[string]interface{}{"type": "disabled"}}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.body["temperature"] != 0.5 || req.body["top_k"] != 1 {
		t.Errorf("disabled thinking must keep sampling params: %v", req.body)
	}
	if th, _ := json.Marshal(req.body["thinking"]); string(th) != `{"type":"disabled"}` || len(req.warnings) != 0 {
		t.Errorf("thinking = %s, warnings = %#v", th, req.warnings)
	}
}

// The wire replay skips TS anthropic-batch.test.ts "starts a batch from
// prepared requests and combines batch and inferred betas" (provider-level
// headers are not in the recording). This is the same call and the same
// assertions: exact request body, headers, warnings and the combined betas.
func TestR102provBatchStartCombinesBatchAndInferredBetas(t *testing.T) {
	var (
		mu      sync.Mutex
		body    map[string]interface{}
		headers http.Header
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		_ = json.Unmarshal(raw, &body)
		headers = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msgbatch_123","type":"message_batch","processing_status":"in_progress",
			"request_counts":{"processing":2,"succeeded":0,"errored":0,"canceled":0,"expired":0},
			"created_at":"2024-01-01T00:00:00Z","expires_at":"2024-01-02T00:00:00Z","results_url":null}`))
	}))
	defer srv.Close()

	maxFrance, maxGermany, penalty := 100, 200, 0.5
	france := textBatchRequest("france", "claude-3-haiku-20240307", "What is the capital of France?")
	france.Text.Options.MaxTokens = &maxFrance
	france.Text.Options.FrequencyPenalty = &penalty
	france.Text.Options.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{"serviceTier": "auto"}}
	germany := textBatchRequest("germany", "claude-sonnet-4-5", "What is the capital of Germany?")
	germany.Text.Options.MaxTokens = &maxGermany
	germany.Text.Options.ProviderOptions = map[string]interface{}{"anthropic": map[string]interface{}{
		"fallbacks": []interface{}{map[string]interface{}{"model": "claude-sonnet-4-5", "max_tokens": 150}},
	}}

	p := New(Config{APIKey: "test-api-key", BaseURL: srv.URL,
		Headers: map[string]string{"Provider-Header": "provider", "Anthropic-Beta": "provider-header-beta"}})
	result, err := p.ExperimentalBatch().DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests:        []provider.BatchV4Request{france, germany},
		ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"anthropicBeta": []interface{}{"batch-beta"}}},
		Headers:         map[string]string{"Operation-Header": "operation", "anthropic-beta": "operation-header-beta"},
		WebhookURL:      "https://example.com/batch-webhook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BatchID != "msgbatch_123" || result.Status != provider.BatchStatusPending || result.RawStatus != "in_progress" ||
		result.RequestCounts == nil || result.RequestCounts.Total != 2 || result.RequestCounts.Pending != 2 {
		t.Errorf("result = %+v", result)
	}
	if len(result.Warnings) != 2 {
		t.Fatalf("warnings = %+v", result.Warnings)
	}
	if w := result.Warnings[0]; w.RequestID != "" || w.Warning.Type != "unsupported" || w.Warning.Feature != "webhookUrl" ||
		w.Warning.Details != "The Anthropic Message Batches API does not support completion webhooks." {
		t.Errorf("warning 0 = %+v", w)
	}
	if w := result.Warnings[1]; w.RequestID != "france" || w.Warning.Type != "unsupported" || w.Warning.Feature != "frequencyPenalty" {
		t.Errorf("warning 1 = %+v", w)
	}
	gotBody, _ := json.Marshal(body)
	wantBody := `{"requests":[` +
		`{"custom_id":"france","params":{"max_tokens":100,"messages":[{"content":[{"text":"What is the capital of France?","type":"text"}],"role":"user"}],"model":"claude-3-haiku-20240307","service_tier":"auto"}},` +
		`{"custom_id":"germany","params":{"fallbacks":[{"max_tokens":150,"model":"claude-sonnet-4-5"}],"max_tokens":200,"messages":[{"content":[{"text":"What is the capital of Germany?","type":"text"}],"role":"user"}],"model":"claude-sonnet-4-5"}}]}`
	if string(gotBody) != wantBody {
		t.Errorf("body = %s\nwant   %s", gotBody, wantBody)
	}
	if headers.Get("x-api-key") != "test-api-key" || headers.Get("Provider-Header") != "provider" || headers.Get("Operation-Header") != "operation" {
		t.Errorf("headers = %v", headers)
	}
	var betas []string
	for _, b := range strings.Split(strings.Join(headers.Values("anthropic-beta"), ","), ",") {
		betas = append(betas, strings.TrimSpace(b))
	}
	sort.Strings(betas)
	if strings.Join(betas, ",") != "batch-beta,server-side-fallback-2026-06-01" {
		t.Errorf("anthropic-beta = %v, want exactly batch-beta and server-side-fallback-2026-06-01", betas)
	}
}

// The wire replay skips TS "forwards operation headers and the abort signal
// while retrieving results" (provider-level headers are not in the recording):
// both requests (batch lookup and results download) carry the provider and the
// operation headers, and a cancelled context stops the call.
func TestR102provBatchResultsForwardOperationHeadersAndContext(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []http.Header
	)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	record := func(r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Header.Clone())
		mu.Unlock()
	}
	mux.HandleFunc("/messages/batches/msgbatch_123", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"id":"msgbatch_123","type":"message_batch","processing_status":"ended","request_counts":{"processing":0,"succeeded":0,"errored":0,"canceled":1,"expired":0},"created_at":"2024-01-01T00:00:00Z","expires_at":"2024-01-02T00:00:00Z","results_url":"` + srv.URL + `/results"}`))
	})
	mux.HandleFunc("/results", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"custom_id":"canceled","result":{"type":"canceled"}}` + "\n"))
	})
	b := New(Config{APIKey: "test-api-key", BaseURL: srv.URL, Headers: map[string]string{"Provider-Header": "provider"}}).ExperimentalBatch()
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{
		BatchID: "msgbatch_123", Headers: map[string]string{"Operation-Header": "operation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	_ = stream.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	for i, h := range calls {
		if h.Get("Provider-Header") != "provider" || h.Get("Operation-Header") != "operation" {
			t.Errorf("call %d headers = %v", i, h)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := b.DoGetBatchResults(ctx, provider.BatchV4OperationOptions{BatchID: "msgbatch_123"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: err = %v", err)
	}
}

// A Go-typed list ([]map[string]interface{}, []string) is the same zod input as
// its JSON form: fallbacks is accepted, and every null / required check sees
// the items.
func TestR102provTypedListsFollowTheirJSONForm(t *testing.T) {
	type M = map[string]interface{}
	accepted := map[string]M{
		"fallbacks":      {"fallbacks": []M{{"model": "claude-sonnet-4-5", "max_tokens": 150}}},
		"mcpServers":     {"mcpServers": []M{{"type": "url", "name": "n", "url": "u", "authorizationToken": nil}}},
		"container":      {"container": M{"skills": []M{{"type": "anthropic", "skillId": "pptx"}}}},
		"anthropicBeta":  {"anthropicBeta": []string{"a"}},
		"context edits":  {"contextManagement": M{"edits": []M{{"type": "clear_thinking_20251015", "keep": "all"}}}},
		"thinking typed": {"thinking": map[string]string{"type": "adaptive"}},
	}
	for name, raw := range accepted {
		o, err := decodeAnthropicCallOptions(raw)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if name == "fallbacks" && (len(o.Fallbacks) != 1 || o.Fallbacks[0].Model != "claude-sonnet-4-5") {
			t.Errorf("fallbacks = %+v", o.Fallbacks)
		}
	}
	rejected := map[string]M{
		"fallback speed null":    {"fallbacks": []M{{"model": "x", "speed": nil}}},
		"mcp name missing":       {"mcpServers": []M{{"type": "url", "url": "u"}}},
		"skill version null":     {"container": M{"skills": []M{{"type": "anthropic", "skillId": "a", "version": nil}}}},
		"edit keep null":         {"contextManagement": M{"edits": []M{{"type": "clear_thinking_20251015", "keep": nil}}}},
		"edit trigger value nil": {"contextManagement": M{"edits": []M{{"type": "compact_20260112", "trigger": M{"type": "input_tokens", "value": nil}}}}},
	}
	for name, raw := range rejected {
		if _, err := decodeAnthropicCallOptions(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestR102provTypedNamespaceIsReadThroughItsJSONForm(t *testing.T) {
	for name, v := range map[string]interface{}{
		"map[string]string": map[string]string{"effort": "high"},
		"map[string]bool":   map[string]bool{"sendReasoning": true},
	} {
		o, err := decodeAnthropicCallOptionsAt(map[string]interface{}{"anthropic": v}, "anthropic")
		if err != nil || o == nil {
			t.Errorf("%s: %+v, %v", name, o, err)
		}
	}
	for name, v := range map[string]interface{}{"string": "high", "number": 3, "array": []string{"a"}} {
		if _, err := decodeAnthropicCallOptionsAt(map[string]interface{}{"anthropic": v}, "anthropic"); err == nil {
			t.Errorf("%s: a non-object namespace was accepted", name)
		}
	}
}
