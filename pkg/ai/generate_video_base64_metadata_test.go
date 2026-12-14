package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Pinned generate-video.test.ts, base64 video data cases at lines 307–343.
// Both cases inspect media types without decoding the WebM fixture.
func TestGenerateVideo_TSBase64MetadataBeforeDecode(t *testing.T) {
	model := &mockVideoModel{generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
		return &provider.VideoModelV3Response{Videos: []provider.VideoModelV3VideoData{
			{Type: "base64", Data: parityVideoMP4, MediaType: "video/mp4"},
			{Type: "base64", Data: "GkXfo59ChoEBQveBAULygQRC84EIQoKEd2Vib", MediaType: "video/webm"},
		}}, nil
	}}
	result, err := GenerateVideo(context.Background(), GenerateVideoOptions{
		Model: model, Prompt: VideoPrompt{Text: parityVideoPrompt},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Videos) != 2 {
		t.Fatalf("videos = %d, want 2", len(result.Videos))
	}
	for i, want := range []string{"video/mp4", "video/webm"} {
		if got := result.Videos[i]; got == nil || got.MediaType != want {
			t.Errorf("video %d = %+v, want %s", i, got, want)
		}
	}
	if result.Video == nil || result.Video.MediaType != "video/mp4" {
		t.Errorf("first video = %+v, want MP4", result.Video)
	}
}
