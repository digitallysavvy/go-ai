package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const codexStartVideoPrompt = "a cat walking on a beach"

func codexStartVideoResponse() *provider.VideoModelV3OperationStartResult {
	return &provider.VideoModelV3OperationStartResult{
		Operation: json.RawMessage(`{"taskId":"task-123"}`), Warnings: []types.Warning{},
		Response: provider.VideoModelV3ResponseInfo{Timestamp: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), ModelID: "test-model-id", Headers: map[string]string{}},
	}
}

type codexStartVideoModel struct {
	*mockAsyncVideoModel
	max func() *int
}

func (m codexStartVideoModel) ModelID() string { return "mock-model-id" }

func (m codexStartVideoModel) MaxVideosPerCall() *int {
	if m.max != nil {
		return m.max()
	}
	return m.mockAsyncVideoModel.MaxVideosPerCall()
}

type codexGenerateOnlyVideoModel struct{ *mockVideoModel }

func (codexGenerateOnlyVideoModel) ModelID() string { return "mock-model-id" }

// The TS "should throw when n is not a positive integer" case uses 0 and
// 1.5. Under ruling 34, zero is unset in Go and the integer field cannot
// represent 1.5. Pin the zero default and rejection of a negative integer.
func TestTSPortCodexMediaStartVideoCount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		count     int
		wantCalls []int
		wantError string
	}{
		{name: "ZeroDefaultsToOne", count: 0, wantCalls: []int{1}},
		{name: "NegativeRejected", count: -1, wantError: "Invalid n: expected a positive integer, received -1."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var counts []int
			model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(_ context.Context, options *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
				counts = append(counts, options.N)
				return codexStartVideoResponse(), nil
			}}}
			result, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, N: tc.count})
			if !reflect.DeepEqual(counts, tc.wantCalls) {
				t.Fatalf("provider counts = %v, want %v", counts, tc.wantCalls)
			}
			if tc.wantError == "" {
				if err != nil || result == nil || string(result.Operation) != `{"taskId":"task-123"}` {
					t.Fatalf("result = %#v, error = %v, want successful operation task-123", result, err)
				}
			} else if err == nil || err.Error() != tc.wantError || result != nil {
				t.Fatalf("result = %#v, error = %v, want %q", result, err, tc.wantError)
			}
		})
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should call doStart with a fully populated spec call-options object
func TestTSPortCodexMediaStartVideoArgs(t *testing.T) {
	var got *provider.VideoModelV3StartOptions
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		got = opts
		return codexStartVideoResponse(), nil
	}}}
	ctx := t.Context()
	result, err := ExperimentalStartVideo(ctx, StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}})
	if err != nil {
		t.Fatal(err)
	}
	key := got.Headers["idempotency-key"]
	want := &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
		Prompt: codexStartVideoPrompt, PromptSet: true, N: 1, ProviderOptions: map[string]interface{}{}, AbortSignal: ctx,
		Headers: map[string]string{"user-agent": "ai/" + sdkversion.Version, "idempotency-key": key},
	}}
	if !strings.HasPrefix(key, "aisdk_vid_") || !reflect.DeepEqual(got, want) || string(result.Operation) != `{"taskId":"task-123"}` {
		t.Fatalf("start options = %#v, want %#v with generated idempotency key, operation = %s", got, want, result.Operation)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should forward webhookUrl to doStart
func TestTSPortCodexMediaStartVideoWebhookURL(t *testing.T) {
	var got string
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		got = opts.WebhookURL
		return codexStartVideoResponse(), nil
	}}}
	const url = "https://example.com/hook"
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, WebhookURL: url})
	if err != nil || got != url {
		t.Fatalf("webhook URL = %q, want %q, error = %v", got, url, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should keep a caller-supplied idempotency key
func TestTSPortCodexMediaStartVideoCallerKey(t *testing.T) {
	var headers map[string]string
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		headers = opts.Headers
		return codexStartVideoResponse(), nil
	}}}
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{
		Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Headers: map[string]string{"Idempotency-Key": "caller-key-1"},
	})
	count := 0
	for name := range headers {
		if strings.EqualFold(name, "idempotency-key") {
			count++
		}
	}
	if err != nil || count != 1 || headers["idempotency-key"] != "caller-key-1" {
		t.Fatalf("headers = %#v, want one lowercase idempotency-key with caller-key-1, error = %v", headers, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should reuse one idempotency key across start retries
func TestTSPortCodexMediaStartVideoRetryKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var keys []string
		model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			keys = append(keys, opts.Headers["idempotency-key"])
			if len(keys) == 1 {
				return nil, &providererrors.ProviderError{
					Message: "lost response", StatusCode: 500,
					ResponseHeaders: map[string]string{"retry-after-ms": "0"},
				}
			}
			return codexStartVideoResponse(), nil
		}}}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		_, err := ExperimentalStartVideo(ctx, StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}})
		if err != nil || len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
			t.Fatalf("keys = %v, want same key for two attempts, error = %v", keys, err)
		}
	})
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should combine input-normalization warnings with start warnings
func TestTSPortCodexMediaStartVideoWarnings(t *testing.T) {
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		r := codexStartVideoResponse()
		r.Warnings = []types.Warning{{Type: "other", Message: "queued"}}
		return r, nil
	}}}
	const encoded = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	image := VideoPromptImage{DataString: encoded}
	result, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{
		Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt, Image: &image},
		FrameImages:     []VideoFrameImageInput{{Image: image, FrameType: "first_frame"}},
		InputReferences: []VideoReferenceInput{{Data: image}},
	})
	want := []types.Warning{
		{Type: "other", Message: "inputReferences were ignored because frameImages were provided; frameImages and inputReferences cannot be combined."},
		{Type: "other", Message: "prompt.image was ignored because a first_frame frameImage was provided; the first_frame frameImage takes precedence as the start image."},
		{Type: "other", Message: "queued"},
	}
	if err != nil || !reflect.DeepEqual(result.Warnings, want) {
		t.Fatalf("result = %#v, want warnings %#v, error = %v", result, want, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should throw when n exceeds the known per-call limit
func TestTSPortCodexMediaStartVideoPerCallLimit(t *testing.T) {
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{maxPerCall: intPtrT(2), startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		return codexStartVideoResponse(), nil
	}}}
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, N: 3})
	if err == nil || !strings.Contains(err.Error(), "supports at most 2 video(s) per call, but 3 were requested") {
		t.Fatalf("error = %v, want per-call limit error", err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should invoke a functional maxVideosPerCall
func TestTSPortCodexMediaStartVideoLimitMethod(t *testing.T) {
	calls := 0
	model := codexStartVideoModel{
		mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			return codexStartVideoResponse(), nil
		}},
		max: func() *int { calls++; return intPtrT(4) },
	}
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, N: 4})
	if err != nil || calls != 1 {
		t.Fatalf("max calls = %d, want 1, error = %v", calls, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should throw when the model does not implement doStart
func TestTSPortCodexMediaStartVideoUnsupported(t *testing.T) {
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: codexGenerateOnlyVideoModel{&mockVideoModel{}}, Prompt: VideoPrompt{Text: codexStartVideoPrompt}})
	if err == nil || !strings.Contains(err.Error(), "Video model mock-model-id does not implement doStart.") {
		t.Fatalf("error = %v, want missing doStart diagnostic", err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_getVideoStatus > should call doStatus with the operation
func TestTSPortCodexMediaGetVideoStatusOperation(t *testing.T) {
	var got json.RawMessage
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{statusFn: func(_ context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
		got = opts.Operation
		return &provider.VideoModelV3OperationStatusResult{Status: "pending", Response: codexStartVideoResponse().Response}, nil
	}}}
	result, err := ExperimentalGetVideoStatus(t.Context(), model, GetVideoStatusOptions{Operation: json.RawMessage(`{"taskId":"task-123"}`)})
	if err != nil || string(got) != `{"taskId":"task-123"}` || result.Status != "pending" {
		t.Fatalf("operation = %s, result = %#v, error = %v", got, result, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_getVideoStatus > should return the completed payload with videos
func TestTSPortCodexMediaGetVideoStatusCompleted(t *testing.T) {
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{statusFn: func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
		return &provider.VideoModelV3OperationStatusResult{
			Status: "completed", Videos: []provider.VideoModelV3VideoData{{Type: "base64", Data: "AAAA", MediaType: "video/mp4"}},
			Warnings: []types.Warning{}, Response: codexStartVideoResponse().Response,
		}, nil
	}}}
	result, err := ExperimentalGetVideoStatus(t.Context(), model, GetVideoStatusOptions{Operation: json.RawMessage(`"op-1"`)})
	if err != nil || result.Status != "completed" || len(result.Videos) != 1 {
		t.Fatalf("result = %#v, want completed with one video, error = %v", result, err)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_getVideoStatus > should throw when the model does not implement doStatus
func TestTSPortCodexMediaGetVideoStatusUnsupported(t *testing.T) {
	_, err := ExperimentalGetVideoStatus(t.Context(), codexGenerateOnlyVideoModel{&mockVideoModel{}}, GetVideoStatusOptions{Operation: json.RawMessage(`"op-1"`)})
	if err == nil || err.Error() != "Video model mock-model-id does not implement doStatus." {
		t.Fatalf("error = %v, want missing doStatus error", err)
	}
}
