package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func codexVideoCompleted() *provider.VideoModelV3OperationStatusResult {
	return &provider.VideoModelV3OperationStatusResult{
		Status: "completed", Videos: []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"}},
		Response: codexStartVideoResponse().Response, Warnings: []types.Warning{},
	}
}

func codexVideoAsync(operation string) *mockAsyncVideoModel {
	return &mockAsyncVideoModel{
		startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			r := codexStartVideoResponse()
			r.Operation = json.RawMessage(fmt.Sprintf("%q", operation))
			return r, nil
		},
		statusFn: func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			return codexVideoCompleted(), nil
		},
	}
}

func codexGenerateVideo(t *testing.T, opts GenerateVideoOptions) (*GenerateVideoResult, error) {
	t.Helper()
	tsPC15StubDNS(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	opts.Prompt = VideoPrompt{Text: codexStartVideoPrompt}
	return GenerateVideo(ctx, opts)
}

func TestTSPortCodexMediaGenerateVideoBatch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method bool
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > when several calls are required > should generate videos
		{"Limit", false},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > when several calls are required > should generate with maxVideosPerCall = %s
		{"LimitMethod", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var counts []int
			generate := func(_ context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				mu.Lock()
				counts = append(counts, opts.N)
				mu.Unlock()
				videos := codexVideoCompleted().Videos
				switch opts.N {
				case 1:
					videos = []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoWebM, MediaType: "video/webm"}}
				case 2:
					videos = append(videos, videos[0])
				default:
					return nil, fmt.Errorf("unexpected batch size %d", opts.N)
				}
				return &provider.VideoModelV3Response{
					Videos: videos, Warnings: []types.Warning{}, Response: codexStartVideoResponse().Response,
					ProviderMetadata: map[string]interface{}{"testProvider": map[string]interface{}{"videos": make([]interface{}, len(videos))}},
				}, nil
			}
			model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{maxPerCall: intPtrT(2), generateFn: generate}}
			limitCalls := 0
			if tc.method {
				model.max = func() *int { limitCalls++; return intPtrT(2) }
			}
			tsPC15StubDNS(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// The TS API accepts the original malformed WebM base64 until its
			// bytes are read. The eager Go GenerateVideo rejects it up front.
			result, err := GenerateVideoWithMetadata(ctx, GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, N: 3})
			if err != nil || len(counts) != 2 || counts[0]+counts[1] != 3 || len(result.Videos) != 3 {
				t.Fatalf("batch sizes = %v, result = %#v, error = %v, want batches of 2 and 1 and three videos", counts, result, err)
			}
			var encodings []string
			for _, video := range result.Videos {
				encodings = append(encodings, video.OriginalBase64())
			}
			if want := []string{parityVideoMP4, parityVideoMP4, parityVideoWebM}; !reflect.DeepEqual(encodings, want) {
				t.Fatalf("ordered result = %q, want %q", encodings, want)
			}
			if tc.method && limitCalls != 1 {
				t.Fatalf("limit method calls = %d, want 1", limitCalls)
			}
		})
	}
}

type codexStartOnlyVideoModel struct{ *mockAsyncVideoModel }

func (codexStartOnlyVideoModel) VideoStartStatusPollDefaults(map[string]interface{}) (int, int) {
	return 0, 0
}

type codexPollingVideoModel struct{ delegate *mockAsyncVideoModel }

