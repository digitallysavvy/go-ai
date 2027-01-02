package ai

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/stretchr/testify/require"
)

type naportGeneratedObjectTransform struct {
	Content int `json:"content"`
}

func (out *naportGeneratedObjectTransform) UnmarshalJSON(data []byte) error {
	var wire struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	out.Content = len(wire.Content)
	return nil
}

// TS key: 8732e64a52ff
// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > zod schema > should generate object when using zod transform
func TestTSPortCodexNaportGeneratedObjectUsesTypedTransform(t *testing.T) {
	var call *provider.GenerateOptions
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			call = opts
			in, out := int64(10), int64(20)
			return &types.GenerateResult{
				Text: `{ "content": "Hello, world!" }`, FinishReason: "stop", RawFinishReason: "stop",
				Usage: types.Usage{
					InputTokens: &in, OutputTokens: &out,
					InputDetails:  &types.InputTokenDetails{NoCacheTokens: &in},
					OutputDetails: &types.OutputTokenDetails{TextTokens: &out},
				},
				ResponseMetadata: &types.ResponseMetadata{ID: "id-1", Timestamp: time.UnixMilli(123), ModelID: "m-1"},
				Warnings:         []types.Warning{},
			}, nil
		},
	}
	inputSchema := schema.NewSimpleJSONSchema(map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type":    "object", "additionalProperties": false, "required": []string{"content"},
		"properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}},
	})
	var got naportGeneratedObjectTransform
	err := GenerateObjectInto(t.Context(), GenerateObjectOptions{Model: model, Prompt: "prompt", Schema: inputSchema}, &got)
	require.NoError(t, err)
	require.Equal(t, naportGeneratedObjectTransform{Content: 13}, got)
	require.NotNil(t, call)
	prompt, err := json.Marshal(call.Prompt.Messages)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","content":[{"type":"text","text":"prompt"}]}]`, string(prompt))
	require.NotNil(t, call.ResponseFormat)
	require.Equal(t, "json", call.ResponseFormat.Type)
	require.Empty(t, call.ResponseFormat.Name)
	require.Empty(t, call.ResponseFormat.Description)
	sentSchema, err := json.Marshal(call.ResponseFormat.Schema)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"$schema":"http://json-schema.org/draft-07/schema#",
		"type":"object","additionalProperties":false,
		"properties":{"content":{"type":"string"}},"required":["content"]
	}`, string(sentSchema))
}
