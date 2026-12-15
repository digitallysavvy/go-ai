package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