func (m codexPollingVideoModel) SpecificationVersion() string {
	return m.delegate.SpecificationVersion()
}
func (m codexPollingVideoModel) Provider() string       { return m.delegate.Provider() }
func (m codexPollingVideoModel) ModelID() string        { return m.delegate.ModelID() }
func (m codexPollingVideoModel) MaxVideosPerCall() *int { return m.delegate.MaxVideosPerCall() }
func (m codexPollingVideoModel) DoGenerate(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	return m.delegate.DoGenerate(ctx, opts)
}
func (m codexPollingVideoModel) DoStart(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	return m.delegate.DoStart(ctx, opts)
}
func (m codexPollingVideoModel) DoStatus(ctx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	return m.delegate.DoStatus(ctx, opts)
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use doStart/doStatus when poll is provided and model supports it
func TestTSPortCodexMediaVideoPollFlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startOptions *provider.VideoModelV3StartOptions
		calls := 0
		model := codexVideoAsync("unused")
		model.startFn = func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			startOptions = opts
			return codexStartVideoResponse(), nil
		}
		model.statusFn = func(_ context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			calls++
			if string(opts.Operation) != `{"taskId":"task-123"}` {
				return nil, fmt.Errorf("unexpected operation %s", opts.Operation)
			}
			if calls < 3 {
				return &provider.VideoModelV3OperationStatusResult{Status: "pending", Response: codexVideoCompleted().Response}, nil
			}
			return codexVideoCompleted(), nil
		}
		r, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)}})
		if err != nil || startOptions == nil || startOptions.Prompt != codexStartVideoPrompt || calls != 3 || len(r.Videos) != 1 {
			t.Fatalf("result = %#v, start options = %#v, status calls = %d, error = %v", r, startOptions, calls, err)
		}
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should pass headers and abortSignal to doStatus
func TestTSPortCodexMediaVideoStatusHeaders(t *testing.T) {
	tsPC15StubDNS(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		model := codexVideoAsync("op-1")
		var got *provider.VideoModelV3StatusOptions
		var distinctLiveContext bool
		model.statusFn = func(statusCtx context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			got = opts
			distinctLiveContext = statusCtx != ctx && statusCtx.Err() == nil
			return codexVideoCompleted(), nil
		}
		_, err := GenerateVideo(ctx, GenerateVideoOptions{
			Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)},
			Headers: map[string]string{"x-custom": "value"},
		})
		want := map[string]string{"x-custom": "value", "user-agent": "ai/" + sdkversion.Version}
		if err != nil || got == nil || string(got.Operation) != `"op-1"` || !reflect.DeepEqual(got.Headers, want) {
			t.Fatalf("status options = %#v, want operation op-1 and headers %#v, error = %v", got, want, err)
		}
		if !distinctLiveContext {
			t.Fatal("status request did not receive a distinct live context")
		}
	})
}

