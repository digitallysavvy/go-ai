package minimax

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestMinimaxFrameImageHelpers(t *testing.T) {
	opts := &provider.VideoModelV3CallOptions{
		FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeFirstFrame, Image: provider.VideoModelV3File{URL: "https://example.com/a.png"}},
			{FrameType: provider.VideoFrameTypeLastFrame, Image: provider.VideoModelV3File{URL: "https://example.com/b.png"}},
		},
	}
	if got := minimaxGetFirstFrame(opts); got == nil || got.URL != "https://example.com/a.png" {
		t.Fatalf("first = %+v", got)
	}
	if got := minimaxGetLastFrame(opts); got == nil || got.URL != "https://example.com/b.png" {
		t.Fatalf("last = %+v", got)
	}
}
