package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func codexBatchReference() BatchReference {
	return BatchReference{Version: 2, ID: "batch-123", Provider: "mock-provider"}
}

func codexBatchStartResponse() *provider.BatchV4StartResult {
	return &provider.BatchV4StartResult{BatchID: "batch-123", BatchV4Status: provider.BatchV4Status{Status: "pending"}, Warnings: []provider.BatchV4Warning{}}
}

func codexBatchRecording(calls *[]provider.BatchV4StartOptions) *mockBatchV4 {
	return &mockBatchV4{providerName: "mock-provider", startFn: func(_ context.Context, opts provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error) {
		*calls = append(*calls, opts)
		return codexBatchStartResponse(), nil
	}}
}

func codexBatchText(id, model, prompt string) BatchRequest {
	return BatchRequest{Text: &BatchTextRequest{ID: id, Model: model, Prompt: prompt}}
}

func codexBatchHeaders() map[string]string {
	return map[string]string{"user-agent": "ai/" + sdkversion.Version}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > normalizes image requests before starting a batch
func TestTSPortCodexMedia2BatchImageOptions(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: codexBatchRecording(&calls), Requests: []BatchRequest{
		{Image: &BatchImageRequest{ID: "request-1", Model: "image-model", Prompt: "A red panda", N: intPtrT(2), AspectRatio: "16:9"}},
	}})
	if err != nil || len(calls) != 1 || len(calls[0].Requests) != 1 || calls[0].Requests[0].Image == nil {
		t.Fatalf("calls = %#v, error = %v, want one start call with one image request", calls, err)
	}
	got := calls[0].Requests[0]
	image := *got.Image
	// This is a provider call struct with no JSON tags. Treat nil and empty as
	// the same absent options, while retaining every other field comparison.
	if len(image.Options.ProviderOptions) == 0 {
		image.Options.ProviderOptions = nil
	}
	got.Image = &image
	want := provider.BatchV4Request{Type: "image", Image: &provider.ImageBatchV4Request{
		ID: "request-1", ModelID: "image-model", Options: provider.ImageGenerateOptions{Prompt: "A red panda", N: intPtrT(2), AspectRatio: "16:9"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("request = %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: getBatchStatus > returns the latest status without the batch reference
func TestTSPortCodexMedia2BatchStatusOnly(t *testing.T) {
	var calls []provider.BatchV4OperationOptions
	api := &mockBatchV4{providerName: "mock-provider", statusFn: func(_ context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4Status, error) {
		calls = append(calls, opts)
		return &provider.BatchV4Status{
			Status: "completed", RawStatus: "ended", RequestCounts: &provider.BatchRequestCounts{Total: 2, Pending: 0, Completed: 1, Failed: 1},
		}, nil
	}}
	ref := codexBatchReference()
	r, err := ExperimentalGetBatchStatus(t.Context(), GetBatchStatusOptions{Provider: api, Batch: ref, MaxRetries: new(int)})
	wantCalls := []provider.BatchV4OperationOptions{{BatchID: "batch-123", Headers: codexBatchHeaders()}}
	wantStatus := provider.BatchV4Status{
		Status: "completed", RawStatus: "ended", RequestCounts: &provider.BatchRequestCounts{Total: 2, Pending: 0, Completed: 1, Failed: 1},
	}
	// Go takes only the reference and returns it alongside the latest status.
	if err != nil || r == nil || r.BatchReference != ref || !reflect.DeepEqual(r.BatchV4Status, wantStatus) || !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("result = %#v, want reference %#v and status %#v, calls = %#v, error = %v", r, ref, wantStatus, calls, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: cancelBatch > requests cancellation and returns provider metadata
func TestTSPortCodexMedia2BatchCancel(t *testing.T) {
	pm := map[string]interface{}{"mock": map[string]interface{}{"cancellation": "requested"}}
	var calls []provider.BatchV4OperationOptions
	api := &mockBatchV4WithCanceller{mockBatchV4: &mockBatchV4{providerName: "mock-provider"}, cancelFn: func(_ context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4CancelResult, error) {
		calls = append(calls, opts)
		return &provider.BatchV4CancelResult{ProviderMetadata: pm}, nil
	}}
	r, err := ExperimentalCancelBatch(t.Context(), CancelBatchOptions{Provider: api, Batch: codexBatchReference()})
	want := []provider.BatchV4OperationOptions{{BatchID: "batch-123", Headers: codexBatchHeaders()}}
	if err != nil || !reflect.DeepEqual(r, &CancelBatchResult{ProviderMetadata: pm}) || !reflect.DeepEqual(calls, want) {
		t.Fatalf("result=%#v, calls=%#v, want %#v, error=%v", r, calls, want, err)
	}
}

func TestTSPortCodexMedia2BatchUnsupported(t *testing.T) {
	api := &mockBatchV4{providerName: "mock-provider"}
	// TS: packages/ai/src/batch/batch.test.ts :: cancelBatch > throws when cancellation is unsupported
	t.Run("Cancel", func(t *testing.T) {
		_, err := ExperimentalCancelBatch(t.Context(), CancelBatchOptions{Provider: api, Batch: codexBatchReference()})
		var unsupported *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &unsupported) || unsupported.Functionality != "batch cancellation" {
			t.Fatalf("error=%v", err)
		}
	})
	// TS: packages/ai/src/batch/batch.test.ts :: listBatches > throws when listing is unsupported
	t.Run("List", func(t *testing.T) {
		_, err := ExperimentalListBatches(t.Context(), ListBatchesOptions{Provider: api})
		var unsupported *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &unsupported) || unsupported.Functionality != "batch listing" {
			t.Fatalf("error=%v", err)
		}
	})
	// TS: packages/ai/src/batch/batch.test.ts :: startBatch > rejects providers without batch support
	t.Run("Start", func(t *testing.T) {
		_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: &testutil.MockProvider{},
			Requests: []BatchRequest{codexBatchText("request-1", "mock-model-id", "hello")}})
		if !providererrors.IsUnsupportedFunctionalityError(err) {
			t.Fatalf("error=%v", err)
		}
	})
}

type codexBatchReceiver struct {
	*mockBatchV4
	used **codexBatchReceiver
}

func (m *codexBatchReceiver) DoListBatches(context.Context, provider.BatchV4ListOptions) (*provider.BatchV4ListResult, error) {
	*m.used = m
	return &provider.BatchV4ListResult{Batches: []provider.BatchV4ListItem{}}, nil
}

// TS: packages/ai/src/batch/batch.test.ts :: listBatches > preserves the batch API as the method receiver
func TestTSPortCodexMedia2BatchListReceiver(t *testing.T) {
	var used *codexBatchReceiver
	api := &codexBatchReceiver{mockBatchV4: &mockBatchV4{providerName: "mock-provider"}, used: &used}
	r, err := ExperimentalListBatches(t.Context(), ListBatchesOptions{Provider: api, MaxRetries: new(int)})
	if err != nil || used != api || !reflect.DeepEqual(r, &ListBatchesResult{Batches: []Batch{}}) {
		t.Fatalf("result=%#v, same receiver=%t, error=%v", r, used == api, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: listBatches > returns normalized batch references and the next cursor
func TestTSPortCodexMedia2BatchList(t *testing.T) {
	pm := map[string]interface{}{"mock": map[string]interface{}{"page": 1}}
	status := provider.BatchV4Status{Status: "completed", RawStatus: "done"}
	var got provider.BatchV4ListOptions
	api := &mockBatchV4WithLister{mockBatchV4: &mockBatchV4{providerName: "mock-provider"}, listFn: func(_ context.Context, opts provider.BatchV4ListOptions) (*provider.BatchV4ListResult, error) {
		got = opts
		return &provider.BatchV4ListResult{Batches: []provider.BatchV4ListItem{{BatchID: "batch-456", BatchV4Status: status}}, NextCursor: "cursor-2", ProviderMetadata: pm}, nil
	}}
	result, err := ExperimentalListBatches(t.Context(), ListBatchesOptions{Provider: api, Limit: intPtrT(20), Cursor: "cursor-1", MaxRetries: new(int)})
	wantOptions := provider.BatchV4ListOptions{Headers: codexBatchHeaders(), Limit: intPtrT(20), Cursor: "cursor-1"}
	wantResult := &ListBatchesResult{Batches: []Batch{{BatchReference: BatchReference{Version: 2, ID: "batch-456", Provider: "mock-provider"}, BatchV4Status: status}}, NextCursor: "cursor-2", ProviderMetadata: pm}
	if err != nil || !reflect.DeepEqual(result, wantResult) || !reflect.DeepEqual(got, wantOptions) {
		t.Fatalf("result=%#v, options=%#v, error=%v", result, got, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > rejects unsupported request types before starting a batch
func TestTSPortCodexMedia2BatchInvalidRequestType(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	api := codexBatchRecording(&calls)
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{{}}})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "requests" || len(calls) != 0 {
		t.Fatalf("start calls=%d, error=%v", len(calls), err)
	}
}

func TestTSPortCodexMedia2BatchResolveProvider(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		global      bool
	}{
		// TS: packages/ai/src/batch/batch.test.ts :: startBatch > uses the global default provider when provider is omitted
		{"Default", "anthropic/claude-sonnet-5", true},
		// TS: packages/ai/src/batch/batch.test.ts :: startBatch > resolves the batch service from a provider
		{"Explicit", "default-model-id", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []provider.BatchV4StartOptions
			api := mockBatchProvider{batch: codexBatchRecording(&calls)}
			opts := StartBatchOptions{Provider: api, Requests: []BatchRequest{codexBatchText("request-1", tc.model, "hello")}}
			if tc.global {
				prev := configuredDefaultProvider()
				SetDefaultProvider(api)
				t.Cleanup(func() { SetDefaultProvider(prev) })
				opts.Provider = nil
			}
			_, err := ExperimentalStartBatch(t.Context(), opts)
			if err != nil || len(calls) != 1 || len(calls[0].Requests) != 1 {
				t.Fatalf("calls=%#v, error=%v", calls, err)
			}
			r := calls[0].Requests[0]
			if r.Type != "text" || r.RequestID() != "request-1" || r.RequestModelID() != tc.model {
				t.Fatalf("request=%#v", r)
			}
		})
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > normalizes requests and returns the acknowledged batch
func TestTSPortCodexMedia2BatchStartOptions(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	api := codexBatchRecording(&calls)
	status := provider.BatchV4Status{Status: "pending", RawStatus: "validating", RequestCounts: &provider.BatchRequestCounts{Total: 1, Pending: 1}, CreatedAt: "2026-08-03T12:00:00.000Z"}
	api.startFn = func(_ context.Context, opts provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error) {
		calls = append(calls, opts)
		return &provider.BatchV4StartResult{BatchID: "batch-456", BatchV4Status: status, Warnings: []provider.BatchV4Warning{}}, nil
	}
	temp, topP, pres, freq := 0.0, 0.9, 0.1, 0.2
	reason := types.ReasoningLevel("low")
	perRequest := map[string]interface{}{"mock": map[string]interface{}{"perRequest": true}}
	batchPM := map[string]interface{}{"mock": map[string]interface{}{"batch": true}}
	text := "What is the capital of France?"
	req := BatchRequest{Text: &BatchTextRequest{ID: "request-1", Model: "request-model-id", Prompt: text, MaxTokens: intPtrT(100), Temperature: &temp, TopP: &topP,
		TopK: intPtrT(10), PresencePenalty: &pres, FrequencyPenalty: &freq, StopSequences: []string{"STOP"}, Seed: intPtrT(42), Reasoning: &reason, ProviderOptions: perRequest}}
	r, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{req}, ProviderOptions: batchPM, Headers: map[string]string{"x-test": "test-value"}})
	want := &StartBatchResult{Batch: Batch{BatchReference: BatchReference{Version: 2, ID: "batch-456", Provider: "mock-provider"}, BatchV4Status: status}, Warnings: []provider.BatchV4Warning{}}
	if err != nil || !reflect.DeepEqual(r, want) || len(calls) != 1 || len(calls[0].Requests) != 1 {
		t.Fatalf("result=%#v calls=%#v error=%v", r, calls, err)
	}
	c := calls[0]
	x := c.Requests[0]
	if x.Type != "text" || x.RequestID() != "request-1" || x.RequestModelID() != "request-model-id" || !reflect.DeepEqual(c.ProviderOptions, batchPM) ||
		!reflect.DeepEqual(c.Headers, map[string]string{"x-test": "test-value", "user-agent": "ai/" + sdkversion.Version}) {
		t.Fatalf("provider call=%#v", c)
	}
	o := x.Text.Options
	wantPrompt := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}}
	if !reflect.DeepEqual(o.Prompt.Messages, wantPrompt) || !reflect.DeepEqual(o.MaxTokens, intPtrT(100)) || !reflect.DeepEqual(o.Temperature, &temp) ||
		!reflect.DeepEqual(o.TopP, &topP) || !reflect.DeepEqual(o.TopK, intPtrT(10)) || !reflect.DeepEqual(o.PresencePenalty, &pres) ||
		!reflect.DeepEqual(o.FrequencyPenalty, &freq) || !reflect.DeepEqual(o.StopSequences, []string{"STOP"}) || !reflect.DeepEqual(o.Seed, intPtrT(42)) ||
		!reflect.DeepEqual(o.Reasoning, &reason) || !reflect.DeepEqual(o.ProviderOptions, perRequest) {
		t.Fatalf("text options = %#v", o)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > rejects empty and duplicate request IDs
func TestTSPortCodexMedia2BatchInvalidIDs(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	api := codexBatchRecording(&calls)
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{}})
	if !providererrors.IsInvalidArgumentError(err) {
		t.Fatalf("empty request error=%v", err)
	}
	_, err = ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{
		codexBatchText("duplicate", "mock-model-id", "one"), codexBatchText("duplicate", "mock-model-id", "two"),
	}})
	if err == nil || !strings.Contains(err.Error(), "request IDs must be unique") || len(calls) != 0 {
		t.Fatalf("calls=%#v, duplicate error=%v", calls, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > forwards the webhook URL to the batch service
func TestTSPortCodexMedia2BatchWebhook(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	api := codexBatchRecording(&calls)
	const url = "https://example.com/batch-webhook"
	r, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{codexBatchText("request-1", "mock-model-id", "hello")}, WebhookURL: url})
	if err != nil || len(calls) != 1 || calls[0].WebhookURL != url || !reflect.DeepEqual(r.Warnings, []provider.BatchV4Warning{}) {
		t.Fatalf("result=%#v calls=%#v error=%v", r, calls, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > logs request warnings with the request model
func TestTSPortCodexMedia2BatchWarningModel(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	logs := core23LogWarnings(t)
	w := types.Warning{Type: "other", Message: "request warning"}
	api := &mockBatchV4{providerName: "mock-provider", startFn: func(context.Context, provider.BatchV4StartOptions) (*provider.BatchV4StartResult, error) {
		r := codexBatchStartResponse()
		r.Warnings = []provider.BatchV4Warning{{RequestID: "request-2", Warning: w}}
		return r, nil
	}}
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{
		codexBatchText("request-1", "default-model", "hello"), codexBatchText("request-2", "override-model", "hello"),
	}})
	want := []LogWarningsOptions{{Warnings: []types.Warning{w}, Provider: "mock-provider", Model: "override-model"}}
	if err != nil || !reflect.DeepEqual(logs(), want) {
		t.Fatalf("logger=%#v, want %#v, error=%v", logs(), want, err)
	}
}

func codexBatchWeatherSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}},
		"required": []string{"city"}, "additionalProperties": false}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > forwards definition-only tools without executing them
