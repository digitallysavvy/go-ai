package alibaba

import (
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestAlibabaSharedHelpers(t *testing.T) {
	opts := &provider.VideoModelV3CallOptions{
		FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeFirstFrame, Image: provider.VideoModelV3File{URL: "https://example.com/a.png"}},
			{FrameType: provider.VideoFrameTypeLastFrame, Image: provider.VideoModelV3File{URL: "https://example.com/b.png"}},
		},
	}
	if got := alibabaGetFirstFrameImage(opts); got == nil || got.URL != "https://example.com/a.png" {
		t.Fatalf("first = %+v", got)
	}
	if got := alibabaGetLastFrameImage(opts); got == nil || got.URL != "https://example.com/b.png" {
		t.Fatalf("last = %+v", got)
	}
	if !alibabaCreatedTimestamp(math.NaN()).IsZero() {
		t.Fatal("NaN timestamp should be zero")
	}
}
