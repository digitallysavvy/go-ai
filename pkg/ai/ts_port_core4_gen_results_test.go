package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of generate-text.test.ts result.* cases that had no Go test yet.
// Fixtures come from the r87cgen helpers (TS snapshot projection).

func tsp4TwoStepModel(first, second *types.GenerateResult) *tsp4ModelSeq {
	return &tsp4ModelSeq{results: []*types.GenerateResult{first, second}}
}

// tsp4ModelSeq is a helper returning the TS responseCount switch: step 0 then
// step 1, and an error for any further call.
type tsp4ModelSeq struct{ results []*types.GenerateResult }

func (s *tsp4ModelSeq) model(t *testing.T) provider.LanguageModel {
	return r87cgenModel(func(n int, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n >= len(s.results) {
			t.Errorf("Unexpected response count: %d", n+1)
			return nil, context.Canceled
		}
		return s.results[n], nil
	})
}

func tsp4Tool1Empty() types.Tool {
	return types.Tool{Name: "tool1", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		}}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.content > should generate content
func TestTSPortCore4_GenResultContent(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(
				r87cgenText("Hello, world!"),
				types.SourceContent{SourceType: "url", ID: "123", URL: "https://example.com", Title: "Example", ProviderMetadata: json.RawMessage(`{"provider":{"custom":"value"}}`)},
				types.GeneratedFileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}}},
				types.ReasoningContent{Text: "I will open the conversation with witty banter."},
				r87cgenCall("call-1", "tool1", `{ "value": "value" }`),
				r87cgenText("More text"),
			), nil
		}),
		Prompt: "prompt",
		Tools: []types.Tool{r87cgenTool("tool1", func(in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			if !reflect.DeepEqual(in, map[string]interface{}{"value": "value"}) {
				t.Errorf("tool args = %v", in)
			}
			return "result1", nil
		}, "value")},
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "content", r87cgenContentView(t, res.Content), `[`+
		`{"text":"Hello, world!","type":"text"},`+
		`{"id":"123","providerMetadata":{"provider":{"custom":"value"}},"sourceType":"url","title":"Example","type":"source","url":"https://example.com"},`+
		`{"file":{"base64Data":"AQID","mediaType":"image/png"},"type":"file"},`+
		`{"text":"I will open the conversation with witty banter.","type":"reasoning"},`+
		`{"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"},`+
		`{"text":"More text","type":"text"},`+
		`{"dynamic":false,"input":{"value":"value"},"output":"result1","toolCallId":"call-1","toolName":"tool1","type":"tool-result"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.text > should generate text
func TestTSPortCore4_GenResultText(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: r87cgenHello("Hello, world!"), Prompt: "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hello, world!" {
		t.Fatalf("text = %q", res.Text)
	}
}

func tsp4WarningsRun(t *testing.T, opts GenerateTextOptions) (types.Warning, types.Warning) {
	w0 := types.Warning{Type: "other", Message: "step 0 warning"}
	w1 := types.Warning{Type: "other", Message: "step 1 warning"}
	s0 := r87cgenToolCalls(r87cgenCall("call-1", "tool1", "{}"))
	s0.Warnings = []types.Warning{w0}
	s1 := r87cgenResult(r87cgenText("Done."))
	s1.Warnings = []types.Warning{w1}
	opts.Model, opts.Prompt, opts.Tools, opts.StopWhen = tsp4TwoStepModel(s0, s1).model(t), "prompt", []types.Tool{tsp4Tool1Empty()}, []StopCondition{IsStepCount(3)}
	res, err := GenerateText(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Warnings, []types.Warning{w0, w1}) || !reflect.DeepEqual(res.FinalStep.Warnings, []types.Warning{w1}) {
		t.Fatalf("result warnings = %#v, final step warnings = %#v", res.Warnings, res.FinalStep.Warnings)
	}
	return w0, w1
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.warnings > should contain warnings from all steps
func TestTSPortCore4_GenResultWarningsFromAllSteps(t *testing.T) {
	tsp4WarningsRun(t, GenerateTextOptions{})
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.sources > should contain sources from all steps
func TestTSPortCore4_GenResultSourcesFromAllSteps(t *testing.T) {
	src := func(i string) types.SourceContent {
		return types.SourceContent{SourceType: "url", ID: "source-" + i, URL: "https://example.com/" + i, Title: "Source " + i}
	}
	model := tsp4TwoStepModel(r87cgenToolCalls(src("0"), r87cgenCall("call-1", "tool1", "{}")), r87cgenResult(src("1"))).model(t)
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "prompt", Tools: []types.Tool{tsp4Tool1Empty()}, StopWhen: []StopCondition{IsStepCount(3)}})
	if err != nil {
		t.Fatal(err)
	}
	want := func(ids ...string) string {
		out := "["
		for i, id := range ids {
			if i > 0 {
				out += ","
			}
			out += `{"id":"source-` + id + `","sourceType":"url","title":"Source ` + id + `","type":"source","url":"https://example.com/` + id + `"}`
		}
		return out + "]"
	}
	r87cgenCheck(t, "sources", r87cgenRaw(t, res.Sources), want("0", "1"))
	r87cgenCheck(t, "finalStep.sources", r87cgenRaw(t, res.FinalStep.Sources), want("1"))
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.files > should contain files from all steps
func TestTSPortCore4_GenResultFilesFromAllSteps(t *testing.T) {
	file := func(b64 string) types.GeneratedFileContent {
		return types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: b64}}
	}
	model := tsp4TwoStepModel(r87cgenToolCalls(file("c3RlcC0w"), r87cgenCall("call-1", "tool1", "{}")), r87cgenResult(file("c3RlcC0x"))).model(t)
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "prompt", Tools: []types.Tool{tsp4Tool1Empty()}, StopWhen: []StopCondition{IsStepCount(3)}})
	if err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "files", r87cgenFilesView(t, res.Files), `[{"base64Data":"c3RlcC0w","mediaType":"text/plain"},{"base64Data":"c3RlcC0x","mediaType":"text/plain"}]`)
	r87cgenCheck(t, "finalStep.files", r87cgenFilesView(t, res.FinalStep.Files), `[{"base64Data":"c3RlcC0x","mediaType":"text/plain"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.providerMetadata > should contain provider metadata
func TestTSPortCore4_GenResultProviderMetadata(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenResult()
			r.ProviderMetadata = map[string]interface{}{"exampleProvider": map[string]interface{}{"a": float64(10), "b": float64(20)}}
			return r, nil
		}),
		Prompt: "test-input",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"exampleProvider": map[string]interface{}{"a": float64(10), "b": float64(20)}}
	if !reflect.DeepEqual(res.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", res.ProviderMetadata, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.response > should contain response body and headers
func TestTSPortCore4_GenResultResponseBodyAndHeaders(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenResult(r87cgenText("Hello, world!"))
			r.ResponseMetadata = &types.ResponseMetadata{ID: "test-id-from-model", Timestamp: time.UnixMilli(10000).UTC(), ModelID: "test-response-model-id",
				Headers: map[string]string{"custom-response-header": "response-header-value"}}
			r.RawResponse = "test body" // Go idiom: the response body is GenerateResult.RawResponse
			return r, nil
		}),
		Prompt:  "prompt",
		Include: &IncludeOptions{ResponseBody: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantMessages := `[{"content":[{"text":"Hello, world!","type":"text"}],"role":"assistant"}]`
	for name, got := range map[string]types.StepResponse{"steps[0].response": res.Steps[0].Response, "response": res.Response} {
		if got.Body != "test body" || got.ID != "test-id-from-model" || got.ModelID != "test-response-model-id" || !got.Timestamp.Equal(time.UnixMilli(10000)) ||
			!reflect.DeepEqual(got.Headers, map[string]string{"custom-response-header": "response-header-value"}) {
			t.Errorf("%s = %+v", name, got)
		}
		r87cgenCheck(t, name+".messages", r87cgenMessagesView(t, got.Messages), wantMessages)
	}
}
