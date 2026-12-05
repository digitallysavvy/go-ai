package klingai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, class "dropped": a last-frame file that cannot be encoded was
// skipped and the request went out without image_tail.
func TestR116sweepdroppedUnencodableLastFrameFailsTheCall(t *testing.T) {
	model := &VideoModel{prov: &Provider{}, modelID: "kling-v2.6-i2v", mode: VideoModeI2V}
	_, _, _, err := model.buildRequestBody(&provider.VideoModelV3CallOptions{
		Prompt: "test",
		FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeFirstFrame, Image: provider.VideoModelV3File{Type: "url", URL: "https://example.com/first.jpg"}},
			{FrameType: provider.VideoFrameTypeLastFrame, Image: provider.VideoModelV3File{Type: "", Data: []byte("x"), MediaType: "image/png"}},
		},
	}, &ProviderOptions{})
	if err == nil || !strings.Contains(err.Error(), "failed to encode last frame image") {
		t.Fatalf("err = %v, want an encode error", err)
	}
}
