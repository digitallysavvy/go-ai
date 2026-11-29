package bfl

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: blackForestLabsVideoProviderOptions (keyframes union,
// black-forest-labs-video-model-options.ts) against the typed
// VideoModelOptions struct, which had no JSON tags and was silently ignored.

func TestR102zodaTypedVideoOptionsAreRead(t *testing.T) {
	res, ar, cache, version := "fhd", "16:9", "bundle", "latest"
	tol := 3
	draft := true
	for name, value := range map[string]interface{}{
		"struct":  VideoModelOptions{Resolution: &res, AspectRatio: &ar, SafetyTolerance: &tol, Draft: &draft, DraftCache: &cache, Version: &version, Keyframes: []interface{}{[]interface{}{0, "a"}, []interface{}{5.5, "b"}}},
		"pointer": &VideoModelOptions{Resolution: &res, AspectRatio: &ar, SafetyTolerance: &tol, Draft: &draft, DraftCache: &cache, Version: &version, Keyframes: []interface{}{[]interface{}{0, "a"}, []interface{}{5.5, "b"}}},
	} {
		t.Run(name, func(t *testing.T) {
			po := map[string]interface{}{"blackForestLabs": value}
			if err := validateBFLVideoOptions(po); err != nil {
				t.Fatalf("validate: %v", err)
			}
			got := parseVideoModelOptions(po)
			if got == nil || got.Resolution == nil || *got.Resolution != "fhd" || got.AspectRatio == nil || *got.AspectRatio != "16:9" ||
				got.SafetyTolerance == nil || *got.SafetyTolerance != 3 || got.Draft == nil || !*got.Draft ||
				got.DraftCache == nil || *got.DraftCache != "bundle" || got.Version == nil || *got.Version != "latest" || len(got.Keyframes) != 2 {
				t.Fatalf("parsed options = %+v", got)
			}
		})
	}
}

func TestR102zodaTypedVideoOptionsAreValidated(t *testing.T) {
	bad, tol := "8k", 5
	cases := []struct {
		name  string
		value interface{}
	}{
		{"resolution enum", VideoModelOptions{Resolution: &bad}},
		{"safetyTolerance range", &VideoModelOptions{SafetyTolerance: &tol}},
		{"mixed keyframes", VideoModelOptions{Keyframes: []interface{}{"a", []interface{}{1, "b"}}}},
		{"keyframe not a string", VideoModelOptions{Keyframes: []interface{}{1}}},
		{"keyframe pair seconds past 20", VideoModelOptions{Keyframes: []interface{}{[]interface{}{21, "a"}}}},
		{"keyframe pair not chronological", VideoModelOptions{Keyframes: []interface{}{[]interface{}{2, "a"}, []interface{}{2, "b"}}}},
		{"keyframe pair of three", VideoModelOptions{Keyframes: []interface{}{[]interface{}{1, "a", "c"}}}},
		{"keyframe pair order", VideoModelOptions{Keyframes: []interface{}{[]interface{}{"a", 1}}}},
		{"keyframe object", VideoModelOptions{Keyframes: []interface{}{map[string]interface{}{"seconds": 1}}}},
		{"too many keyframes", VideoModelOptions{Keyframes: []interface{}{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateBFLVideoOptions(map[string]interface{}{"blackForestLabs": c.value})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
		})
	}
}
