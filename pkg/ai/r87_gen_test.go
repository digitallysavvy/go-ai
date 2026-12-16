package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const r87genSecretURL = "https://user:password@model.example.test:8443/private?key=secret#fragment"

var r87genSecretPattern = regexp.MustCompile(`password|private|secret|fragment`)

// r87genURLStream is a provider stream that reports its request body and
// URL (provider.StreamRequestBody and the RequestURL capability).
type r87genURLStream struct {
	*testutil.MockTextStream
	body interface{}
	url  string
}

func (s *r87genURLStream) RequestBody() interface{} { return s.body }
func (s *r87genURLStream) RequestURL() string       { return s.url }

// TS: packages/ai/src/telemetry/get-request-origin.test.ts :: preserves metadata and its input while removing sensitive URL components
//
// Go reads the request metadata through GenerateText: the body is kept as
// given and the url becomes its origin. The TS assertion that the frozen
// input still holds the password is not made (Go passes the URL as a string
// and has no shared object to mutate).
//
// TestR87genGenerateTextSanitizesRequestURL ports generate-text.test.ts
// (934100cad4) "sanitizes provider request URLs": the step results and the
// result request carry only the origin, whatever Include says.
func TestR87genGenerateTextSanitizesRequestURL(t *testing.T) {
	for _, include := range []*IncludeOptions{nil, {RequestBody: true, RequestMessages: true}} {
		model := &testutil.MockLanguageModel{
			DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					Text:         "hello",
					Content:      []types.ContentPart{types.TextContent{Text: "hello"}},
					FinishReason: types.FinishReasonStop,
					RawRequest:   map[string]interface{}{"model": "m"},
					RequestURL:   r87genSecretURL,
				}, nil
			},
		}
		result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hello", Include: include})
		if err != nil {
			t.Fatal(err)
		}
		if result.Request.URL != "https://model.example.test:8443" {
			t.Errorf("include %v: result.Request.URL = %q", include, result.Request.URL)
		}
		if len(result.Steps) != 1 || result.Steps[0].Request.URL != "https://model.example.test:8443" {
			t.Errorf("include %v: step request = %+v", include, result.Steps)
		}
		if include != nil && !reflect.DeepEqual(result.Steps[0].Request.Body, map[string]interface{}{"model": "m"}) {
			t.Errorf("include %v: request body = %v, want it preserved", include, result.Steps[0].Request.Body)
		}
		raw, _ := json.Marshal(result)
		if r87genSecretPattern.Match(raw) {
			t.Errorf("include %v: result JSON leaks the URL: %s", include, raw)
		}
	}
}

// TS: packages/ai/src/telemetry/get-request-origin.test.ts :: omits unavailable HTTP origins (%s)
//
// TestR87genGenerateTextOmitsNonHTTPRequestURL: TS sanitizeRequestMetadata
// drops a url that has no http(s) origin.
func TestR87genGenerateTextOmitsNonHTTPRequestURL(t *testing.T) {
	for _, u := range []string{"", "not a URL", "/relative", "file:///etc/passwd", "data:text/plain,secret"} {
		model := &testutil.MockLanguageModel{
			DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop, RequestURL: u, RawRequest: "keep"}, nil
			},
		}
		result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hello", Include: &IncludeOptions{RequestBody: true}})
		if err != nil {
			t.Fatal(err)
		}
		if result.Request.URL != "" || result.Steps[0].Request.URL != "" {
			t.Errorf("%q: request URL %q / %q, want none", u, result.Request.URL, result.Steps[0].Request.URL)
		}
		if result.Steps[0].Request.Body != "keep" {
			t.Errorf("%q: request body = %v, want it kept", u, result.Steps[0].Request.Body)
		}
	}
}

// TS: packages/ai/src/telemetry/get-request-origin.test.ts :: preserves requests without endpoint metadata
//
// Go has no undefined request: the case is a provider result without a request
// url, whose body is kept and whose url stays unset.
func TestV060Core4GenerateTextKeepsRequestWithoutURL(t *testing.T) {
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop, RawRequest: "keep"}, nil
		},
	}
	result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hello", Include: &IncludeOptions{RequestBody: true}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Request.URL != "" || result.Request.Body != "keep" || result.Steps[0].Request.Body != "keep" {
		t.Fatalf("request = %+v, step request = %+v", result.Request, result.Steps[0].Request)
	}
}

