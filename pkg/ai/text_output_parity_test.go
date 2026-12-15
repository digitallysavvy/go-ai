package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestGenerateText_TextOutputParity(t *testing.T) {
	cases := []struct {
		name   string
		output interface{}
	}{
		// The TypeScript title refers to an error, but the assertion expects the text.
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > text output (default) > should throw error when accessing output
		{name: "default"},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > text output > should forward text as output
		{name: "explicit", output: TextOutput()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return r87cgenResult(r87cgenText("Hello, world!")), nil
				}),
				Prompt: "prompt",
				Output: tc.output,
			})
			if err != nil {
				t.Fatal(err)
			}
			if result.Output != "Hello, world!" {
				t.Errorf("output = %#v, want Hello, world!", result.Output)
			}
		})
	}
}

func TestGenerateText_ObjectOutputParity(t *testing.T) {
	cases := []struct {
		name                string
		missingFinishReason bool
	}{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > object output > should parse the output
		{name: "stop"},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > object output > should parse the output when the finish reason is missing
		{name: "missing finish reason", missingFinishReason: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
					response := r87cgenResult(r87cgenText(`{ "value": "test-value" }`))
					if tc.missingFinishReason {
						response.FinishReason, response.RawFinishReason = "", ""
					}
					return response, nil
				}),
				Prompt: "prompt",
				Output: r87cstreambValueOutput(),
			})
			if err != nil {
				t.Fatal(err)
			}
			r87cstreambAssert(t, "output", result.Output, `{"value":"test-value"}`)
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > provider-selected structured output > should concatenate all text parts when no structured output text is supplied
func TestGenerateText_ObjectOutputConcatenatesTextParts(t *testing.T) {
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenResult(r87cgenText(`{"value":`), r87cgenText(`"final"}`)), nil
		}),
		Prompt: "prompt",
		Output: r87cstreambValueOutput(),
	})
	if err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "output", result.Output, `{"value":"final"}`)
	if result.Text != `{"value":"final"}` {
		t.Errorf("text = %q", result.Text)
	}
}

