package klingai

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: klingaiVideoModelOptionsSchema (z.looseObject) against
// Go-typed input and TS-valid number shapes.

func r102zodaInvalidArgument(err error) bool {
	var invalid *providererrors.InvalidArgumentError
	return errors.As(err, &invalid)
}

func TestR102zodaTypedOptionsAreValidated(t *testing.T) {
	mode := "turbo"
	cases := []struct {
		name string
		opts interface{}
	}{
		{"mode enum", &ProviderOptions{Mode: &mode}},
		{"cameraControl type enum", ProviderOptions{CameraControl: &CameraControl{Type: "spin"}}},
		{"cameraControl type empty", ProviderOptions{CameraControl: &CameraControl{}}},
		{"map with typed struct value", map[string]interface{}{"cameraControl": CameraControl{Type: "spin"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := validateProviderOptions(map[string]interface{}{"klingai": c.opts}); !r102zodaInvalidArgument(err) {
				t.Fatalf("err = %v, want InvalidArgumentError", err)
			}
		})
	}
	ok := "pro"
	valid := []interface{}{
		ProviderOptions{},
		&ProviderOptions{Mode: &ok, CameraControl: &CameraControl{Type: "simple", Config: &CameraConfig{}}, MultiPrompt: []MultiShotPrompt{{Index: 1, Prompt: "p", Duration: "5"}}},
	}
	for n, opts := range valid {
		if err := validateProviderOptions(map[string]interface{}{"klingai": opts}); err != nil {
			t.Fatalf("valid %d: err = %v", n, err)
		}
	}
}

func TestR102zodaTypedNilPointerIsAbsent(t *testing.T) {
	var ptr *ProviderOptions
	po := map[string]interface{}{"klingai": ptr}
	if err := validateProviderOptions(po); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if opts, err := extractProviderOptions(po); err != nil || opts == nil || opts.Mode != nil {
		t.Fatalf("extract: opts=%+v err=%v", opts, err)
	}
}

func TestR102zodaFractionalNumbersAreValid(t *testing.T) {
	// multiPrompt.index, elementList.element_id and the poll options are
	// z.number() / z.number().positive() in TS: a fraction is valid.
	po := map[string]interface{}{"klingai": map[string]interface{}{
		"multiPrompt":    []interface{}{map[string]interface{}{"index": 1.5, "prompt": "p", "duration": "5"}},
		"elementList":    []interface{}{map[string]interface{}{"element_id": 2.5}},
		"pollIntervalMs": 1500.5,
		"pollTimeoutMs":  1e30,
	}}
	if err := validateProviderOptions(po); err != nil {
		t.Fatalf("validate: %v", err)
	}
	opts, err := extractProviderOptions(po)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if opts.MultiPrompt[0].Index != 1.5 || opts.ElementList[0].ElementID != 2.5 {
		t.Fatalf("typed numbers = %+v / %+v", opts.MultiPrompt, opts.ElementList)
	}
	if *opts.PollIntervalMs != 1501 || *opts.PollTimeoutMs <= 0 {
		t.Fatalf("poll = %d / %d", *opts.PollIntervalMs, *opts.PollTimeoutMs)
	}
}

func TestR102zodaUndeclaredKeyCaseIsPassthrough(t *testing.T) {
	opts, err := extractProviderOptions(map[string]interface{}{"klingai": map[string]interface{}{"Mode": "pro", "sound": "on"}})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Mode != nil || opts.Sound == nil || *opts.Sound != "on" || opts.Additional["Mode"] != "pro" {
		t.Fatalf("opts = %+v", opts)
	}
}
