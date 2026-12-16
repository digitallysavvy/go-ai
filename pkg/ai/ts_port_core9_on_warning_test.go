package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// on-warning.test.ts. TS createModel serves doGenerate and doStream from the
// same response list; the Go model does the same. Go idiom: the TS global
// logger (AI_SDK_LOG_WARNINGS stub) is SetLogWarnings; vi.fn mocks are slices;
// a callback that throws is a callback that panics.

type owResponse struct {
	text     string
	toolCall bool
	warnings []types.Warning
}

func owModel(responses []owResponse) *testutil.MockLanguageModel {
	var mu sync.Mutex
	call := 0
	next := func() owResponse {
		mu.Lock()
		defer mu.Unlock()
		r := responses[call]
		call++
		return r
	}
	tc := types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Paris"}, RawArguments: `{ "city": "Paris" }`}
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := next()
			if r.toolCall {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{tc}, FinishReason: types.FinishReasonToolCalls, Warnings: r.warnings}, nil
			}
			return &types.GenerateResult{Text: r.text, FinishReason: types.FinishReasonStop, Warnings: r.warnings}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			r := next()
			chunks := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: r.warnings}}
			if r.toolCall {
				chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc}, tstoFinish(types.FinishReasonToolCalls))
			} else {
				chunks = append(chunks, tstoTextAll("1", r.text)...)
			}
			return testutil.NewMockTextStream(chunks), nil
		}}
}

func owWeather() []types.Tool {
	return []types.Tool{{Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		}}}
}

func owImageMessages() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "What is in this image?"},
		types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png"}}}}
}

var owImageWarning = types.Warning{Type: "deprecated", Setting: `"image" content part`,
	Message: `The "image" content part type is deprecated. Use a "file" part with mediaType: 'image' (or a more specific image/* subtype) instead.`}

type owOut struct {
	stepWarnings      [][]types.Warning
	resultWarnings    []types.Warning
	startStepWarnings [][]types.Warning
}

func owRun(t *testing.T, method string, responses []owResponse, tools []types.Tool, messages []types.Message, onWarning LogWarningsFunction) owOut {
	t.Helper()
	prompt := ""
	if messages == nil {
		prompt = "What is the weather in Paris?"
	}
	if method == "generate" {
		r, err := GenerateText(context.Background(), GenerateTextOptions{Model: owModel(responses), Tools: tools, StopWhen: []StopCondition{IsStepCount(5)},
			OnWarning: onWarning, Prompt: prompt, Messages: messages})
		if err != nil {
			t.Fatal(err)
		}
		var out owOut
		for _, s := range r.Steps {
			out.stepWarnings = append(out.stepWarnings, s.Warnings)
		}
		out.resultWarnings = r.Warnings
		return out
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: owModel(responses), Tools: tools, StopWhen: []StopCondition{IsStepCount(5)},
		OnWarning: onWarning, Prompt: prompt, Messages: messages})
	if err != nil {
		t.Fatal(err)
	}
	var out owOut
	_, chunks := r58FullStreamParts(t, r)
	for _, c := range chunks {
		if c.Type == provider.ChunkTypeStartStep {
			out.startStepWarnings = append(out.startStepWarnings, c.Warnings)
		}
	}
	for _, s := range r.Steps() {
		out.stepWarnings = append(out.stepWarnings, s.Warnings)
	}
	out.resultWarnings = r.Warnings()
	return out
}

// owGlobal installs a recording global logger for the test.
func owGlobal(t *testing.T) *[]LogWarningsOptions {
	t.Helper()
	var got []LogWarningsOptions
	var mu sync.Mutex
	SetLogWarnings(func(o LogWarningsOptions) { mu.Lock(); got = append(got, o); mu.Unlock() })
	t.Cleanup(func() { SetLogWarnings(nil) })
	return &got
}

