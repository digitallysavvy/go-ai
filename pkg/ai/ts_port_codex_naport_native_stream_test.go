package ai

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/stretchr/testify/require"
)

// TS key: 55af0fff5820
// TS: packages/ai/src/generate-text/stop-condition.test.ts :: stop conditions > isStopConditionMet > should support asynchronous stop conditions
func TestTSPortCodexNaportWaitsForStopConditions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		started := make(chan int, 2)
		releaseFirst := make(chan struct{})
		releaseSecond := make(chan struct{})
		done := make(chan string, 1)
		wait := func(state StopConditionState, release <-chan struct{}) {
			started <- len(state.Steps)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		go func() {
			done <- EvaluateStopConditions([]StopCondition{
				func(state StopConditionState) string {
					wait(state, releaseFirst)
					return ""
				},
				func(state StopConditionState) string {
					wait(state, releaseSecond)
					if len(state.Steps) == 2 {
						return "two steps"
					}
					return ""
				},
			}, StopConditionState{Steps: []types.StepResult{{}, {}}})
		}()
		for _, release := range []chan struct{}{releaseFirst, releaseSecond} {
			select {
			case count := <-started:
				require.Equal(t, 2, count)
			case <-ctx.Done():
				t.Fatal("stop condition never started")
			}
			synctest.Wait()
			select {
			case reason := <-done:
				t.Fatalf("stop evaluation returned %q before the callback completed", reason)
			default:
			}
			close(release)
		}
		select {
		case reason := <-done:
			require.Equal(t, "two steps", reason)
		case <-ctx.Done():
			t.Fatal("stop evaluation did not return")
		}
	})
}

// TS key: a45a56228f80
// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > text output > should not call JSON.stringify for string partial outputs
func TestTSPortCodexNaportStreamTextCumulativeStringPartials(t *testing.T) {
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "1"},
				{Type: provider.ChunkTypeText, ID: "1", Text: "Hello, "},
				{Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
				{Type: provider.ChunkTypeTextEnd, ID: "1"},
				{Type: provider.ChunkTypeFinish, FinishReason: "stop", RawFinishReason: "stop", Usage: r87cstreambUsage()},
			}), nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "prompt", Output: TextOutput()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = result.Close() })
	var got []string
	for partial, err := range result.AllPartialOutputs(ctx) {
		require.NoError(t, err)
		text, ok := partial.(string)
		require.True(t, ok, "partial output type %T", partial)
		got = append(got, text)
	}
	require.Equal(t, []string{"Hello, ", "Hello, world!"}, got)
}

// TS key: d0548a5d6750
// TS: packages/ai/src/prompt/cross-realm-content.node.test.ts :: cross-realm message validation > accepts tagged foreign file data: %s
func TestTSPortCodexNaportAcceptsTaggedNativeFileBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"Uint8Array", []byte{1, 2, 3}},
		{"ZeroedArrayBuffer", make([]byte, 3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const mediaType = "application/octet-stream"
			var mu sync.Mutex
			var prompts [][]types.Message
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					mu.Lock()
					prompts = append(prompts, opts.Prompt.Messages)
					mu.Unlock()
					return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
				},
			}
			_, err := GenerateText(t.Context(), GenerateTextOptions{
				Model: model, Messages: []types.Message{{
					Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
						MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, Data: tc.data},
					}},
				}},
			})
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			require.Len(t, prompts, 1)
			require.Len(t, prompts[0], 1)
			message := prompts[0][0]
			require.Equal(t, types.RoleUser, message.Role)
			require.Len(t, message.Content, 1)
			file, ok := message.Content[0].(types.FileContent)
			require.True(t, ok)
			require.Equal(t, mediaType, file.MediaType)
			require.Equal(t, types.FileDataTypeData, file.FileData.Type)
			require.Equal(t, tc.data, file.FileData.Data)
		})
	}
}