// The TS status signal stays live after success. The Go context ends with
// the status request and still follows caller cancellation while in flight.
func TestTSPortCodexMediaVideoStatusContextLifecycle(t *testing.T) {
	tsPC15StubDNS(t)
	t.Run("StatusReturned", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			model := codexVideoAsync("op-1")
			var statusCtx context.Context
			model.statusFn = func(ctx context.Context, _ *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
				statusCtx = ctx
				return codexVideoCompleted(), nil
			}
			_, err := GenerateVideo(ctx, GenerateVideoOptions{
				Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)},
			})
			if err != nil || statusCtx == nil || !errors.Is(statusCtx.Err(), context.Canceled) || ctx.Err() != nil {
				t.Fatalf("generation error = %v, status context = %v, caller error = %v, want only the status context cancelled", err, statusCtx, ctx.Err())
			}
		})
	})
	t.Run("CallerCancelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			deadline, finish := context.WithTimeout(t.Context(), time.Second)
			defer finish()
			ctx, abort := context.WithCancelCause(deadline)
			defer abort(nil)
			cause := errors.New("caller aborted")
			model := codexVideoAsync("op-1")
			entered := make(chan context.Context, 1)
			model.statusFn = func(ctx context.Context, _ *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
				entered <- ctx
				<-ctx.Done()
				return nil, context.Cause(ctx)
			}
			done := make(chan error, 1)
			go func() {
				_, err := GenerateVideo(ctx, GenerateVideoOptions{
					Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)},
				})
				done <- err
			}()
			select {
			case statusCtx := <-entered:
				abort(cause)
				select {
				case err := <-done:
					if !errors.Is(err, cause) || !errors.Is(context.Cause(statusCtx), cause) {
						t.Fatalf("generation error = %v, status cause = %v, want %v", err, context.Cause(statusCtx), cause)
					}
				case <-deadline.Done():
					t.Fatal("generation did not stop after cancellation")
				}
			case <-deadline.Done():
				t.Fatal("status request did not start")
			}
		})
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use doStart/doStatus when model only has doStart/doStatus (no doGenerate)
func TestTSPortCodexMediaVideoAsyncOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		generated := false
		model := codexStartOnlyVideoModel{codexVideoAsync("op-1")}
		model.generateFn = func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
			generated = true
			return nil, errors.New("unexpected DoGenerate")
		}
		r, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)}})
		if err != nil || generated || len(r.Videos) != 1 {
			t.Fatalf("result = %#v, DoGenerate called = %v, error = %v", r, generated, err)
		}
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should retry doStatus without restarting the operation
func TestTSPortCodexMediaVideoStatusRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts, statuses := 0, 0
		model := codexVideoAsync("op-1")
		start := model.startFn
		model.startFn = func(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			starts++
			return start(ctx, opts)
		}
		model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			statuses++
			if statuses == 1 {
				return nil, &providererrors.ProviderError{Message: "temporary status failure", StatusCode: 500, ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
			}
			return codexVideoCompleted(), nil
		}
		r, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, MaxRetries: intPtrT(1), Poll: &VideoPollOptions{IntervalMs: new(int)}})
		if err != nil || starts != 1 || statuses != 2 || len(r.Videos) != 1 {
			t.Fatalf("result = %#v, starts = %d, status calls = %d, error = %v", r, starts, statuses, err)
		}
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should fall back to doGenerate when poll is provided but model lacks doStart/doStatus
func TestTSPortCodexMediaVideoPollFallback(t *testing.T) {
	model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
		done := codexVideoCompleted()
		return &provider.VideoModelV3Response{Videos: done.Videos, Response: done.Response, Warnings: done.Warnings,
			ProviderMetadata: map[string]interface{}{"testProvider": map[string]interface{}{"videos": []interface{}{nil}}}}, nil
	}}
	r, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)}})
	if err != nil || len(r.Videos) != 1 {
		t.Fatalf("result = %#v, want single video, error = %v", r, err)
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use custom intervalMs for polling
func TestTSPortCodexMediaVideoPollInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexVideoAsync("op-1")
		var timestamps []time.Time
		model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			timestamps = append(timestamps, time.Now())
			if len(timestamps) == 1 {
				return &provider.VideoModelV3OperationStatusResult{Status: "pending", Response: codexVideoCompleted().Response}, nil
			}
			return codexVideoCompleted(), nil
		}
		_, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: intPtrT(50)}})
		if err != nil || len(timestamps) != 2 || timestamps[1].Sub(timestamps[0]) != 50*time.Millisecond {
			t.Fatalf("status timestamps = %v, want two calls 50ms apart, error = %v", timestamps, err)
		}
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use a custom delay for polling
func TestTSPortCodexMediaVideoPollCustomDelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tsPC15StubDNS(t)
	var duration time.Duration
	var signal context.Context
	_, err := GenerateVideo(ctx, GenerateVideoOptions{
		Model: codexVideoAsync("op-custom-delay"), Prompt: VideoPrompt{Text: codexStartVideoPrompt},
		Poll: &VideoPollOptions{Delay: func(ctx context.Context, d time.Duration) error {
			duration, signal = d, ctx
			return nil
		}},
	})
	if err != nil || duration != 5000*time.Millisecond || signal != ctx {
		t.Fatalf("delay = %v, same context = %v, error = %v", duration, signal == ctx, err)
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should throw timeout error when polling exceeds timeoutMs
func TestTSPortCodexMediaVideoPollTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexVideoAsync("op-1")
		model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			return &provider.VideoModelV3OperationStatusResult{Status: "pending", Response: codexVideoCompleted().Response}, nil
		}
		_, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: intPtrT(10), TimeoutMs: intPtrT(50)}})
		if err == nil || err.Error() != "Video generation timed out after 50ms." {
			t.Fatalf("error = %v, want 50ms polling timeout", err)
		}
	})
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should reject a completed status result returned after the polling timeout
func TestTSPortCodexMediaVideoPollLateResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexVideoAsync("op-late-completed-status")
		entered := make(chan context.Context, 1)
		completed := make(chan struct{})
		model.statusFn = func(ctx context.Context, _ *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			entered <- ctx
			defer close(completed)
			// Fake time places this response after the 50ms polling deadline.
			timer := time.NewTimer(300 * time.Millisecond)
			defer timer.Stop()
			<-timer.C
			return codexVideoCompleted(), nil
		}
		_, err := codexGenerateVideo(t, GenerateVideoOptions{
			Model: model, MaxRetries: new(int), Poll: &VideoPollOptions{IntervalMs: new(int), TimeoutMs: intPtrT(50)},
		})
		if err == nil || err.Error() != "Video generation timed out after 50ms." {
			t.Fatalf("error = %v, want 50ms polling timeout", err)
		}
		select {
		case ctx := <-entered:
			if ctx.Err() == nil {
				t.Fatal("status context was not cancelled")
			}
		default:
			t.Fatal("status call did not start")
		}
		select {
		case <-completed:
			t.Fatal("the status call completed before the timeout was reported")
		default:
		}
		select {
		case <-completed:
		case <-time.After(time.Second):
			t.Fatal("the late status did not complete under fake time")
		}
	})
}