// TestR87genStreamObjectRequestBody: TS stream-object.ts resolves request
// (the result's and the step-end / end events') from doStream's request,
// so a provider stream's request body reaches them as in GenerateObject.
// Go reported an empty request for StreamObject.
func TestR87genStreamObjectRequestBody(t *testing.T) {
	body := map[string]interface{}{"model": "m", "stream": true}
	model := &testutil.MockLanguageModel{
		StructuredSupport: true,
		DoStreamFunc: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
			return &r87genURLStream{
				MockTextStream: testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeText, Text: `{"value":"hello"}`},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}),
				body: body,
				url:  r87genSecretURL,
			}, nil
		},
	}
	var stepReq, endReq GenerateStepRequest
	result, err := StreamObject(context.Background(), StreamObjectOptions{
		Model:  model,
		Prompt: "hello",
		Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"}),
		OnStepEnd: func(ctx context.Context, e ObjectOnStepFinishEvent) {
			stepReq = e.Request
		},
		OnEnd: func(ctx context.Context, e ObjectOnFinishEvent) {
			endReq = e.Request
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]interface{}{"result": result.Request.Body, "step end": stepReq.Body, "end": endReq.Body} {
		if !reflect.DeepEqual(got, body) {
			t.Errorf("%s request body = %v, want %v", name, got, body)
		}
	}
	for name, v := range map[string]interface{}{"result": result.Request, "step end": stepReq, "end": endReq} {
		raw, _ := json.Marshal(v)
		if r87genSecretPattern.Match(raw) {
			t.Errorf("%s request leaks the URL: %s", name, raw)
		}
	}
}

// TestR87genStreamRequestURLCapability: the RequestURL capability is read
// through provider.TextStream, and a stream without it reports none.
func TestR87genStreamRequestURLCapability(t *testing.T) {
	s := &r87genURLStream{MockTextStream: testutil.NewMockTextStream(nil), url: r87genSecretURL}
	if got := streamRequestURL(s); got != r87genSecretURL {
		t.Errorf("streamRequestURL = %q", got)
	}
	if got := streamRequestURL(testutil.NewMockTextStream(nil)); got != "" {
		t.Errorf("streamRequestURL without the capability = %q", got)
	}
}

// r87genEmptyTextCases are the empty-text-provider-metadata.test.ts cases
// (fd7e8a75d7): metadata, and whether the empty text part is kept in the
// response messages.
var r87genEmptyTextCases = []struct {
	name     string
	metadata json.RawMessage
	retain   bool
}{
	{"undefined metadata", nil, false},
	{"null metadata from a JavaScript provider", json.RawMessage(`null`), false},
	{"an empty metadata object", json.RawMessage(`{}`), true},
	{"opaque generic provider metadata", json.RawMessage(`{"custom":{"opaque":"preserve-exactly/+="}}`), true},
}

func r87genCheckEmptyTextResponse(t *testing.T, api, name string, retain bool, metadata json.RawMessage, step types.StepResult) {
	t.Helper()
	if len(step.ResponseMessages) != 1 || step.ResponseMessages[0].Role != types.RoleAssistant {
		t.Fatalf("%s %s: response messages %+v", api, name, step.ResponseMessages)
	}
	var texts []string
	var kept *types.TextContent
	for _, part := range step.ResponseMessages[0].Content {
		tc, ok := part.(types.TextContent)
		if !ok {
			t.Fatalf("%s %s: unexpected part %T", api, name, part)
		}
		texts = append(texts, tc.Text)
		if tc.Text == "" {
			kept = &tc
		}
	}
	want := []string{"A", "B"}
	if retain {
		want = []string{"A", "", "B"}
	}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("%s %s: response texts %q, want %q", api, name, texts, want)
	}
	if retain {
		got, _ := json.Marshal(kept.ProviderOptions)
		wantOpts := string(metadata)
		if wantOpts == "{}" {
			wantOpts = "null" // Go has no distinct empty providerOptions; it serializes the same (omitted)
		}
		if string(got) != wantOpts {
			t.Errorf("%s %s: kept part providerOptions %s, want %s", api, name, got, wantOpts)
		}
		found := false
		for _, part := range step.Content {
			if tc, ok := part.(types.TextContent); ok && tc.Text == "" && string(tc.ProviderMetadata) == string(metadata) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s: step content lost the empty text part with metadata", api, name)
		}
	}
}

