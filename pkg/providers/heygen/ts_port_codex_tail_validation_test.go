package heygen

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Fractional seed has no Go representation. Exercise all the expressible
// variants without opening a listener.
func TestTSPortCodexTailHeyGenRejectsExpressibleInvalidInputs(t *testing.T) {
	dur := func(v float64) *float64 { return &v }
	seed := func(v int) *int { return &v }
	many := func(f provider.VideoModelV3File, n int) []provider.VideoModelV3File {
		out := make([]provider.VideoModelV3File, n)
		for i := range out {
			out[i] = f
		}
		return out
	}
	cases := []struct {
		name   string
		mutate func(o *provider.VideoModelV3CallOptions)
	}{
		{"missing prompt", func(o *provider.VideoModelV3CallOptions) {}},
		{"empty prompt", func(o *provider.VideoModelV3CallOptions) { o.Prompt = "" }},
		{"long prompt", func(o *provider.VideoModelV3CallOptions) { o.Prompt = strings.Repeat("x", 32001) }},
		// TS 6f41ccc1f8: any positive integer; HeyGen enforces its limits.
		{"zero duration", func(o *provider.VideoModelV3CallOptions) { o.Duration = dur(0) }},
		{"negative duration", func(o *provider.VideoModelV3CallOptions) { o.Duration = dur(-1) }},
		{"nonfinite duration", func(o *provider.VideoModelV3CallOptions) { o.Duration = dur(math.Inf(1)) }},
		{"fractional duration", func(o *provider.VideoModelV3CallOptions) { o.Duration = dur(5.5) }},
		{"negative seed", func(o *provider.VideoModelV3CallOptions) { o.Seed = seed(-1) }},
		{"unknown resolution", func(o *provider.VideoModelV3CallOptions) { o.Resolution = "1920x1080" }},
		{"text adaptive ratio", func(o *provider.VideoModelV3CallOptions) { o.AspectRatio = "adaptive" }},
		{"unsupported ratio", func(o *provider.VideoModelV3CallOptions) { o.AspectRatio = "2:1" }},
		{"high resolution square", func(o *provider.VideoModelV3CallOptions) {
			o.AspectRatio = "1:1"
			o.ProviderOptions = heygenOpts(map[string]interface{}{"resolution": "2k"})
		}},
		{"high resolution adaptive references", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = []provider.VideoModelV3File{imageFile}
			o.ProviderOptions = heygenOpts(map[string]interface{}{"resolution": "1080p"})
		}},
		{"audio-only references", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = []provider.VideoModelV3File{audioFile}
		}},
		{"untyped reference", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = []provider.VideoModelV3File{{Type: "url", URL: imageFile.URL}}
		}},
		{"insecure URL", func(o *provider.VideoModelV3CallOptions) {
			f := provider.VideoModelV3File{Type: "url", URL: "http://example.com/image.png"}
			o.Image = &f
		}},
		{"video as image", func(o *provider.VideoModelV3CallOptions) { o.Image = &videoFile }},
		{"last frame", func(o *provider.VideoModelV3CallOptions) {
			o.FrameImages = []provider.VideoFrameImage{{FrameType: provider.VideoFrameTypeLastFrame, Image: imageFile}}
		}},
		{"multiple first frames", func(o *provider.VideoModelV3CallOptions) {
			o.FrameImages = []provider.VideoFrameImage{
				{FrameType: provider.VideoFrameTypeFirstFrame, Image: imageFile},
				{FrameType: provider.VideoFrameTypeFirstFrame, Image: imageFile},
			}
		}},
		{"two first-frame sources", func(o *provider.VideoModelV3CallOptions) {
			o.Image = &imageFile
			o.FrameImages = []provider.VideoFrameImage{{FrameType: provider.VideoFrameTypeFirstFrame, Image: imageFile}}
		}},
		{"image and references", func(o *provider.VideoModelV3CallOptions) {
			o.Image = &imageFile
			o.InputReferences = []provider.VideoModelV3File{videoFile}
		}},
		{"two image sources", func(o *provider.VideoModelV3CallOptions) {
			o.Image = &imageFile
			o.ProviderOptions = heygenOpts(map[string]interface{}{"image": map[string]interface{}{"type": "asset_id", "assetId": "another"}})
		}},
		{"image mode without image", func(o *provider.VideoModelV3CallOptions) {
			o.ProviderOptions = heygenOpts(map[string]interface{}{"mode": "image_to_video"})
		}},
		{"reference mode without references", func(o *provider.VideoModelV3CallOptions) {
			o.ProviderOptions = heygenOpts(map[string]interface{}{"mode": "reference_to_video"})
		}},
		{"text mode with image", func(o *provider.VideoModelV3CallOptions) {
			o.Image = &imageFile
			o.ProviderOptions = heygenOpts(map[string]interface{}{"mode": "text_to_video"})
		}},
		{"text mode with references", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = []provider.VideoModelV3File{imageFile}
			o.ProviderOptions = heygenOpts(map[string]interface{}{"mode": "text_to_video"})
		}},
		{"too many images", func(o *provider.VideoModelV3CallOptions) { o.InputReferences = many(imageFile, 10) }},
		{"too many videos", func(o *provider.VideoModelV3CallOptions) { o.InputReferences = many(videoFile, 4) }},
		{"too many audio references", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = append([]provider.VideoModelV3File{imageFile}, many(audioFile, 4)...)
		}},
		{"too many combined references", func(o *provider.VideoModelV3CallOptions) {
			refs := many(imageFile, 9)
			refs = append(refs, many(videoFile, 3)...)
			o.InputReferences = append(refs, audioFile)
		}},
		{"combined image limit", func(o *provider.VideoModelV3CallOptions) {
			o.InputReferences = many(imageFile, 9)
			o.ProviderOptions = heygenOpts(map[string]interface{}{
				"referenceImages": []interface{}{map[string]interface{}{"type": "asset_id", "assetId": "extra"}},
			})
		}},
		{"wrong reference media type", func(o *provider.VideoModelV3CallOptions) {
			o.ProviderOptions = heygenOpts(map[string]interface{}{
				"referenceImages": []interface{}{map[string]interface{}{"type": "base64", "mediaType": "audio/mpeg", "data": "AQID"}},
			})
		}},
	}
	if s, ok := aboveUint32Seed(); ok {
		cases = append(cases, struct {
			name   string
			mutate func(o *provider.VideoModelV3CallOptions)
		}{"large seed", func(o *provider.VideoModelV3CallOptions) { o.Seed = seed(s) }})
	}
	// On a 32-bit platform no int reaches 2^32 (the seed option is an int), so
	// the "large seed" row is not added there; every other row runs everywhere.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			p := New(Config{APIKey: codexTailHeyGenFixture("test-", "key"), HTTPClient: &http.Client{Transport: codexTailHeyGenTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("unexpected request") })}})
			model, err := p.VideoModel("heygen-video-1")
			if err != nil {
				t.Fatal(err)
			}
			options := opts(tc.mutate)
			if tc.name == "missing prompt" {
				options = &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{N: 1}}
			}
			_, err = model.(*VideoModel).DoStart(t.Context(), options)
			if !providererrors.IsInvalidArgumentError(err) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
			if calls != 0 {
				t.Fatalf("expected no requests, got %d", calls)
			}
		})
	}
}

type codexTailHeyGenTransport func(*http.Request) (*http.Response, error)

func (f codexTailHeyGenTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func codexTailHeyGenFixture(prefix, body string) string                              { return prefix + body }