func TestGenerateText_ArrayAndChoiceOutputParity(t *testing.T) {
	cases := []struct {
		name       string
		text       string
		output     interface{}
		wantOutput string
		wantFormat string
	}{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > array output > should generate an array with 3 elements
		{
			name:       "array",
			text:       `{"elements":[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]}`,
			output:     r87cstreambArrayOutput(),
			wantOutput: `[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]`,
			wantFormat: `{"type":"json","schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"elements":{"type":"array","items":{"type":"object","properties":{"content":{"type":"string"}},"required":["content"],"additionalProperties":false}}},"required":["elements"],"additionalProperties":false}}`,
		},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > choice output > should generate a choice value
		{
			name:       "choice",
			text:       `{"result":"sunny"}`,
			output:     r87cstreambWeather(),
			wantOutput: `"sunny"`,
			wantFormat: `{"type":"json","schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"result":{"type":"string","enum":["sunny","rainy","snowy"]}},"required":["result"],"additionalProperties":false}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts *provider.GenerateOptions
			result, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: r87cgenModel(func(_ int, options *provider.GenerateOptions) (*types.GenerateResult, error) {
					opts = options
					return r87cgenResult(r87cgenText(tc.text)), nil
				}),
				Prompt: "prompt",
				Output: tc.output,
			})
			if err != nil {
				t.Fatal(err)
			}
			r87cstreambAssert(t, "output", result.Output, tc.wantOutput)
			r87cstreambAssert(t, "prompt", r87cgenPromptView(t, opts.Prompt), `[{"content":[{"text":"prompt","type":"text"}],"role":"user"}]`)
			r87cstreambAssert(t, "response format", r87cstreambCallOptions(t, opts)["responseFormat"], tc.wantFormat)
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > object output > should expose parse diagnostics when output is truncated
func TestGenerateText_TruncatedObjectOutputDiagnostics(t *testing.T) {
	const truncated = `{"value":"test`
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			result := r87cgenResult(r87cgenText(truncated))
			result.FinishReason, result.RawFinishReason = types.FinishReasonLength, "length"
			result.Warnings = []types.Warning{}
			return result, nil
		}),
		Prompt: "prompt",
		Output: r87cstreambValueOutput(),
	})
	var parseFailure *NoObjectGeneratedError
	if !errors.As(err, &parseFailure) {
		t.Fatalf("error = %v, want NoObjectGeneratedError", err)
	}
	if parseFailure.Message != "No object generated: could not parse the response." ||
		parseFailure.Text != truncated || parseFailure.FinishReason != types.FinishReasonLength ||
		parseFailure.Usage == nil || parseFailure.Usage.OutputTokens == nil || *parseFailure.Usage.OutputTokens != 10 {
		t.Errorf("parse diagnostics = %#v", parseFailure)
	}
	if !providererrors.IsJSONParseError(parseFailure.Cause) {
		t.Errorf("cause = %T %v, want JSONParseError", parseFailure.Cause, parseFailure.Cause)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > provider-selected structured output > should reject invalid selected text %j without falling back to valid content
func TestGenerateText_InvalidProviderSelectedOutputDiagnostics(t *testing.T) {
	for _, selected := range []string{"", `{"value":`} {
		_, err := GenerateText(context.Background(), GenerateTextOptions{
			Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
				result := r87cgenResult(r87cgenText(`{"value":"draft"}`))
				result.StructuredOutputText = &selected
				result.Warnings = []types.Warning{}
				return result, nil
			}),
			Prompt: "prompt",
			Output: r87cstreambValueOutput(),
		})
		var parseFailure *NoObjectGeneratedError
		if !errors.As(err, &parseFailure) {
			t.Fatalf("selected %q: error = %v, want NoObjectGeneratedError", selected, err)
		}
		if parseFailure.Text != selected || !providererrors.IsJSONParseError(parseFailure.Cause) {
			t.Errorf("selected %q: diagnostics = %#v, cause = %T", selected, parseFailure, parseFailure.Cause)
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.output > provider-selected structured output > should parse the selected text while preserving content, messages, and callbacks
func TestGenerateText_ProviderSelectedOutputCallbacks(t *testing.T) {
	source := types.SourceContent{SourceType: "url", ID: "source-1", URL: "https://example.com", Title: "Example"}
	draftMetadata := json.RawMessage(`{"testProvider":{"itemId":"draft","phase":"commentary","annotations":[{"type":"url_citation","url":"https://example.com","title":"Example"}]}}`)
	finalMetadata := json.RawMessage(`{"testProvider":{"itemId":"final","phase":"final_answer"}}`)
	start, end := 0, 17
	content := []types.ContentPart{
		types.ReasoningContent{Text: "Thinking."},
		types.TextContent{
			Text:             `{"value":"draft"}`,
			Citations:        []types.Citation{{Source: source, StartIndex: &start, EndIndex: &end}},
			ProviderMetadata: draftMetadata,
		},
		source,
		types.TextContent{Text: `{"value":`, ProviderMetadata: finalMetadata},
		types.TextContent{Text: `"final"}`, ProviderMetadata: finalMetadata},
	}
	selected := `{"value":"final"}`
	var mu sync.Mutex
	var modelEnds [][]types.ContentPart
	var stepEnds []types.StepResult
	var ends []OnFinishEvent
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			response := r87cgenResult(content...)
			response.StructuredOutputText = &selected
			response.Warnings = []types.Warning{}
			return response, nil
		}),
		Prompt: "prompt",
		Output: r87cstreambValueOutput(),
		OnLanguageModelCallEnd: func(_ context.Context, event LanguageModelCallEndEvent) {
			mu.Lock()
			defer mu.Unlock()
			modelEnds = append(modelEnds, event.Content)
		},
		OnStepEnd: func(_ context.Context, step types.StepResult, _ interface{}) {
			mu.Lock()
			defer mu.Unlock()
			stepEnds = append(stepEnds, step)
		},
		OnEndEvent: func(_ context.Context, event OnFinishEvent) {
			mu.Lock()
			defer mu.Unlock()
			ends = append(ends, event)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const wantText = `{"value":"draft"}{"value":"final"}`
	wantMessages := []interface{}{r71genObj{"role": "assistant", "content": []interface{}{
		r71genObj{"type": "reasoning", "text": "Thinking."},
		r71genObj{"type": "text", "text": `{"value":"draft"}`, "providerOptions": draftMetadata},
		r71genObj{"type": "text", "text": `{"value":`, "providerOptions": finalMetadata},
		r71genObj{"type": "text", "text": `"final"}`, "providerOptions": finalMetadata},
	}}}
	r87cstreambAssert(t, "output", result.Output, selected)
	if result.Text != wantText || !reflect.DeepEqual(result.Content, content) || !reflect.DeepEqual(result.FinalStep.Content, content) {
		t.Errorf("text = %q, content = %#v, final step content = %#v", result.Text, result.Content, result.FinalStep.Content)
	}
	if !reflect.DeepEqual(result.Sources, []types.SourceContent{source}) {
		t.Errorf("sources = %#v", result.Sources)
	}
	if result.Usage.TotalTokens == nil || *result.Usage.TotalTokens != 13 {
		t.Errorf("usage = %+v, want 13 total tokens", result.Usage)
	}
	r87cstreambAssert(t, "response messages", result.Response.Messages, r71streamJSON(t, wantMessages))
	r87cstreambAssert(t, "result response messages", result.ResponseMessages, r71streamJSON(t, wantMessages))

	mu.Lock()
	defer mu.Unlock()
	if len(modelEnds) != 1 || len(stepEnds) != 1 || len(ends) != 1 {
		t.Fatalf("model call ends = %d, step ends = %d, ends = %d", len(modelEnds), len(stepEnds), len(ends))
	}
	if !reflect.DeepEqual(modelEnds[0], content) {
		t.Errorf("model call end content = %#v", modelEnds[0])
	}
	if stepEnds[0].Text != wantText || !reflect.DeepEqual(stepEnds[0].Content, content) {
		t.Errorf("step end text = %q, content = %#v", stepEnds[0].Text, stepEnds[0].Content)
	}
	r87cstreambAssert(t, "step end response messages", stepEnds[0].Response.Messages, r71streamJSON(t, wantMessages))
	if ends[0].Text != wantText || !reflect.DeepEqual(ends[0].Content, content) {
		t.Errorf("end text = %q, content = %#v", ends[0].Text, ends[0].Content)
	}
	r87cstreambAssert(t, "end response messages", ends[0].ResponseMessages, r71streamJSON(t, wantMessages))
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should send valid partial text fragments
func TestStreamText_ObjectOutputTextFragments(t *testing.T) {
	ctx := context.Background()
	result, err := StreamText(ctx, StreamTextOptions{
		Model:  r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)),
		Prompt: "prompt",
		Output: r87cstreambValueOutput(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for chunk, err := range result.AllChunks(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		if chunk.Type == provider.ChunkTypeText {
			got = append(got, chunk.Text)
		}
	}
	want := []string{`{ `, `"value": "Hello, `, `world`, `!"`, ` }`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("text fragments = %q, want %q", got, want)
	}
}

func TestStreamText_ArrayElementsWithConfiguredOutput(t *testing.T) {
	cases := []struct {
		name   string
		deltas []string
		want   string
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 3 elements > should stream individual elements in elementStream
		{name: "three elements", deltas: r87cstreambArray3, want: `[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 2 elements streamed in 1 chunk > should stream individual elements in elementStream
		{name: "two elements in one chunk", deltas: r87cstreambArray2, want: `[{"content":"element 1"},{"content":"element 2"}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			output := r87cstreambArrayOutput()
			result, err := StreamText(ctx, StreamTextOptions{
				Model:  r71streamModel(nil, r87cstreambObjectStep(tc.deltas...)),
				Prompt: "prompt",
				Output: output,
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []map[string]interface{}
			for element, err := range AllElementsWithOutput(ctx, result, output) {
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, element.Element)
			}
			r87cstreambAssert(t, "element stream", got, tc.want)
		})
	}
}