func TestTSPortCodexMediaVideoPollMerging(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		interval               int
		pending, startMetadata bool
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should merge warnings from doStart and doStatus
		{"Warnings", 10, false, false},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should merge warnings and metadata from pending status results
		{"Pending", 0, true, false},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should return provider metadata from doStart/doStatus flow
		{"StartMetadata", 10, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := codexVideoAsync("op-1")
				start := model.startFn
				wantMeta := map[string]interface{}{"testProvider": map[string]interface{}{"requestId": "req-001", "videos": []interface{}{map[string]interface{}{"duration": 5}}}}
				wantWarnings := []types.Warning{{Type: "other", Message: "start warning"}, {Type: "other", Message: "status warning"}}
				if tc.pending {
					wantWarnings = []types.Warning{{Type: "other", Message: "pending warning"}, {Type: "other", Message: "completed warning"}}
				}
				request := map[string]interface{}{"testProvider": map[string]interface{}{"requestId": "req-001"}}
				if !tc.pending {
					model.startFn = func(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
						r, err := start(ctx, opts)
						if tc.startMetadata {
							r.ProviderMetadata = request
							r.Response.ModelID = "test-model"
						} else {
							r.Warnings = wantWarnings[:1]
						}
						return r, err
					}
				}
				calls := 0
				model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
					calls++
					r := codexVideoCompleted()
					if tc.pending && calls == 1 {
						return &provider.VideoModelV3OperationStatusResult{Status: "pending", Warnings: wantWarnings[:1], ProviderMetadata: request, Response: r.Response}, nil
					}
					if tc.startMetadata || tc.pending {
						r.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"videos": []interface{}{map[string]interface{}{"duration": 5}}}}
					}
					if tc.startMetadata {
						r.Response.ModelID = "test-model"
					} else {
						r.Warnings = wantWarnings[1:]
					}
					return r, nil
				}
				result, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, Poll: &VideoPollOptions{IntervalMs: &tc.interval}})
				if err != nil {
					t.Fatal(err)
				}
				if !tc.startMetadata && !reflect.DeepEqual(result.Warnings, wantWarnings) {
					t.Fatalf("warnings = %#v, want %#v", result.Warnings, wantWarnings)
				}
				if (tc.startMetadata || tc.pending) && !reflect.DeepEqual(result.ProviderMetadata, wantMeta) {
					t.Fatalf("provider metadata = %#v, want %#v", result.ProviderMetadata, wantMeta)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should handle n > maxVideosPerCall with doStart/doStatus
func TestTSPortCodexMediaVideoPollBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var starts atomic.Int32
		model := codexVideoAsync("op-1")
		model.maxPerCall = intPtrT(1)
		model.startFn = func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			r := codexStartVideoResponse()
			r.Operation = json.RawMessage(fmt.Sprintf("\"op-%d\"", starts.Add(1)))
			return r, nil
		}
		r, err := codexGenerateVideo(t, GenerateVideoOptions{Model: model, N: 3, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)}})
		if err != nil || starts.Load() != 3 || len(r.Videos) != 3 {
			t.Fatalf("result = %#v, start calls = %d, want 3 starts and 3 videos, error = %v", r, starts.Load(), err)
		}
	})
}