func TestTSPortCodexMedia2BatchToolDefinition(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	api := codexBatchRecording(&calls)
	executions := 0
	req := codexBatchText("request-1", "mock-model-id", "What is the weather in Paris?")
	req.Text.Tools = []types.Tool{{Name: "weather", Description: "Get the weather for a city.", Parameters: codexBatchWeatherSchema(),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executions++
			return map[string]interface{}{"temperature": 20}, nil
		}}}
	req.Text.ToolChoice = types.ToolChoice{Type: "required"}
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: api, Requests: []BatchRequest{req}})
	if err != nil || executions != 0 || len(calls) != 1 || len(calls[0].Requests) != 1 {
		t.Fatalf("calls=%#v executions=%d error=%v", calls, executions, err)
	}
	o := calls[0].Requests[0].Text.Options
	if len(o.Tools) != 1 || o.Tools[0].Name != "weather" || o.Tools[0].Description != "Get the weather for a city." ||
		!reflect.DeepEqual(o.Tools[0].Parameters, codexBatchWeatherSchema()) || o.Tools[0].ProviderExecuted || o.ToolChoice.Type != "required" {
		t.Fatalf("tools=%#v choice=%#v", o.Tools, o.ToolChoice)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > does not send a response format without an output specification
func TestTSPortCodexMedia2BatchNoOutputFormat(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: codexBatchRecording(&calls),
		Requests: []BatchRequest{codexBatchText("request-1", "mock-model-id", "translate")}})
	if err != nil || len(calls) != 1 || len(calls[0].Requests) != 1 || calls[0].Requests[0].Text.Options.ResponseFormat != nil {
		t.Fatalf("calls=%#v error=%v", calls, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > rejects incompatible definitions for the same tool name
func TestTSPortCodexMedia2BatchConflictingTools(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	a, b := codexBatchText("request-1", "mock-model-id", "hello"), codexBatchText("request-2", "mock-model-id", "hello")
	a.Text.Tools = []types.Tool{{Name: "lookup", Parameters: map[string]interface{}{"type": "string"}}}
	b.Text.Tools = []types.Tool{{Name: "lookup", Parameters: map[string]interface{}{"type": "number"}}}
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: codexBatchRecording(&calls), Requests: []BatchRequest{a, b}})
	if err == nil || !strings.Contains(err.Error(), `tool "lookup" must have the same definition in every batch request`) || len(calls) != 0 {
		t.Fatalf("calls=%#v error=%v", calls, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: getBatchStatus > rejects an incompatible provider
func TestTSPortCodexMedia2BatchWrongProvider(t *testing.T) {
	batch := codexBatchReference()
	batch.Provider = "different-provider"
	_, err := ExperimentalGetBatchStatus(t.Context(), GetBatchStatusOptions{Provider: &mockBatchV4{providerName: "mock-provider"}, Batch: batch})
	if !providererrors.IsInvalidArgumentError(err) {
		t.Fatalf("error=%v", err)
	}
}

func codexBatchUsage() types.Usage {
	in, out, total, noCache, read, text, reason := int64(3), int64(5), int64(8), int64(2), int64(1), int64(4), int64(1)
	return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total,
		InputDetails:  &types.InputTokenDetails{NoCacheTokens: &noCache, CacheReadTokens: &read},
		OutputDetails: &types.OutputTokenDetails{TextTokens: &text, ReasoningTokens: &reason}}
}

func codexBatchResults(items ...provider.BatchV4ItemResult) *mockBatchV4 {
	return &mockBatchV4{providerName: "mock-provider", resultsFn: func(context.Context, provider.BatchV4OperationOptions) (provider.BatchV4ItemResultStream, error) {
		return &mockBatchItemStream{items: items}, nil
	}}
}

// TS: packages/ai/src/batch/batch.test.ts :: getBatchResults > opens eagerly and streams normalized item results
func TestTSPortCodexMedia2BatchEagerResults(t *testing.T) {
	date := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	meta := map[string]interface{}{"mock": map[string]interface{}{"result": true}}
	response := &types.ResponseMetadata{ID: "response-1", Timestamp: date, ModelID: "provider-model-id"}
	data := &types.GenerateResult{Text: "Paris", Content: []types.ContentPart{types.TextContent{Text: "Paris"}}, FinishReason: "stop", RawFinishReason: "stop",
		Usage: codexBatchUsage(), Warnings: []types.Warning{}, ResponseMetadata: response, ProviderMetadata: meta}
	items := []provider.BatchV4ItemResult{
		{Type: "text", ID: "request-1", Status: "succeeded", TextResult: data},
		{Type: "text", ID: "request-2", Status: "failed", Error: &provider.BatchError{Message: "request failed", Code: "bad_request"}},
	}
	api := codexBatchResults(items...)
	saved := api.resultsFn
	calls := 0
	api.resultsFn = func(ctx context.Context, o provider.BatchV4OperationOptions) (provider.BatchV4ItemResultStream, error) {
		calls++
		return saved(ctx, o)
	}
	stream, err := ExperimentalGetBatchResults(t.Context(), GetBatchResultsOptions{Provider: api, Batch: codexBatchReference(), MaxRetries: new(int)})
	if err != nil || calls != 1 {
		t.Fatalf("eager calls=%d error=%v", calls, err)
	}
	defer func() { _ = stream.Close() }()
	got, err := codexDrainMediaParts(stream)
	want := []BatchItemResult{
		{Type: "text", ID: "request-1", Status: "succeeded", Text: data},
		{Type: "text", ID: "request-2", Status: "failed", Error: &provider.BatchError{Message: "request failed", Code: "bad_request"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("results=%#v want=%#v error=%v", got, want, err)
	}
}

func TestTSPortCodexMedia2BatchToolResults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider bool
	}{
		// TS: packages/ai/src/batch/batch.test.ts :: getBatchResults > normalizes provider-executed tool content and preserves usage
		{"ProviderExecuted", true},
		// TS: packages/ai/src/batch/batch.test.ts :: getBatchResults > normalizes client tool calls with their definitions without executing them
		{"ClientDefinition", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const raw = `{"city":"Paris"}`
			in := map[string]interface{}{"city": "Paris"}
			out := map[string]interface{}{"temperature": 20}
			call := types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Input: raw, ProviderExecuted: tc.provider, Dynamic: tc.provider}
			data := &types.GenerateResult{Content: []types.ContentPart{call},
				ToolCalls:    []types.ToolCall{{ID: "call-1", ToolName: "weather", RawArguments: raw, ProviderExecuted: tc.provider, Dynamic: tc.provider}},
				FinishReason: "tool-calls", RawFinishReason: "tool_use", Usage: codexBatchUsage(), Warnings: []types.Warning{}}
			if tc.provider {
				data.Content = append(data.Content, types.ToolResultContent{ToolCallID: "call-1", ToolName: "weather", Result: out, ProviderExecuted: true, Dynamic: true})
				data.ProviderMetadata = map[string]interface{}{"mock": map[string]interface{}{"result": true}}
			}
			api := codexBatchResults(provider.BatchV4ItemResult{Type: "text", ID: "request-1", Status: "succeeded", TextResult: data})
			opts := GetBatchResultsOptions{Provider: api, Batch: codexBatchReference(), MaxRetries: new(int)}
			executions := 0
			if !tc.provider {
				opts.Tools = []types.Tool{{Name: "weather", Parameters: codexBatchWeatherSchema(), Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executions++
					return out, nil
				}}}
			}
			stream, err := ExperimentalGetBatchResults(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			items, err := codexDrainMediaParts(stream)
			if err != nil || executions != 0 || len(items) != 1 || items[0].ID != "request-1" || items[0].Type != "text" || items[0].Status != "succeeded" || items[0].Text == nil {
				t.Fatalf("results=%#v executions=%d error=%v", items, executions, err)
			}
			result := items[0].Text
			if len(result.Content) == 0 {
				t.Fatal("missing tool content")
			}
			got, ok := result.Content[0].(types.ToolCallContent)
			if !ok || got.ToolCallID != "call-1" || got.ToolName != "weather" || !reflect.DeepEqual(got.Arguments, in) || got.Invalid || got.ProviderExecuted != tc.provider || got.Dynamic != tc.provider || len(got.ProviderMetadata) != 0 {
				t.Fatalf("tool call = %#v", result.Content[0])
			}
			if !tc.provider {
				if len(result.Content) != 1 {
					t.Fatalf("client content=%#v", result.Content)
				}
				return
			}
			if len(result.Content) != 2 {
				t.Fatalf("provider content=%#v", result.Content)
			}
			part, ok := result.Content[1].(types.ToolResultContent)
			if !ok || part.ToolCallID != "call-1" || part.ToolName != "weather" || !reflect.DeepEqual(part.Input, in) ||
				!reflect.DeepEqual(part.Result, out) || !part.ProviderExecuted || !part.Dynamic {
				t.Fatalf("tool result=%#v", result.Content[1])
			}
			if result.Text != "" || result.FinishReason != "tool-calls" || result.RawFinishReason != "tool_use" ||
				!reflect.DeepEqual(result.Usage, codexBatchUsage()) || !reflect.DeepEqual(result.ProviderMetadata, data.ProviderMetadata) {
				t.Fatalf("provider result=%#v", result)
			}
		})
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: getBatchResults > normalizes successful image results
func TestTSPortCodexMedia2BatchImageResult(t *testing.T) {
	date := time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)
	entry := map[string]interface{}{"revisedPrompt": "A vivid red panda"}
	metadata := map[string]interface{}{"mock": map[string]interface{}{"images": []interface{}{entry}}}
	raw := &types.ImageResult{Base64Images: []string{"aGVsbG8="}, Warnings: []types.Warning{}, ProviderMetadata: metadata, Usage: types.ImageUsage{InputTokens: 2, OutputTokens: 3, TotalTokens: 5},
		Response: &types.ResponseMetadata{Timestamp: date, ModelID: "image-model", Headers: map[string]string{"x-request-id": "request-1"}}}
	api := codexBatchResults(provider.BatchV4ItemResult{Type: "image", ID: "image-1", Status: "succeeded", ImageResult: raw})
	s, err := ExperimentalGetBatchResults(t.Context(), GetBatchResultsOptions{Provider: api, Batch: codexBatchReference(), MaxRetries: new(int)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	items, err := codexDrainMediaParts(s)
	if err != nil || len(items) != 1 || items[0].ID != "image-1" || items[0].Type != "image" || items[0].Status != "succeeded" || len(items[0].Images) != 1 || !reflect.DeepEqual(items[0].Image, raw) {
		t.Fatalf("results=%#v error=%v", items, err)
	}
	file := items[0].Images[0]
	if file.Base64() != "aGVsbG8=" || !reflect.DeepEqual(file.ProviderMetadata, map[string]interface{}{"mock": entry}) {
		t.Fatalf("file=%#v", file)
	}
}
