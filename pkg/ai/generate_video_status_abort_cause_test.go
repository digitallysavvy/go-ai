package ai

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should abort an in-flight status request when polling times out
func TestGenerateVideoPollTimeoutAbortsStatusWithTimeoutCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		statusCtxCh := make(chan context.Context, 1)
		model := &mockAsyncVideoModel{
			startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
				return &provider.VideoModelV3OperationStartResult{Operation: json.RawMessage(`"op-stalled-status"`), Response: defaultVideoResponseInfo()}, nil
			},
			statusFn: func(ctx context.Context, _ *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
				statusCtxCh <- ctx
				<-ctx.Done()
				return nil, context.Cause(ctx)
			},
		}
		interval, timeout, zero := 0, 50, 0
		_, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: "a cat walking on a beach"}, MaxRetries: &zero,
			Poll: &VideoPollOptions{IntervalMs: &interval, TimeoutMs: &timeout}})
		if err == nil || err.Error() != "Video generation timed out after 50ms." {
			t.Fatalf("err = %v, want the polling timeout", err)
		}
		statusCtx := <-statusCtxCh
		if statusCtx.Err() == nil {
			t.Fatal("the status request was not aborted")
		}
		if cause := context.Cause(statusCtx); cause == nil || cause.Error() != "Video generation timed out after 50ms." {
			t.Fatalf("status abort cause = %v, want the timeout error", cause)
		}
	})
}
