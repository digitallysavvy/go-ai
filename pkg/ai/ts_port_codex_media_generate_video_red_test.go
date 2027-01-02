//go:build tsportred

package ai

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should abort an in-flight status request when polling times out
func TestTSPortCodexMediaVideoREDStatusTimeoutCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexVideoAsync("op-stalled-status")
		entered := make(chan context.Context, 1)
		model.statusFn = func(ctx context.Context, _ *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			entered <- ctx
			<-ctx.Done()
			return nil, context.Cause(ctx)
		}
		_, err := codexGenerateVideo(t, GenerateVideoOptions{
			Model: model, MaxRetries: new(int), Poll: &VideoPollOptions{IntervalMs: new(int), TimeoutMs: intPtrT(50)},
		})
		if err == nil || err.Error() != "Video generation timed out after 50ms." {
			t.Fatalf("generation error = %v, want polling timeout", err)
		}
		select {
		case statusCtx := <-entered:
			if cause := context.Cause(statusCtx); cause == nil || cause.Error() != "Video generation timed out after 50ms." {
				t.Fatalf("status abort cause = %v, want polling timeout message", cause)
			}
		default:
			t.Fatal("status request did not start")
		}
	})
}
