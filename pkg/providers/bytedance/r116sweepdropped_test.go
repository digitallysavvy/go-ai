package bytedance

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, class "dropped": a reference or last-frame file that cannot be
// encoded (a Type that is neither "url" nor "file") used to be skipped and
// the request went out without it (the last frame fell back to the legacy
// option). The start frame already failed the call; so do these now.
func TestR116sweepdroppedUnencodableVideoFilesFailTheCall(t *testing.T) {
	model := newVideoModel(newTestProvider(t), "seedance-1-0-pro-250528")
	bad := provider.VideoModelV3File{Type: "", Data: []byte("x"), MediaType: "image/png"}
	for name, opts := range map[string]*provider.VideoModelV3CallOptions{
		"input reference": {Prompt: "p", InputReferences: []provider.VideoModelV3File{{Type: "url", URL: "https://example.com/a.jpg"}, bad}},
		"last frame": {Prompt: "p", FrameImages: []provider.VideoFrameImage{
			{FrameType: provider.VideoFrameTypeLastFrame, Image: bad}}},
	} {
		body, err := model.buildRequestBody(opts, &ProviderOptions{LastFrameImage: strPtr("https://example.com/legacy.jpg")})
		if err == nil || !strings.Contains(err.Error(), "failed to encode") {
			t.Errorf("%s: err=%v body=%v, want an encode error", name, err, body)
		}
	}
}

func strPtr(s string) *string { return &s }
