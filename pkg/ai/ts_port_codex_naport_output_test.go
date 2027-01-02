package ai

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/stretchr/testify/require"
)

type naportArrayTransform struct {
	Content string
	Extra   bool
}

func (v *naportArrayTransform) UnmarshalJSON(data []byte) error {
	var input struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	v.Content = input.Content
	v.Extra = true
	return nil
}

// TS key: 28a124d2e26a
// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should return schema-validated values (with transforms applied)
func TestTSPortCodexNaportArrayOutputTransformsValidatedElement(t *testing.T) {
	element := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"content": map[string]interface{}{"type": "string"},
		},
		"required":             []string{"content"},
		"additionalProperties": false,
	})
	output := ArrayOutput[naportArrayTransform](ArrayOutputOptions[naportArrayTransform]{ElementSchema: element})
	got, err := output.ParseCompleteOutput(t.Context(), ParseCompleteOutputOptions{Text: `{ "elements": [{ "content": "hello" }] }`})
	require.NoError(t, err)
	require.Equal(t, []naportArrayTransform{{Content: "hello", Extra: true}}, got)
}

func naportRecoveredTextStep() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "recovered-text"},
		{Type: provider.ChunkTypeText, ID: "recovered-text", Text: "recovered"},
		{Type: provider.ChunkTypeTextEnd, ID: "recovered-text"},
		{Type: provider.ChunkTypeFinish, FinishReason: "stop", RawFinishReason: "stop", Usage: r87cstreambUsage()},
	}
}

// TS key: cbfe69be18b4
// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > errors > should recover when the first recovered provider part is frozen
func TestTSPortCodexNaportStreamRetryKeepsRecoveredProviderPart(t *testing.T) {
	var calls atomic.Int32
	recovered := naportRecoveredTextStep()
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			if calls.Add(1) == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeError, Err: errors.New("provider error")}}), nil
			}
			return testutil.NewMockTextStream(recovered), nil
		},
	}
	retries := 1
	res, err := StreamText(t.Context(), StreamTextOptions{
		Model: model, Prompt: "test-input", StreamRetries: &retries,
		OnError: func(context.Context, error) {},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Close() })
	require.NoError(t, res.ConsumeStream())
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, "recovered", res.Text())
	require.Equal(t, types.FinishReasonStop, res.FinishReason())
	require.Equal(t, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "recovered-text"}, recovered[0])
}
