package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

const parityVideoWebM = "GkXfo59ChoEBQveBAULygQRC84EIQoKEd2Vib"

// Pinned generate-video.test.ts, base64 video data cases at lines 307–343.
// Both cases inspect media types without decoding the WebM fixture.
func TestGenerateVideo_TSBase64MetadataBeforeDecode(t *testing.T) {
	model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
		return &provider.VideoModelV3Response{Videos: []provider.VideoModelV3VideoData{
			{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"},
			{Type: "base64", Data: parityVideoWebM, MediaType: "video/webm"},
		}}, nil
	}}
	ctx := context.Background()
	opts := GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}}
	result, err := GenerateVideoWithMetadata(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > base64 video data > should return generated videos with correct mime types
	t.Run("should return generated videos with correct mime types", func(t *testing.T) {
		if len(result.Videos) != 2 {
			t.Fatalf("videos = %d, want 2", len(result.Videos))
		}
		for i, want := range []string{"video/mp4", "video/webm"} {
			if got := result.Videos[i]; got == nil || got.MediaType != want {
				t.Errorf("video %d = %+v, want %s", i, got, want)
			}
		}
	})
	// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > base64 video data > should return the first video
	t.Run("should return the first video", func(t *testing.T) {
		if result.Video == nil || result.Video.MediaType != "video/mp4" {
			t.Errorf("first video = %+v, want MP4", result.Video)
		}
		if result.Video != result.Videos[0] {
			t.Fatal("primary is not the first video")
		}
	})
	t.Run("later files decode lazily and the first file round-trips (Go extra, no TS case)", func(t *testing.T) {
		checkVideoBytesUnavailable(t, result.Videos[1])
		if _, err := json.Marshal(result); err == nil {
			t.Fatal("marshaling a result with an invalid later file succeeded")
		}
		legacy, err := GenerateVideo(ctx, opts)
		if legacy != nil {
			t.Fatal("strict generation returned a result")
		}
		checkVideoDecodeError(t, err)

		file := result.Video
		if original := file.OriginalBase64(); original != parityVideoMP4 {
			t.Fatalf("original base64 = %q", original)
		}
		data, err := file.Bytes()
		if err != nil || base64.StdEncoding.EncodeToString(data) != parityVideoMP4 {
			t.Fatalf("bytes = %x, err = %v", data, err)
		}
		data[0] ^= 0xff
		again, err := file.Bytes()
		if err != nil || base64.StdEncoding.EncodeToString(again) != parityVideoMP4 {
			t.Fatalf("second read = %x, err = %v", again, err)
		}
		wantJSON := `{"data":"` + parityVideoMP4 + `","mediaType":"video/mp4"}`
		for _, value := range []any{file, *file} {
			got, err := json.Marshal(value)
			if err != nil || string(got) != wantJSON {
				t.Fatalf("valid video JSON = %s, err = %v", got, err)
			}
		}
		var restored GeneratedVideoFile
		if err := json.Unmarshal([]byte(wantJSON), &restored); err != nil {
			t.Fatal(err)
		}
		restoredBytes, err := restored.Bytes()
		if err != nil || !bytes.Equal(restoredBytes, again) || restored.MediaType != file.MediaType {
			t.Fatalf("restored file = %+v, bytes = %x, err = %v", restored, restoredBytes, err)
		}
		if err := json.Unmarshal([]byte(`{"data":"!","mediaType":"video/webm"}`), &restored); err == nil {
			t.Fatal("malformed JSON video bytes accepted")
		}
		if err := json.Unmarshal([]byte(`{"mediaType":"video/mp4"}`), &restored); err != nil {
			t.Fatal(err)
		}
		empty, err := restored.Bytes()
		if err != nil || len(empty) != 0 {
			t.Fatalf("zero-byte JSON restored bytes = %x, err = %v", empty, err)
		}
	})
}