// TestR87genEmptyTextProviderMetadataGenerate ports
// empty-text-provider-metadata.test.ts (generateText).
func TestR87genEmptyTextProviderMetadataGenerate(t *testing.T) {
	for _, c := range r87genEmptyTextCases {
		model := &testutil.MockLanguageModel{
			DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{
					Text: "AB",
					Content: []types.ContentPart{
						types.TextContent{Text: "A"},
						types.TextContent{Text: "", ProviderMetadata: c.metadata},
						types.TextContent{Text: "B"},
					},
					FinishReason: types.FinishReasonStop,
				}, nil
			},
		}
		result, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "Metadata preservation"})
		if err != nil {
			t.Fatal(err)
		}
		r87genCheckEmptyTextResponse(t, "generateText", c.name, c.retain, c.metadata, result.FinalStep)
	}
}

// TestR87genEmptyTextProviderMetadataStream ports
// empty-text-provider-metadata.test.ts (streamText).
func TestR87genEmptyTextProviderMetadataStream(t *testing.T) {
	for _, c := range r87genEmptyTextCases {
		model := &testutil.MockLanguageModel{
			DoStreamFunc: func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeTextStart, ID: "a"},
					{Type: provider.ChunkTypeText, ID: "a", Text: "A"},
					{Type: provider.ChunkTypeTextEnd, ID: "a"},
					{Type: provider.ChunkTypeTextStart, ID: "empty", ProviderMetadata: c.metadata},
					{Type: provider.ChunkTypeText, ID: "empty", Text: "", ProviderMetadata: c.metadata},
					{Type: provider.ChunkTypeTextEnd, ID: "empty"},
					{Type: provider.ChunkTypeTextStart, ID: "b"},
					{Type: provider.ChunkTypeText, ID: "b", Text: "B"},
					{Type: provider.ChunkTypeTextEnd, ID: "b"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			},
		}
		result, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "Metadata preservation"})
		if err != nil {
			t.Fatal(err)
		}
		r87genCheckEmptyTextResponse(t, "streamText", c.name, c.retain, c.metadata, result.FinalStep())
	}
}

// TestR87genToModelOutputErrorRunsRemainingCalls (cr-r87-stream-to-gen 3):
// with ToolCallConcurrency below the call count, a failing ToModelOutput
// does not keep the later calls from executing (TS runs every call, then
// converts); GenerateText still fails with the conversion error.
func TestR87genToModelOutputErrorRunsRemainingCalls(t *testing.T) {
	one := 1
	var mu sync.Mutex
	var executed []string
	execute := func(name string) types.ToolExecutor {
		return func(ctx context.Context, input map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			executed = append(executed, name)
			mu.Unlock()
			return "ok", nil
		}
	}
	convErr := errors.New("toModelOutput failed")
	tools := []types.Tool{
		{Name: "t", Execute: execute("t"), ToModelOutput: func(ctx context.Context, _ types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return nil, convErr
		}},
		{Name: "u", Execute: execute("u")},
	}
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				ToolCalls: []types.ToolCall{
					{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}},
					{ID: "c2", ToolName: "u", Arguments: map[string]interface{}{}},
				},
				FinishReason: types.FinishReasonToolCalls,
			}, nil
		},
	}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "go", Tools: tools, ToolCallConcurrency: &one})
	if !errors.Is(err, convErr) {
		t.Fatalf("err = %v, want the conversion error", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(executed, []string{"t", "u"}) {
		t.Errorf("executed %v, want [t u]", executed)
	}
}
