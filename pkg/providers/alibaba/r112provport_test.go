package alibaba

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r112provportVideoOpts(modelID, resolution string) *provider.VideoModelV3CallOptions {
	opts := &provider.VideoModelV3CallOptions{Prompt: "a cat", Resolution: resolution}
	if modelID == "wan2.6-i2v" || modelID == "wan2.7-i2v" {
		opts.Image = &provider.VideoModelV3File{Type: "url", URL: "https://example.com/image.jpg"}
	}
	return opts
}

// TS 2a231338a6 "resolution tier letter case" > 'should send %s tier %s
// exactly as %s': the lowercase tier produces the same parameters and
// warnings as the uppercase one.
func TestR112provportTierLetterCaseSentAsApiForm(t *testing.T) {
	for _, tc := range []struct{ model, lower, upper string }{
		{"wan2.6-i2v", "720p", "720P"}, {"wan2.6-i2v", "1080p", "1080P"},
		{"wan2.7-t2v", "720p", "720P"}, {"wan2.7-t2v", "1080p", "1080P"},
		{"wan3.0-video", "480p", "480P"}, {"wan3.0-video", "720p", "720P"}, {"wan3.0-video", "1080p", "1080P"},
		// Mixed case and the other i2v tiered model.
		{"wan2.7-i2v", "720P", "720P"}, {"wan2.7-i2v", "1080p", "1080P"}, {"wan3.0-video", "480p", "480P"},
	} {
		t.Run(tc.model+"/"+tc.lower, func(t *testing.T) {
			lower := buildOpts(tc.model).buildRequest(r112provportVideoOpts(tc.model, tc.lower))
			upper := buildOpts(tc.model).buildRequest(r112provportVideoOpts(tc.model, tc.upper))
			if lower.Parameters["resolution"] != tc.upper {
				t.Errorf("resolution = %v, want %s", lower.Parameters["resolution"], tc.upper)
			}
			if !reflect.DeepEqual(lower.Parameters, upper.Parameters) || !reflect.DeepEqual(lower.Warnings, upper.Warnings) {
				t.Errorf("lowercase request differs from uppercase: %v %v vs %v %v", lower.Parameters, lower.Warnings, upper.Parameters, upper.Warnings)
			}
			for _, w := range lower.Warnings {
				if w.Feature == "resolution" {
					t.Errorf("unexpected resolution warning %+v", w)
				}
			}
		})
	}
}

// 'should still warn on and drop the unsupported %s resolution %s' (wan2.7
// 480p, 4k, 832x480; wan3 4k), plus 'wan2.7 models only support ...' for the
// string rows constructor / toString / __proto__ (Go has no inherited map
// members: they are plain unsupported strings).
func TestR112provportUnsupportedResolutionStillWarnedAndDropped(t *testing.T) {
	const wan27 = "wan2.7 models only support the 720P, 1080P resolution tiers. The resolution \"%s\" was ignored."
	const wan3 = "wan3 models only support the 480P, 720P, 1080P resolution tiers. The resolution \"%s\" was ignored."
	for _, tc := range []struct{ model, resolution, format string }{
		{"wan2.7-t2v", "480p", wan27}, {"wan2.7-t2v", "4k", wan27}, {"wan2.7-t2v", "832x480", wan27},
		{"wan3.0-video", "4k", wan3},
		{"wan2.7-t2v", "constructor", wan27}, {"wan2.7-t2v", "toString", wan27}, {"wan2.7-t2v", "__proto__", wan27},
		{"wan3.0-video", "constructor", wan3}, {"wan3.0-video", "__proto__", wan3},
	} {
		t.Run(tc.model+"/"+tc.resolution, func(t *testing.T) {
			req := buildOpts(tc.model).buildRequest(r112provportVideoOpts(tc.model, tc.resolution))
			if _, ok := req.Parameters["resolution"]; ok {
				t.Errorf("resolution sent: %v", req.Parameters)
			}
			want := types.Warning{Type: "unsupported", Feature: "resolution", Details: fmt.Sprintf(tc.format, tc.resolution)}
			if !reflect.DeepEqual(req.Warnings, []types.Warning{want}) {
				t.Errorf("warnings = %+v, want %+v", req.Warnings, want)
			}
		})
	}
}

// 'should send the unsupported I2V resolution %s as given' (480p, 4k on
// wan2.6-i2v): the tier is not matched, the value is forwarded unchanged, no
// warning. The JS-only rows (constructor / toString / __proto__ found on the
// tier map's prototype, numbers) are n/a: in Go these strings are plain
// unsupported values and are forwarded like 4k.
func TestR112provportUnsupportedI2VResolutionSentAsGiven(t *testing.T) {
	for _, res := range []string{"480p", "4k", "constructor", "toString", "__proto__"} {
		req := buildOpts("wan2.6-i2v").buildRequest(r112provportVideoOpts("wan2.6-i2v", res))
		if req.Parameters["resolution"] != res || len(req.Warnings) != 0 {
			t.Errorf("%s: parameters %v warnings %+v", res, req.Parameters, req.Warnings)
		}
	}
}
