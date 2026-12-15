package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const parityVideoMP4 = "AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDE="

func TestGenerateVideo_TSInputNormalization(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGMAAQAABQABDQottAAAAABJRU5ErkJggg=="
	const (
		promptURL   = "https://example.com/prompt-image.png"
		firstURL    = "https://example.com/first.png"
		lastURL     = "https://example.com/last.png"
		overrideURL = "https://example.com/frame-first.png"
		refOne      = "https://example.com/ref-1.png"
		refTwo      = "https://example.com/ref-2.png"
	)
	png, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		t.Fatal(err)
	}
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46}
	mp4 := []byte{0x00, 0x00, 0x00, 0x18, 0x66, 0x74, 0x79, 0x70}
	pngFile := &provider.VideoModelV3File{Type: "file", Data: png, MediaType: "image/png"}
	first := provider.VideoFrameImage{Image: provider.VideoModelV3File{Type: "url", URL: firstURL}, FrameType: "first_frame"}
	last := provider.VideoFrameImage{Image: provider.VideoModelV3File{Type: "url", URL: lastURL}, FrameType: "last_frame"}
	override := provider.VideoFrameImage{Image: provider.VideoModelV3File{Type: "url", URL: overrideURL}, FrameType: "first_frame"}
	firstInput := VideoFrameImageInput{Image: VideoPromptImage{DataString: firstURL}, FrameType: "first_frame"}
	lastInput := VideoFrameImageInput{Image: VideoPromptImage{DataString: lastURL}, FrameType: "last_frame"}
	clip := VideoPrompt{Text: "a clip"}
	clipWithImage := VideoPrompt{Text: "a clip", Image: &VideoPromptImage{DataString: promptURL}}
	refInputs := []VideoReferenceInput{{Data: VideoPromptImage{DataString: refOne}}, {Data: VideoPromptImage{DataString: refTwo}}}

	tests := []struct {
		name           string
		prompt         VideoPrompt
		frames         []VideoFrameImageInput
		references     []VideoReferenceInput
		wantText       string
		wantImage      *provider.VideoModelV3File
		wantFrames     []provider.VideoFrameImage
		wantReferences []provider.VideoModelV3File
		wantWarnings   []types.Warning
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should handle string prompt
		{
			name:     "text prompt",
			prompt:   VideoPrompt{Text: "a simple text prompt"},
			wantText: "a simple text prompt",
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should handle object prompt with text and image
		{
			name:      "text and image prompt",
			prompt:    VideoPrompt{Text: "image to video prompt", Image: &VideoPromptImage{DataString: pngBase64}},
			wantText:  "image to video prompt",
			wantImage: pngFile,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should handle URL image in prompt
		{
			name:      "URL prompt image",
			prompt:    VideoPrompt{Image: &VideoPromptImage{DataString: "https://example.com/image.png"}},
			wantImage: &provider.VideoModelV3File{Type: "url", URL: "https://example.com/image.png"},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should handle data URL image in prompt
		{
			name:      "data URL prompt image",
			prompt:    VideoPrompt{Image: &VideoPromptImage{DataString: "data:image/png;base64," + pngBase64}},
			wantImage: pngFile,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should handle Uint8Array image in prompt
		{
			name:      "binary PNG prompt image",
			prompt:    VideoPrompt{Image: &VideoPromptImage{Data: bytes.Clone(png)}},
			wantImage: pngFile,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should detect image mediaType from raw base64 string via signature detection
		{
			name:      "raw base64 prompt image",
			prompt:    VideoPrompt{Image: &VideoPromptImage{DataString: pngBase64}},
			wantImage: pngFile,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > prompt normalization > should detect image mediaType from Uint8Array via signature detection
		{
			name:      "binary JPEG prompt image",
			prompt:    VideoPrompt{Image: &VideoPromptImage{Data: bytes.Clone(jpeg)}},
			wantImage: &provider.VideoModelV3File{Type: "file", Data: jpeg, MediaType: "image/jpeg"},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > frameImages > should normalize and pass frameImages through to the model
		{
			name:   "both frame roles",
			prompt: clip, wantText: "a clip",
			frames:     []VideoFrameImageInput{firstInput, lastInput},
			wantImage:  &first.Image,
			wantFrames: []provider.VideoFrameImage{first, last},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > frameImages > should copy a first_frame entry into the image field when no image is provided
		{
			name:   "first frame only",
			prompt: clip, wantText: "a clip",
			frames:     []VideoFrameImageInput{firstInput},
			wantImage:  &first.Image,
			wantFrames: []provider.VideoFrameImage{first},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > frameImages > should prefer the first_frame over prompt.image and warn when both are provided
		{
			name:   "first frame overrides prompt image",
			prompt: clipWithImage, wantText: "a clip",
			frames:     []VideoFrameImageInput{{Image: VideoPromptImage{DataString: overrideURL}, FrameType: "first_frame"}},
			wantImage:  &override.Image,
			wantFrames: []provider.VideoFrameImage{override},
			wantWarnings: []types.Warning{{Type: "other", Message: "prompt.image was ignored because a first_frame frameImage was provided; " +
				"the first_frame frameImage takes precedence as the start image."}},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > frameImages > should pass only last_frame in frameImages without setting image
		{
			name:   "last frame only",
			prompt: clip, wantText: "a clip",
			frames:     []VideoFrameImageInput{lastInput},
			wantFrames: []provider.VideoFrameImage{last},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > frameImages > should keep the prompt image when frameImages only has a last_frame and prompt image is provided
		{
			name:   "last frame retains prompt image",
			prompt: clipWithImage, wantText: "a clip",
			frames:     []VideoFrameImageInput{lastInput},
			wantImage:  &provider.VideoModelV3File{Type: "url", URL: promptURL},
			wantFrames: []provider.VideoFrameImage{last},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > inputReferences > should normalize and pass inputReferences through to the model
		{
			name:   "URL references",
			prompt: clip, wantText: "a clip",
			references:     refInputs,
			wantReferences: []provider.VideoModelV3File{{Type: "url", URL: refOne}, {Type: "url", URL: refTwo}},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > inputReferences > should detect video media type from binary inputReferences without object form
		{
			name:   "binary reference",
			prompt: clip, wantText: "a clip",
			references:     []VideoReferenceInput{{Data: VideoPromptImage{Data: bytes.Clone(mp4)}}},
			wantReferences: []provider.VideoModelV3File{{Type: "file", Data: mp4, MediaType: "video/mp4"}},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > inputReferences > should carry mediaType from the object form for URL references
		{
			name:   "URL reference with media type",
			prompt: clip, wantText: "a clip",
			references: []VideoReferenceInput{
				{Data: VideoPromptImage{DataString: "https://example.com/role.mp4", MediaType: "video/mp4"}},
				{Data: VideoPromptImage{DataString: "https://example.com/plain.png"}},
			},
			wantReferences: []provider.VideoModelV3File{
				{Type: "url", URL: "https://example.com/role.mp4", MediaType: "video/mp4"},
				{Type: "url", URL: "https://example.com/plain.png"},
			},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > inputReferences > should pass inputReferences as undefined when not provided
		{
			name:   "omitted references",
			prompt: clip, wantText: "a clip",
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > inputReferences > should ignore inputReferences when frameImages is provided
		{
			name:   "frames override references",
			prompt: clip, wantText: "a clip",
			frames:     []VideoFrameImageInput{firstInput},
			references: refInputs,
			wantImage:  &first.Image,
			wantFrames: []provider.VideoFrameImage{first},
			wantWarnings: []types.Warning{{Type: "other", Message: "inputReferences were ignored because frameImages were provided; " +
				"frameImages and inputReferences cannot be combined."}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got *provider.VideoModelV3CallOptions
			model := &mockVideoModel{generateFn: func(_ context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				got = opts
				return &provider.VideoModelV3Response{Videos: []provider.VideoModelV3VideoData{
					{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"},
				}}, nil
			}}
			result, err := GenerateVideo(context.Background(), GenerateVideoOptions{
				Model: model, Prompt: tc.prompt, FrameImages: tc.frames, InputReferences: tc.references,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("provider was not called")
			}
			if got.Prompt != tc.wantText {
				t.Errorf("prompt = %q, want %q", got.Prompt, tc.wantText)
			}
			if !reflect.DeepEqual(got.Image, tc.wantImage) {
				t.Errorf("image = %+v, want %+v", got.Image, tc.wantImage)
			}
			if !reflect.DeepEqual(got.FrameImages, tc.wantFrames) {
				t.Errorf("frame images = %+v, want %+v", got.FrameImages, tc.wantFrames)
			}
			if !reflect.DeepEqual(got.InputReferences, tc.wantReferences) {
				t.Errorf("input references = %+v, want %+v", got.InputReferences, tc.wantReferences)
			}
			wantWarnings := append([]types.Warning{}, tc.wantWarnings...)
			if !reflect.DeepEqual(result.Warnings, wantWarnings) {
				t.Errorf("warnings = %+v, want %+v", result.Warnings, wantWarnings)
			}
		})
	}
}

const parityVideoPrompt = "a cat walking on a beach"

func TestGenerateVideo_TSOutputFormats(t *testing.T) {
	const videoURL = "https://example.com/video.mp4"
	mp4, err := base64.StdEncoding.DecodeString(parityVideoMP4)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name           string
		videos         []provider.VideoModelV3VideoData
		wantBase64     []string
		wantMediaTypes []string
		wantDownloads  int
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > binary video data > should return generated videos
		{
			name:           "binary MP4",
			videos:         []provider.VideoModelV3VideoData{{Type: "binary", Binary: bytes.Clone(mp4), MediaType: "video/mp4"}},
			wantBase64:     []string{parityVideoMP4},
			wantMediaTypes: []string{"video/mp4"},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > URL video data > should fetch and return videos from URLs
		{
			name:           "downloaded MP4",
			videos:         []provider.VideoModelV3VideoData{{Type: "url", URL: videoURL, MediaType: "video/mp4"}},
			wantBase64:     []string{parityVideoMP4},
			wantMediaTypes: []string{"video/mp4"},
			wantDownloads:  1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var downloads int
			restoreTransport, restoreValidator := downloadTransport, downloadURLValidator
			t.Cleanup(func() { downloadTransport, downloadURLValidator = restoreTransport, restoreValidator })
			downloadURLValidator = func(string) error { return nil }
			downloadTransport = func() http.RoundTripper {
				return r91genRoundTripper(func(req *http.Request) (*http.Response, error) {
					downloads++
					if got := req.URL.String(); got != videoURL {
						t.Errorf("download URL = %q, want %q", got, videoURL)
					}
					return &http.Response{
						StatusCode: http.StatusOK, Status: "200 OK",
						Header: http.Header{"Content-Type": {"video/mp4"}},
						Body:   io.NopCloser(bytes.NewReader(mp4)),
					}, nil
				})
			}
			model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				return &provider.VideoModelV3Response{Videos: tc.videos}, nil
			}}
			result, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}})
			if err != nil {
				t.Fatal(err)
			}
			if downloads != tc.wantDownloads {
				t.Errorf("download calls = %d, want %d", downloads, tc.wantDownloads)
			}
			if len(result.Videos) != len(tc.wantBase64) {
				t.Fatalf("videos = %d, want %d", len(result.Videos), len(tc.wantBase64))
			}
			for i, video := range result.Videos {
				if video == nil || video.Base64() != tc.wantBase64[i] || video.MediaType != tc.wantMediaTypes[i] {
					t.Errorf("video %d = %+v, want %q and %q", i, video, tc.wantBase64[i], tc.wantMediaTypes[i])
				}
			}
			if result.Video == nil || result.Video != result.Videos[0] {
				t.Fatalf("first video = %v, want %v", result.Video, result.Videos[0])
			}
			if tc.name == "binary MP4" && !bytes.Equal(result.Video.Uint8Array(), mp4) {
				t.Errorf("first video bytes = %x, want %x", result.Video.Uint8Array(), mp4)
			}
		})
	}
}

func TestGenerateVideo_TSNoVideos(t *testing.T) {
	timestamp := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		headers map[string]string
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > error handling > should throw NoVideoGeneratedError when no videos are returned
		{name: "without response headers"},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > error handling > should include response headers in error when no videos generated
		{name: "with response headers", headers: map[string]string{"custom-response-header": "response-header-value"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				return &provider.VideoModelV3Response{
					Videos:   []provider.VideoModelV3VideoData{},
					Response: provider.VideoModelV3ResponseInfo{Timestamp: timestamp, ModelID: "test-model-id", Headers: tc.headers},
				}, nil
			}}
			result, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}})
			var noVideo *NoVideoGeneratedError
			if result != nil || !errors.As(err, &noVideo) || err.Error() != "No video generated." {
				t.Fatalf("GenerateVideo() = %+v, %v; want no video error", result, err)
			}
			want := []VideoModelResponseMetadata{{Timestamp: timestamp, ModelID: "test-model-id", Headers: tc.headers}}
			if !reflect.DeepEqual(noVideo.Responses, want) {
				t.Errorf("error responses = %+v, want %+v", noVideo.Responses, want)
			}
		})
	}
}

func TestGenerateVideo_TSSingleCallMetadata(t *testing.T) {
	timestamp := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name          string
		response      provider.VideoModelV3ResponseInfo
		metadata      map[string]any
		wantResponses []VideoModelResponseMetadata
		wantMetadata  map[string]any
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should return response metadata
		{
			name:     "response metadata",
			response: provider.VideoModelV3ResponseInfo{Timestamp: timestamp, ModelID: "test-model", Headers: map[string]string{"x-test": "value"}},
			metadata: map[string]any{"testProvider": map[string]any{"videos": []any{nil}}},
			wantResponses: []VideoModelResponseMetadata{{
				Timestamp: timestamp, ModelID: "test-model", Headers: map[string]string{"x-test": "value"},
				ProviderMetadata: map[string]any{"testProvider": map[string]any{"videos": []any{nil}}},
			}},
			wantMetadata: map[string]any{"testProvider": map[string]any{"videos": []any{nil}}},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should return provider metadata
		{
			name:         "provider video metadata",
			response:     provider.VideoModelV3ResponseInfo{Timestamp: timestamp, ModelID: "test-model", Headers: map[string]string{}},
			metadata:     map[string]any{"testProvider": map[string]any{"videos": []any{map[string]any{"seed": 12345, "duration": 5}}}},
			wantMetadata: map[string]any{"testProvider": map[string]any{"videos": []any{map[string]any{"seed": 12345, "duration": 5}}}},
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > provider metadata merging > should handle undefined providerMetadata
		{
			name:         "absent provider metadata becomes empty",
			response:     provider.VideoModelV3ResponseInfo{Timestamp: timestamp, ModelID: "test-model-id", Headers: map[string]string{}},
			wantMetadata: map[string]any{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				return &provider.VideoModelV3Response{
					Videos:   []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"}},
					Response: tc.response, ProviderMetadata: tc.metadata,
				}, nil
			}}
			result, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantResponses != nil && !reflect.DeepEqual(result.Responses, tc.wantResponses) {
				t.Errorf("responses = %+v, want %+v", result.Responses, tc.wantResponses)
			}
			if !reflect.DeepEqual(result.ProviderMetadata, tc.wantMetadata) {
				t.Errorf("provider metadata = %+v, want %+v", result.ProviderMetadata, tc.wantMetadata)
			}
		})
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should send args to doGenerate
func TestGenerateVideo_TSSendArgs(t *testing.T) {
	duration, fps, seed := 5.0, 30, 12345
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var got *provider.VideoModelV3CallOptions
	var gotContext context.Context
	model := &mockVideoModel{generateFn: func(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
		got, gotContext = opts, ctx
		return &provider.VideoModelV3Response{
			Videos: []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"}},
		}, nil
	}}
	_, err := GenerateVideo(ctx, GenerateVideoOptions{
		Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt},
		AspectRatio: "16:9", Resolution: "1920x1080", Duration: &duration, FPS: &fps, Seed: &seed,
		ProviderOptions: map[string]any{"mock-provider": map[string]any{"loop": true}},
		Headers:         map[string]string{"custom-request-header": "request-header-value"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantDuration, wantFPS, wantSeed := 5.0, 30, 12345
	want := &provider.VideoModelV3CallOptions{
		N: 1, Prompt: parityVideoPrompt, PromptSet: true, AbortSignal: ctx,
		AspectRatio: "16:9", Resolution: "1920x1080", Duration: &wantDuration, FPS: &wantFPS, Seed: &wantSeed,
		ProviderOptions: map[string]any{"mock-provider": map[string]any{"loop": true}},
		Headers:         map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("provider options = %+v, want %+v", got, want)
	}
	if gotContext == nil || gotContext.Done() != ctx.Done() {
		t.Errorf("provider context = %v, want caller cancellation %v", gotContext, ctx)
	}
}

func TestGenerateVideo_TSWarnings(t *testing.T) {
	tests := []struct {
		name     string
		input    []types.Warning
		want     []types.Warning
		wantLogs int
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should return warnings
		{
			name:     "returned provider warning",
			input:    []types.Warning{{Type: "other", Message: "Setting is not supported"}},
			want:     []types.Warning{{Type: "other", Message: "Setting is not supported"}},
			wantLogs: 1,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should call logWarnings with the correct warnings
		{
			name: "logged warning batch",
			input: []types.Warning{
				{Type: "other", Message: "Setting is not supported"},
				{Type: "unsupported", Feature: "duration", Details: "Duration parameter not supported"},
			},
			want: []types.Warning{
				{Type: "other", Message: "Setting is not supported"},
				{Type: "unsupported", Feature: "duration", Details: "Duration parameter not supported"},
			},
			wantLogs: 1,
		},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > should not call logWarnings when no warnings are present
		{
			name:  "empty warning batch",
			input: []types.Warning{},
			want:  []types.Warning{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupLogWarnings(t)
			var logs []LogWarningsOptions
			SetLogWarnings(func(opts LogWarningsOptions) { logs = append(logs, opts) })
			model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				return &provider.VideoModelV3Response{
					Videos:   []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"}},
					Warnings: tc.input,
				}, nil
			}}
			result, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Warnings, tc.want) {
				t.Errorf("warnings = %+v, want %+v", result.Warnings, tc.want)
			}
			if len(logs) != tc.wantLogs {
				t.Fatalf("log calls = %+v, want %d", logs, tc.wantLogs)
			}
			for _, log := range logs {
				want := LogWarningsOptions{Warnings: tc.want, Provider: "mock", Model: "mock-video"}
				if !reflect.DeepEqual(log, want) {
					t.Errorf("logged = %+v, want %+v", log, want)
				}
			}
		})
	}
}

func TestGenerateVideo_TSStartIdempotency(t *testing.T) {
	tests := []struct {
		name          string
		headers       map[string]string
		wantCallerKey string
		runs          int
		retry         bool
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should send one stable idempotency key across doStart retries
		{name: "stable across retries", runs: 1, retry: true},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should mint a distinct idempotency key per generateVideo call
		{name: "distinct across calls", runs: 2},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should preserve a caller-supplied idempotency key instead of minting one
		{name: "caller key", runs: 1, headers: map[string]string{"idempotency-key": "caller-key-1"}, wantCallerKey: "caller-key-1"},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should honor a caller-supplied idempotency key regardless of header casing
		{name: "caller key with mixed casing", runs: 1, headers: map[string]string{"Idempotency-Key": "caller-key-cased"}, wantCallerKey: "caller-key-cased"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var startHeaders []map[string]string
			interval := 0
			for range tc.runs {
				model := &mockAsyncVideoModel{
					startFn: func(_ context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
						startHeaders = append(startHeaders, opts.Headers)
						if tc.retry && len(startHeaders) == 1 {
							return nil, &providererrors.ProviderError{Provider: "mock", StatusCode: 500, Message: "lost response",
								ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
						}
						return &provider.VideoModelV3OperationStartResult{Operation: json.RawMessage(`"op-1"`), Response: defaultVideoResponseInfo()}, nil
					},
					statusFn: func(_ context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
						if got := string(opts.Operation); got != `"op-1"` {
							t.Errorf("operation = %s, want op-1", got)
						}
						return &provider.VideoModelV3OperationStatusResult{
							Status:   provider.VideoOperationStatusCompleted,
							Videos:   []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"}},
							Response: defaultVideoResponseInfo(),
						}, nil
					},
				}
				opts := GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt},
					Headers: tc.headers, Poll: &VideoPollOptions{IntervalMs: &interval}}
				if tc.retry {
					one := 1
					opts.MaxRetries = &one
				}
				result, err := GenerateVideo(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Videos) != 1 || result.Video == nil || result.Video.Base64() != parityVideoMP4 {
					t.Fatalf("result = %+v, want one MP4 video", result)
				}
			}
			wantStarts := tc.runs
			if tc.retry {
				wantStarts++
			}
			if len(startHeaders) != wantStarts {
				t.Fatalf("start headers = %+v, want %d calls", startHeaders, wantStarts)
			}
			for _, headers := range startHeaders {
				key := headers["idempotency-key"]
				if tc.wantCallerKey != "" {
					want := map[string]string{"idempotency-key": tc.wantCallerKey, "user-agent": "ai/" + sdkversion.Version}
					if !reflect.DeepEqual(headers, want) {
						t.Errorf("start headers = %+v, want %+v", headers, want)
					}
				} else if !strings.HasPrefix(key, "aisdk_vid_") {
					t.Errorf("idempotency key = %q, want aisdk_vid_ prefix", key)
				}
			}
			if tc.retry && startHeaders[0]["idempotency-key"] != startHeaders[1]["idempotency-key"] {
				t.Errorf("start headers = %+v, want the same retry key", startHeaders)
			}
			if tc.runs > 1 && startHeaders[0]["idempotency-key"] == startHeaders[1]["idempotency-key"] {
				t.Errorf("start headers = %+v, want distinct keys", startHeaders)
			}
		})
	}
}
