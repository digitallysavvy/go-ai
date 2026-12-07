package googlevertex

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestGoogleVertexSharedHelpers(t *testing.T) {
	var nilPtr *int
	if !isNilOption(nilPtr) || isNilOption("ok") {
		t.Fatal("unexpected isNilOption result")
	}
	opts := &provider.VideoModelV3CallOptions{
		FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeFirstFrame, Image: provider.VideoModelV3File{URL: "https://example.com/a.png"}},
			{FrameType: provider.VideoFrameTypeLastFrame, Image: provider.VideoModelV3File{URL: "https://example.com/b.png"}},
		},
	}
	if got := vertexVideoGetFirstFrameImage(opts); got == nil || got.URL != "https://example.com/a.png" {
		t.Fatalf("first = %+v", got)
	}
	if got := vertexVideoGetLastFrameImage(opts); got == nil || got.URL != "https://example.com/b.png" {
		t.Fatalf("last = %+v", got)
	}
}