func TestGenerateVideoWithMetadataAsync(t *testing.T) {
	zero := 0
	model := &mockAsyncVideoModel{
		startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			return &provider.VideoModelV3OperationStartResult{
				Operation: json.RawMessage(`{"requestId":"metadata-video"}`),
				Response:  defaultVideoResponseInfo(),
			}, nil
		},
		statusFn: func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			return &provider.VideoModelV3OperationStatusResult{
				Status: provider.VideoOperationStatusCompleted,
				Videos: []provider.VideoModelV3VideoData{
					{Type: "base64", Data: parityVideoWebM, MediaType: "video/webm"},
					{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"},
				},
				Response: defaultVideoResponseInfo(),
			}, nil
		},
	}
	ctx := context.Background()
	opts := GenerateVideoOptions{Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}, Poll: &VideoPollOptions{IntervalMs: &zero}}
	result, err := GenerateVideoWithMetadata(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Videos) != 2 || result.Video != result.Videos[0] || result.Videos[1].MediaType != "video/mp4" || len(result.Responses) != 1 {
		t.Fatalf("result = %+v", result)
	}
	checkVideoBytesUnavailable(t, result.Video)
	legacy, err := GenerateVideo(ctx, opts)
	if legacy != nil {
		t.Fatal("strict async generation returned a result")
	}
	checkVideoDecodeError(t, err)
}

func TestGenerateVideoWithMetadataBatch(t *testing.T) {
	two := 2
	model := &mockVideoModel{maxPerCall: &two, generateFn: func(_ context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
		videos := []provider.VideoModelV3VideoData{{Type: "base64", Data: parityVideoWebM, MediaType: "video/webm"}}
		if opts.N == 2 {
			videos = []provider.VideoModelV3VideoData{
				{Type: provider.VideoDataTypeUploaded},
				{Type: "url", URL: "https://example.test/video"},
			}
		}
		return &provider.VideoModelV3Response{Videos: videos}, nil
	}}
	downloads := 0
	ctx := context.Background()
	opts := GenerateVideoOptions{
		Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt}, N: 3,
		DownloadWithMetadata: func(_ context.Context, url string) (*DownloadResult, error) {
			downloads++
			if url != "https://example.test/video" {
				t.Fatalf("download URL = %q", url)
			}
			return &DownloadResult{Data: []byte("downloaded video"), MediaType: "video/mp4"}, nil
		},
	}
	result, err := GenerateVideoWithMetadata(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Videos) != 2 || result.Video != result.Videos[0] || result.Video.MediaType != "video/mp4" ||
		len(result.Responses) != 2 || result.UploadedVideos != 1 || downloads != 1 {
		t.Fatalf("result = %+v, downloads = %d", result, downloads)
	}
	data, err := result.Video.Bytes()
	if err != nil || string(data) != "downloaded video" || result.Video.OriginalBase64() != "" {
		t.Fatalf("download bytes = %q, err = %v", data, err)
	}
	checkVideoBytesUnavailable(t, result.Videos[1])
}

func checkVideoBytesUnavailable(t *testing.T, file *GeneratedVideoFile) {
	t.Helper()
	if file == nil || file.MediaType != "video/webm" || file.OriginalBase64() != parityVideoWebM {
		t.Fatalf("invalid file metadata = %+v", file)
	}
	dest := bytes.NewBufferString("existing video")
	for range 2 {
		data, err := file.Bytes()
		if err == nil {
			dest.Reset()
			dest.Write(data)
		}
		if data != nil || dest.String() != "existing video" {
			t.Fatalf("invalid bytes = %x, destination = %q", data, dest)
		}
		checkVideoDecodeError(t, err)
	}
	for _, value := range []any{file, *file} {
		_, err := json.Marshal(value)
		checkVideoDecodeError(t, err)
	}
}

func checkVideoDecodeError(t *testing.T, err error) {
	t.Helper()
	var decodeErr interface{ ErrorName() string }
	if !errors.As(err, &decodeErr) || decodeErr.ErrorName() != "InvalidCharacterError" {
		t.Fatalf("decode error = %v, want InvalidCharacterError", err)
	}
}
