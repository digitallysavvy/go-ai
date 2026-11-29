package bytedance

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: byteDanceVideoModelOptionsSchema and
// byteDanceImageModelOptionsSchema (z.looseObject) against Go-typed input.

func r102zodaInvalidArgument(err error) bool {
	var invalid *providererrors.InvalidArgumentError
	return errors.As(err, &invalid)
}

func TestR102zodaTypedNilPointerIsAbsent(t *testing.T) {
	var video *ProviderOptions
	var image *ImageModelOptions
	if opts, err := extractProviderOptions(map[string]interface{}{"bytedance": video}); err != nil || opts == nil || opts.Watermark != nil {
		t.Fatalf("video: opts=%+v err=%v", opts, err)
	}
	if opts, err := extractImageProviderOptions(map[string]interface{}{"bytedance": image}); err != nil || opts == nil || opts.Watermark != nil {
		t.Fatalf("image: opts=%+v err=%v", opts, err)
	}
}

func TestR102zodaTypedOptionsAreValidated(t *testing.T) {
	tier, format := "turbo", "gif"
	if _, err := extractProviderOptions(map[string]interface{}{"bytedance": &ProviderOptions{ServiceTier: &tier}}); !r102zodaInvalidArgument(err) {
		t.Fatalf("video serviceTier: err = %v", err)
	}
	if _, err := extractImageProviderOptions(map[string]interface{}{"bytedance": ImageModelOptions{OutputFormat: &format}}); !r102zodaInvalidArgument(err) {
		t.Fatalf("image outputFormat: err = %v", err)
	}
	// Pointer-valued entries of a map read through their JSON form.
	wm := true
	if opts, err := extractProviderOptions(map[string]interface{}{"bytedance": map[string]interface{}{"watermark": &wm}}); err != nil || opts.Watermark == nil || !*opts.Watermark {
		t.Fatalf("pointer value: opts=%+v err=%v", opts, err)
	}
}

func TestR102zodaUndeclaredKeyCaseIsPassthrough(t *testing.T) {
	// z.looseObject declares "watermark"; "Watermark" is an unknown key that
	// passes through to the request body and does not set the option.
	opts, err := extractProviderOptions(map[string]interface{}{"bytedance": map[string]interface{}{"Watermark": true, "draft": true}})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Watermark != nil || opts.Draft == nil || !*opts.Draft || opts.Additional["Watermark"] != true {
		t.Fatalf("video opts = %+v", opts)
	}
	img, err := extractImageProviderOptions(map[string]interface{}{"bytedance": map[string]interface{}{"Size": "2K", "outputFormat": "png"}})
	if err != nil {
		t.Fatal(err)
	}
	if img.Size != nil || img.OutputFormat == nil || *img.OutputFormat != "png" || img.Additional["Size"] != "2K" {
		t.Fatalf("image opts = %+v", img)
	}
}

func TestR102zodaPollOptionsPastIntRangeClamp(t *testing.T) {
	// z.number().positive() accepts 1e30; the poll options are whole ms.
	opts, err := extractProviderOptions(map[string]interface{}{"bytedance": map[string]interface{}{"pollIntervalMs": 1e30, "pollTimeoutMs": 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	if opts.PollIntervalMs == nil || *opts.PollIntervalMs <= 0 || opts.PollTimeoutMs == nil || *opts.PollTimeoutMs != 1 {
		t.Fatalf("poll = %v / %v", opts.PollIntervalMs, opts.PollTimeoutMs)
	}
}
