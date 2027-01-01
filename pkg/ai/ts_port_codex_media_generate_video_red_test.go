//go:build tsportred

package ai

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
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

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should pass headers and abortSignal to doStatus
func TestTSPortCodexMediaVideoREDStatusHeadersAndContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexVideoAsync("op-1")
		var got *provider.VideoModelV3StatusOptions
		var statusCtx context.Context
		model.statusFn = func(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			got, statusCtx = opts, ctx
			return codexVideoCompleted(), nil
		}
		deadline, finish := context.WithTimeout(t.Context(), time.Second)
		defer finish()
		ctx, abort := context.WithCancel(deadline)
		defer abort()
		_, err := GenerateVideo(ctx, GenerateVideoOptions{
			Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)},
			Headers: map[string]string{"x-custom": "value"},
		})
		want := map[string]string{"x-custom": "value", "user-agent": "ai/" + sdkversion.Version}
		if err != nil || got == nil || string(got.Operation) != `"op-1"` || !reflect.DeepEqual(got.Headers, want) {
			t.Fatalf("status options = %#v, want operation op-1 and headers %#v, error = %v", got, want, err)
		}
		if statusCtx == ctx || statusCtx.Err() != nil {
			t.Fatalf("status context = %v, want distinct live context", statusCtx)
		}
		abort()
		if statusCtx.Err() == nil {
			t.Fatal("status context did not follow parent cancellation")
		}
	})
}