var owProviderNote = types.Warning{Type: "other", Message: "Provider note"}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > sends provider warnings to onWarning instead of the global logger
func TestTSPortCore9_OnWarningInsteadOfGlobalLogger(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			global := owGlobal(t)
			var got []LogWarningsOptions
			owRun(t, method, []owResponse{{text: "It is sunny.", warnings: []types.Warning{owProviderNote}}}, nil, nil,
				func(o LogWarningsOptions) { got = append(got, o) })
			want := []LogWarningsOptions{{Warnings: []types.Warning{owProviderNote}, Provider: "mock-provider", Model: "mock-model-id"}}
			if !reflect.DeepEqual(got, want) || len(*global) != 0 {
				t.Fatalf("onWarning = %+v, global = %+v", got, *global)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > reports a prompt conversion deprecation in the warnings of each step
func TestTSPortCore9_OnWarningPromptDeprecationInEachStep(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			global := owGlobal(t)
			var got []LogWarningsOptions
			out := owRun(t, method, []owResponse{{toolCall: true}, {text: "A red square."}}, owWeather(), owImageMessages(),
				func(o LogWarningsOptions) { got = append(got, o) })
			one := []types.Warning{owImageWarning}
			if !reflect.DeepEqual(out.stepWarnings, [][]types.Warning{one, one}) {
				t.Fatalf("step warnings = %+v", out.stepWarnings)
			}
			if !reflect.DeepEqual(out.resultWarnings, []types.Warning{owImageWarning, owImageWarning}) {
				t.Fatalf("result warnings = %+v", out.resultWarnings)
			}
			if method == "stream" && !reflect.DeepEqual(out.startStepWarnings, [][]types.Warning{one, one}) {
				t.Fatalf("start-step warnings = %+v", out.startStepWarnings)
			}
			if !reflect.DeepEqual(got, []LogWarningsOptions{{Warnings: one}, {Warnings: one}}) || len(*global) != 0 {
				t.Fatalf("onWarning = %+v, global = %+v", got, *global)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > does not call onWarning for steps without warnings
func TestTSPortCore9_OnWarningNotCalledWithoutWarnings(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			calls := 0
			owRun(t, method, []owResponse{{toolCall: true}, {text: "It is sunny."}}, owWeather(), nil, func(LogWarningsOptions) { calls++ })
			if calls != 0 {
				t.Fatalf("onWarning calls = %d", calls)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > does not fail the call when onWarning throws
func TestTSPortCore9_OnWarningPanicDoesNotFailTheCall(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			calls := 0
			out := owRun(t, method, []owResponse{{text: "A red square.", warnings: []types.Warning{owProviderNote}}}, nil, owImageMessages(),
				func(LogWarningsOptions) { calls++; panic("onWarning failed") })
			if !reflect.DeepEqual(out.stepWarnings, [][]types.Warning{{owImageWarning, owProviderNote}}) || calls != 2 {
				t.Fatalf("step warnings = %+v, calls = %d", out.stepWarnings, calls)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > logs a prompt conversion deprecation without the provider scope
func TestTSPortCore9_PromptDeprecationLoggedWithoutProviderScope(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			global := owGlobal(t)
			owRun(t, method, []owResponse{{text: "A red square.", warnings: []types.Warning{owProviderNote}}}, nil, owImageMessages(), nil)
			want := []LogWarningsOptions{{Warnings: []types.Warning{owImageWarning}},
				{Warnings: []types.Warning{owProviderNote}, Provider: "mock-provider", Model: "mock-model-id"}}
			if !reflect.DeepEqual(*global, want) {
				t.Fatalf("global logger calls = %+v", *global)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning (%s) > keeps the file URLs of prompt warnings out of telemetry without recorded inputs
func TestTSPortCore9_PromptWarningFileURLsStayOutOfTelemetry(t *testing.T) {
	const signature = "secret-signature"
	var out types.ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"file-url","url":"https://files.example.com/report?signature=`+signature+`"}]}`), &out); err != nil {
		t.Fatal(err)
	}
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Read the report."}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "report", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-1", ToolName: "report", Output: &out}}},
	}
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			SetLogWarnings(func(LogWarningsOptions) {})
			t.Cleanup(func() { SetLogWarnings(nil) })
			// TS: the model supports every URL; here the download hook leaves
			// each URL as it is.
			keepURLs := func(_ context.Context, r []DownloadRequest) ([]*DownloadResult, error) {
				return make([]*DownloadResult, len(r)), nil
			}
			rec := &rtdRecorder{}
			off := false
			opts := &telemetry.Options{RecordInputs: &off, RecordOutputs: &off, Integrations: []telemetry.TelemetryIntegration{rec}}
			if method == "generate" {
				if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: owModel([]owResponse{{text: "Done."}}), Messages: messages, Telemetry: opts, ExperimentalDownload: keepURLs}); err != nil {
					t.Fatal(err)
				}
			} else {
				r, err := StreamText(context.Background(), StreamTextOptions{Model: owModel([]owResponse{{text: "Done."}}), Messages: messages, Telemetry: opts, ExperimentalDownload: keepURLs})
				if err != nil {
					t.Fatal(err)
				}
				_ = r.ConsumeStream()
			}
			if len(rec.stepEnds) != 1 {
				t.Fatalf("step end events = %d", len(rec.stepEnds))
			}
			e := rec.stepEnds[0]
			if len(e.Warnings) != 1 || e.Warnings[0].Setting != `"tool-result" content of type "file-url"` {
				t.Fatalf("step end warnings = %+v", e.Warnings)
			}
			e.Settings = nil
			b, err := json.Marshal(e) //nolint:staticcheck // SA1026: Settings (whose EnrichSpan func cannot be encoded) is nil here, so it is never encoded
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), signature) {
				t.Fatalf("telemetry event carries the file URL signature: %s", b)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning > calls onStepStart of streamText when onWarning throws
func TestTSPortCore9_StreamOnStepStartRunsWhenOnWarningPanics(t *testing.T) {
	starts := 0
	r, err := StreamText(context.Background(), StreamTextOptions{Model: owModel([]owResponse{{text: "A red square."}}), Messages: owImageMessages(),
		OnWarning:   func(LogWarningsOptions) { panic("onWarning failed") },
		OnStepStart: func(context.Context, OnStepStartEvent) { starts++ }})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	if starts != 1 {
		t.Fatalf("OnStepStart calls = %d", starts)
	}
}

// TS: packages/ai/src/generate-text/on-warning.test.ts :: onWarning > receives a prompt conversion deprecation once when streamText retries the model call
func TestTSPortCore9_StreamRetryReportsPromptDeprecationOnce(t *testing.T) {
	base := owModel([]owResponse{{text: "A red square."}})
	calls := 0
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoStreamFunc: func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			calls++
			if calls == 1 {
				return nil, &providererrors.ProviderError{Message: "Service Unavailable", StatusCode: 503, ResponseHeaders: map[string]string{"retry-after-ms": "1"}}
			}
			return base.DoStream(ctx, o)
		}}
	var got []LogWarningsOptions
	r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Messages: owImageMessages(),
		OnWarning: func(o LogWarningsOptions) { got = append(got, o) }})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	if calls != 2 || !reflect.DeepEqual(got, []LogWarningsOptions{{Warnings: []types.Warning{owImageWarning}}}) {
		t.Fatalf("doStream calls = %d, onWarning = %+v", calls, got)
	}
}
